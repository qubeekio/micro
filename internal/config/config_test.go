package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageDrivers(t *testing.T) {
	for _, name := range []string{"sqlite", "postgres", "mysql", "mariadb", "unknown"} {
		c := Config{DBDriver: name, DBDSN: "example"}
		if (c.CheckStorage() == nil) != (name != "unknown") {
			t.Errorf("unexpected validation for %s", name)
		}
		c.DBDSN = " "
		if c.CheckStorage() == nil {
			t.Errorf("missing DSN accepted for %s", name)
		}
	}
}

func TestRuntime(t *testing.T) {
	listenerEnv(t)
	t.Setenv("APP_DB_DRIVER", "postgres")
	t.Setenv("APP_DB_DSN", "postgres://localhost/example")
	t.Setenv("APP_TOKEN", strings.Repeat("a", 32))
	t.Setenv("APP_EDITOR_TOKEN", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBDriver != "postgres" || cfg.DBDSN != "postgres://localhost/example" || cfg.Check() != nil {
		t.Fatal("invalid env mapping")
	}
	cfg.EditorToken = cfg.Token
	if cfg.Check() == nil {
		t.Fatal("shared credentials")
	}
	cfg.EditorToken = ""
	cfg.Token = "weak"
	if cfg.Check() == nil {
		t.Fatal("weak credentials")
	}
}

func TestPreviewEnv(t *testing.T) {
	listenerEnv(t)
	t.Setenv("APP_TOKEN", strings.Repeat("a", 32))
	t.Setenv("APP_EDITOR_TOKEN", strings.Repeat("e", 32))
	c, err := Load()
	if err != nil || c.PreviewSecret != "" || c.PreviewURL != "" {
		t.Fatal("preview must default to disabled")
	}
	secret, page := strings.Repeat("p", 32), "https://example.org/preview"
	t.Setenv("APP_PREVIEW_SECRET", secret)
	if _, err := Load(); err == nil {
		t.Fatal("accepted missing preview URL")
	}
	t.Setenv("APP_PREVIEW_URL", page)
	c, err = Load()
	if err != nil || c.PreviewSecret != secret || c.PreviewURL != page {
		t.Fatal("invalid preview environment mapping")
	}
	t.Setenv("APP_PREVIEW_SECRET", "")
	if _, err := Load(); err == nil {
		t.Fatal("accepted missing preview secret")
	}
}

func TestPreviewConfig(t *testing.T) {
	t.Parallel()
	c := Config{DBDriver: "sqlite", DBDSN: ":memory:", PublicEnabled: true, PublicAddr: ":0",
		Token: strings.Repeat("a", 32), EditorToken: strings.Repeat("e", 32)}
	page := "https://example.org/preview"
	check := func(secret, raw string, valid bool) {
		t.Helper()
		c.PreviewSecret, c.PreviewURL = secret, raw
		for _, err := range []error{c.Check(), c.CheckStorage()} {
			if (err == nil) != valid {
				t.Errorf("unexpected validation for %q: %v", raw, err)
			}
			if err != nil && (secret != "" && strings.Contains(err.Error(), secret) || raw != "" && strings.Contains(err.Error(), raw)) {
				t.Fatal("error exposed preview settings")
			}
		}
	}
	check("", "", true)
	for _, secret := range []string{"", strings.Repeat("s", 31), strings.Repeat(" ", 32), c.Token, c.EditorToken, c.Token + " "} {
		check(secret, page, false)
	}
	secret := strings.Repeat("я", 16) // 32 bytes
	for _, raw := range []string{page, "https://example.org:8443/path%20name", "http://localhost:3000", "http://127.0.0.2/preview", "http://[::1]:8080/"} {
		check(secret, raw, true)
	}
	for _, raw := range []string{
		"", "/preview", "//example.org/page", "https:page", "https:///page", "https://:443/page", "ftp://localhost",
		"http://example.org", "http://localhost.example.org", "http://192.168.1.1", "http://[::]", "http://127.0.0.1@example.org/",
		"https://user:pass@example.org/", "https://@example.org/", page + "?", page + "?q=1", page + "#", page + "#fragment",
		"https://example.org:65536", "https://example.org:/page", "https://[bad]/", page + "%zz", page + " ",
	} {
		check(secret, raw, false)
	}
}

func listenerEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_PREVIEW_SECRET", "")
	t.Setenv("APP_PREVIEW_URL", "")
	t.Setenv("APP_CONFIG", "")
	for _, key := range []string{"APP_PUBLIC_ADDR", "APP_PUBLIC_ENABLED", "APP_MANAGE_ADDR", "APP_MANAGE_ENABLED", "APP_MCP_ADDR", "APP_MCP_ENABLED"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func runtimeFile(t *testing.T, data string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runtime.yaml")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_CONFIG", path)
}

func TestInvalidRuntimeFile(t *testing.T) {
	listenerEnv(t)
	for _, data := range []string{
		"", "null", "listeners: [", "token: secret", "listeners: {manage: {enabled: false}}",
		"listeners: {public: {enable: false}}", "listeners: {mcp: {enabled: 'false'}}",
		"listeners: {management: {enabled: null}}", "listeners: {public: {addr: 8080}}",
		"listeners: {mcp: {addr: ''}}", "listeners: {public: {enabled: true, enabled: false}}",
		"listeners: {}\n---\nlisteners: {}",
	} {
		runtimeFile(t, data)
		if _, err := Load(); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
	t.Setenv("APP_CONFIG", filepath.Join(t.TempDir(), "missing.yaml"))
	if _, err := Load(); err == nil {
		t.Error("ignored missing file")
	}
}

func TestInvalidListenerEnv(t *testing.T) {
	for key, value := range map[string]string{
		"APP_PUBLIC_ENABLED": "", "APP_MANAGE_ENABLED": "typo", "APP_MCP_ENABLED": "yes",
		"APP_PUBLIC_ADDR": ":65536", "APP_MANAGE_ADDR": "bad host:1", "APP_MCP_ADDR": "",
	} {
		listenerEnv(t)
		t.Setenv(key, value)
		if _, err := Load(); err == nil {
			t.Errorf("accepted invalid %s", key)
		}
	}
}

func TestListenerPrecedence(t *testing.T) {
	listenerEnv(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.PublicEnabled || !c.ManageEnabled || !c.MCPEnabled || c.PublicAddr != "127.0.0.1:8080" || c.ManageAddr != "127.0.0.1:8081" || c.MCPAddr != "127.0.0.1:8082" {
		t.Fatal("unexpected defaults")
	}
	runtimeFile(t, `listeners:
  public: {addr: ":9000", enabled: false}
  management: {enabled: false, addr: "localhost:9001"}
  mcp: {addr: "[::1]:9002"}
`)
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicEnabled || c.ManageEnabled || !c.MCPEnabled || c.PublicAddr != ":9000" || c.ManageAddr != "localhost:9001" || c.MCPAddr != "[::1]:9002" {
		t.Fatal("unexpected file settings")
	}
	t.Setenv("APP_PUBLIC_ENABLED", "true")
	t.Setenv("APP_MANAGE_ENABLED", "true")
	t.Setenv("APP_MCP_ENABLED", "false")
	t.Setenv("APP_PUBLIC_ADDR", ":9010")
	t.Setenv("APP_MANAGE_ADDR", ":9011")
	t.Setenv("APP_MCP_ADDR", ":9012")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.PublicEnabled || !c.ManageEnabled || c.MCPEnabled || c.PublicAddr != ":9010" || c.ManageAddr != ":9011" || c.MCPAddr != ":9012" {
		t.Fatal("missing environment override")
	}
}

func TestCheckListeners(t *testing.T) {
	t.Parallel()
	c := Config{DBDriver: "sqlite", DBDSN: ":memory:", PublicAddr: "127.0.0.1:0", ManageAddr: "127.0.0.1:0", MCPAddr: "127.0.0.1:0"}
	if c.CheckStorage() != nil || c.Check() == nil {
		t.Fatal("only HTTP should require a listener")
	}
	c.PublicEnabled = true
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.PublicEnabled = false
	c.MCPEnabled = true
	if c.Check() == nil {
		t.Fatal("MCP without credentials")
	}
	c.MCPEnabled = false
	c.ManageEnabled = true
	if c.Check() == nil {
		t.Fatal("management without credentials")
	}
	c.PublicEnabled, c.MCPEnabled = true, true
	c.Token = strings.Repeat("a", 32)
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.ManageAddr, c.MCPAddr = ":9090", ":9090"
	if c.Check() == nil {
		t.Fatal("duplicate fixed addresses")
	}
	c.MCPEnabled = false
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c.DBDSN = ""
	if c.CheckStorage() == nil || c.Check() == nil {
		t.Fatal("missing storage")
	}
}

// Package config loads runtime settings separately from versioned manifests.
package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"
)

// Config holds storage settings and optional HTTP distribution settings.
type Config struct {
	PublicAddr    string `mapstructure:"public_addr"`
	ManageAddr    string `mapstructure:"manage_addr"`
	MCPAddr       string `mapstructure:"mcp_addr"`
	PublicEnabled bool   `mapstructure:"public_enabled"`
	ManageEnabled bool   `mapstructure:"manage_enabled"`
	MCPEnabled    bool   `mapstructure:"mcp_enabled"`
	DataDir       string `mapstructure:"data_dir"`
	SchemaDir     string `mapstructure:"schema_dir"`
	DBDriver      string `mapstructure:"db_driver"`
	DBDSN         string `mapstructure:"db_dsn"`
	Site          string `mapstructure:"site"`
	Token         string `mapstructure:"token"`
	EditorToken   string `mapstructure:"editor_token"`
	PreviewSecret string `mapstructure:"preview_secret"`
	PreviewURL    string `mapstructure:"preview_url"`
	ClamAddr      string `mapstructure:"clam_addr"`
	LogLevel      string `mapstructure:"log_level"`
}

// Load resolves environment overrides without requiring credentials for validate.
func Load() (*Config, error) {
	v := viper.New()
	defaults := map[string]any{
		"public_addr": "127.0.0.1:8080", "public_enabled": true,
		"manage_addr": "127.0.0.1:8081", "manage_enabled": true,
		"mcp_addr": "127.0.0.1:8082", "mcp_enabled": true,
	}
	if path := os.Getenv("APP_CONFIG"); path != "" {
		if err := readListeners(path, defaults); err != nil {
			return nil, err
		}
	}
	for key, value := range defaults {
		// Validate before Viper can coerce scalars or ignore empty overrides.
		env := "APP_" + strings.ToUpper(key)
		if raw, ok := os.LookupEnv(env); ok {
			if strings.HasSuffix(key, "_enabled") {
				if _, err := strconv.ParseBool(raw); err != nil {
					return nil, fmt.Errorf("config: invalid boolean for %s", env)
				}
			} else if !validAddr(raw) {
				return nil, fmt.Errorf("config: invalid address for %s", env)
			}
		}
		v.SetDefault(key, value)
	}
	for k, val := range map[string]string{
		"data_dir": "data", "schema_dir": "examples/collections", "db_driver": "sqlite", "db_dsn": "",
		"site": "", "token": "", "editor_token": "", "preview_secret": "", "preview_url": "",
		"clam_addr": "", "log_level": "info",
	} {
		v.SetDefault(k, val)
	}
	v.SetEnvPrefix("APP")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	c := new(Config)
	if err := v.UnmarshalExact(c); err != nil {
		return nil, errors.New("config: invalid settings")
	}
	if err := c.CheckPreview(); err != nil {
		return nil, err
	}
	if c.DBDriver == "sqlite" && c.DBDSN == "" {
		c.DBDSN = filepath.Join(c.DataDir, "micro.db")
	}
	return c, nil
}

func readListeners(path string, defaults map[string]any) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("config: open APP_CONFIG: %w", err)
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	// Keep native scalar types: decoding directly into bool accepts YAML 1.1 yes/no.
	var file struct {
		Listeners map[string]map[string]any `yaml:"listeners"`
	}
	if dec.Decode(&file) != nil || file.Listeners == nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("config: APP_CONFIG must contain one YAML document with a listeners mapping")
	}
	for name, fields := range file.Listeners {
		prefix, ok := map[string]string{"public": "public", "management": "manage", "mcp": "mcp"}[name]
		if !ok || fields == nil {
			return errors.New("config: expected public, management or mcp listener mapping")
		}
		for key, value := range fields {
			switch key {
			case "enabled":
				if _, ok := value.(bool); !ok {
					return fmt.Errorf("config: listeners.%s.enabled must be boolean", name)
				}
			case "addr":
				if addr, ok := value.(string); !ok || !validAddr(addr) {
					return fmt.Errorf("config: invalid listeners.%s.addr", name)
				}
			default:
				return fmt.Errorf("config: unknown field in listeners.%s", name)
			}
			defaults[prefix+"_"+key] = value
		}
	}
	return nil
}

var hostLabel = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validAddr(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return false
	}
	if strings.HasPrefix(addr, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6()
	}
	if host == "" || net.ParseIP(host) != nil {
		return true
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 || strings.Trim(host, "0123456789.") == "" {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// Check validates HTTP listeners and credentials before opening any database.
func (c *Config) Check() error {
	if !c.PublicEnabled && !c.ManageEnabled && !c.MCPEnabled {
		return errors.New("config: enable at least one HTTP listener")
	}
	seen := make(map[string]bool)
	for _, l := range []struct {
		name, addr string
		enabled    bool
	}{
		{"public", c.PublicAddr, c.PublicEnabled}, {"management", c.ManageAddr, c.ManageEnabled}, {"mcp", c.MCPAddr, c.MCPEnabled},
	} {
		if !l.enabled {
			continue
		}
		if !validAddr(l.addr) {
			return fmt.Errorf("config: invalid %s listener address", l.name)
		}
		if seen[l.addr] {
			return fmt.Errorf("config: duplicate %s listener address", l.name)
		}
		// Port zero allocates a different ephemeral port on each bind.
		_, port, _ := net.SplitHostPort(l.addr)
		seen[l.addr] = strings.Trim(port, "0") != ""
	}
	if c.ManageEnabled || c.MCPEnabled {
		if len(strings.TrimSpace(c.Token)) < 32 || c.EditorToken != "" && (len(strings.TrimSpace(c.EditorToken)) < 32 || c.EditorToken == c.Token) {
			return errors.New("config: set distinct APP_TOKEN and optional APP_EDITOR_TOKEN (minimum 32 bytes each)")
		}
	}
	return c.CheckStorage()
}

// CheckPreview requires a dedicated signing key and a fixed client page, or neither.
func (c Config) CheckPreview() error {
	if c.PreviewSecret == "" && c.PreviewURL == "" {
		return nil
	}
	if c.PreviewSecret == "" || c.PreviewURL == "" {
		return errors.New("config: set APP_PREVIEW_SECRET and APP_PREVIEW_URL together")
	}
	secret := strings.TrimSpace(c.PreviewSecret)
	if len(secret) < 32 || secret == strings.TrimSpace(c.Token) || secret == strings.TrimSpace(c.EditorToken) {
		return errors.New("config: APP_PREVIEW_SECRET must be at least 32 bytes and distinct from APP_TOKEN and APP_EDITOR_TOKEN")
	}
	if !validPreviewURL(c.PreviewURL) {
		return errors.New("config: APP_PREVIEW_URL must be an absolute HTTPS URL (HTTP only on loopback) without userinfo, query or fragment")
	}
	return nil
}

func validPreviewURL(raw string) bool {
	// Reject even empty query and fragment delimiters, which parsing may discard.
	if strings.ContainsAny(raw, "?# \\") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || strings.Contains(u.Host, "%") {
		return false
	}
	addr := u.Host
	if u.Port() == "" {
		addr += ":443"
	}
	if !validAddr(addr) {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || u.Scheme == "http" && (strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback())
}

// CheckStorage validates settings shared by embedded and HTTP startup.
func (c *Config) CheckStorage() error {
	if err := c.CheckPreview(); err != nil {
		return err
	}
	if strings.TrimSpace(c.DBDSN) == "" {
		return errors.New("config: configure APP_DB_DSN")
	}
	switch c.DBDriver {
	case "sqlite", "postgres", "mysql", "mariadb":
	default:
		return errors.New("config: choose sqlite, postgres, mysql or mariadb")
	}
	return nil
}

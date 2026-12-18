//go:build unix

package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	micro "github.com/qubeekio/micro/core"
)

func localEnv(t *testing.T) {
	t.Helper()
	isolatedEnv(t)
	t.Chdir(t.TempDir())
	if err := os.Chmod(".", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_MANAGE_ENABLED", "true")
	for _, key := range []string{"APP_TOKEN", "APP_EDITOR_TOKEN", "APP_SCHEMA_DIR", "APP_DATA_DIR", "APP_PREVIEW_URL", "APP_PREVIEW_SECRET"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInitProject(t *testing.T) {
	want, err := os.ReadFile("../../examples/collections/articles.yaml")
	if err != nil {
		t.Fatal(err)
	}
	localEnv(t)
	before, err := projectConfig("serve")
	if err != nil || before.SchemaDir != "examples/collections" || before.Token != "" {
		t.Fatal("legacy defaults changed", err)
	}
	out, err := execute(t, "init")
	if err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{"collections": os.ModeDir | 0755, "data": os.ModeDir | 0700, "collections/articles.yaml": 0644, "compose.yaml": 0644, envFile: 0600} {
		info, err := os.Lstat(path)
		if err != nil || info.Mode() != mode {
			t.Fatalf("wrong mode for %s: %v", path, err)
		}
	}
	if got, err := os.ReadFile("collections/articles.yaml"); err != nil || string(got) != string(want) {
		t.Fatal("starter schema differs from example", err)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	pair := regexp.MustCompile(`^APP_TOKEN=([0-9a-f]{64})\nAPP_EDITOR_TOKEN=([0-9a-f]{64})\n$`).FindStringSubmatch(string(data))
	if pair == nil || pair[1] == pair[2] || strings.Contains(out, pair[1]) || strings.Contains(out, pair[2]) {
		t.Fatal("invalid or exposed tokens")
	}
	if _, err := execute(t, "init"); err == nil {
		t.Fatal("reinitialized existing project")
	}
	if out, err := execute(t, "validate"); err != nil || out != "Validated 1 collections\n" {
		t.Fatal(out, err)
	}
	if _, err := os.Stat("data/micro.db"); !os.IsNotExist(err) {
		t.Fatal("validate touched database")
	}
	for _, command := range []string{"serve", "healthcheck"} {
		cfg, err := projectConfig(command)
		if err != nil || cfg.Check() != nil || cfg.SchemaDir != "collections" || cfg.DBDSN != "data/micro.db" || cfg.Token != pair[1] || cfg.EditorToken != pair[2] {
			t.Fatalf("%s did not resolve generated settings: %v", command, err)
		}
	}
	if cfg, err := micro.Load(); err != nil || cfg.Token != "" || cfg.EditorToken != "" || cfg.SchemaDir != before.SchemaDir {
		t.Fatal("local credentials escaped into embedded config", err)
	}
	t.Setenv("APP_TOKEN", strings.Repeat("x", 32))
	if cfg, err := projectConfig("serve"); err != nil || cfg.Token != os.Getenv("APP_TOKEN") || cfg.EditorToken != pair[2] {
		t.Fatal("process override not honored", err)
	}
	t.Setenv("APP_EDITOR_TOKEN", "")
	if cfg, err := projectConfig("serve"); err != nil || cfg.EditorToken != "" {
		t.Fatal("explicitly disabled editor restored", err)
	}
}

func TestInitRejectsConflicts(t *testing.T) {
	for _, path := range []string{envFile, "data", "collections", "compose.yaml"} {
		t.Run(path, func(t *testing.T) {
			localEnv(t)
			outside := t.TempDir()
			if err := os.Symlink(outside, path); err != nil {
				t.Fatal(err)
			}
			if _, err := execute(t, "init"); err == nil {
				t.Fatal("accepted symlink")
			}
			if entries, err := os.ReadDir("."); err != nil || len(entries) != 1 || entries[0].Type() != os.ModeSymlink {
				t.Fatal("conflict left partial output", err)
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Fatal("wrote through symlink", err)
			}
		})
	}
}

func TestLocalCredentialsFailClosed(t *testing.T) {
	for name, change := range map[string]func() error{
		"shared cwd":  func() error { return os.Chmod(".", 0775) },
		"public file": func() error { return os.Chmod(envFile, 0644) },
		"hard link":   func() error { return os.Link(envFile, "copy") },
		"symlink": func() error {
			if err := os.Rename(envFile, "other"); err != nil {
				return err
			}
			return os.Symlink("other", envFile)
		},
		"manifest link": func() error { return os.Symlink("articles.yaml", "collections/alias.yaml") },
		"extra settings": func() error {
			f, err := os.OpenFile(envFile, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.WriteString("APP_PREVIEW_URL=https://invalid.example/$(touch unexpected)\n")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			localEnv(t)
			if err := initProject(); err != nil {
				t.Fatal(err)
			}
			if err := change(); err != nil {
				t.Fatal(err)
			}
			if _, err := projectConfig("serve"); err == nil || strings.Contains(err.Error(), "invalid.example") {
				t.Fatal("accepted or exposed untrusted credentials")
			}
			if _, err := os.Stat("unexpected"); !os.IsNotExist(err) {
				t.Fatal("executed shell")
			}
			t.Setenv("APP_SCHEMA_DIR", "/config")
			if cfg, err := projectConfig("serve"); err != nil || cfg.SchemaDir != "/config" || cfg.Token != "" || cfg.EditorToken != "" {
				t.Fatal("container consulted project credentials", err)
			}
		})
	}
}

func TestComposeImage(t *testing.T) {
	t.Parallel()
	for version, image := range map[string]string{"v1.12.3": "ghcr.io/qubeekio/micro:1.12.3", "dev": "micro:local", "v1.0.2-rc": "micro:local", "v1.2.3\nmalformed": "micro:local"} {
		if !strings.Contains(composeFor(version), "${MICRO_IMAGE:-"+image+"}") {
			t.Fatalf("wrong image for %q", version)
		}
	}
}

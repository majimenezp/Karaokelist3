package config

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefaultsWithoutFile(t *testing.T) {
	t.Setenv("KARAOKE_LIBRARY", "")
	t.Setenv("KARAOKE_ADMIN_TOKEN", "")
	cfg, err := Resolve(nil, t.TempDir(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != ":8080" || cfg.MaxPendingRequests != 5 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestFileValuesAndFlagOverride(t *testing.T) {
	t.Setenv("KARAOKE_LIBRARY", "")
	t.Setenv("KARAOKE_ADMIN_TOKEN", "")
	path := writeConfig(t, `{"listen":":9000","db":"/tmp/a.sqlite","admin_token":"file-token","max_pending_requests":2,"library":"/music"}`)
	cfg, err := Resolve([]string{"-config", path, "-listen", ":7000", "-max-pending", "0"}, t.TempDir(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != ":7000" || cfg.MaxPendingRequests != 0 {
		t.Fatalf("flags did not override file: %+v", cfg)
	}
	if cfg.DB != "/tmp/a.sqlite" || cfg.AdminToken != "file-token" || cfg.Library != "/music" {
		t.Fatalf("file values lost: %+v", cfg)
	}
}

func TestEnvOverridesFileAndFlagOverridesEnv(t *testing.T) {
	t.Setenv("KARAOKE_LIBRARY", "/env")
	t.Setenv("KARAOKE_ADMIN_TOKEN", "")
	path := writeConfig(t, `{"library":"/file"}`)
	cfg, err := Resolve([]string{"-config", path}, t.TempDir(), io.Discard)
	if err != nil || cfg.Library != "/env" {
		t.Fatalf("env override = %+v, %v", cfg, err)
	}
	cfg, err = Resolve([]string{"-config", path, "-library", "/flag"}, t.TempDir(), io.Discard)
	if err != nil || cfg.Library != "/flag" {
		t.Fatalf("flag override = %+v, %v", cfg, err)
	}
}

func TestInvalidConfig(t *testing.T) {
	t.Setenv("KARAOKE_LIBRARY", "")
	for name, body := range map[string]string{
		"unknown field": `{"port":1}`,
		"negative":      `{"max_pending_requests":-1}`,
		"bad json":      `{`,
	} {
		if _, err := Resolve([]string{"-config", writeConfig(t, body)}, t.TempDir(), io.Discard); err == nil {
			t.Fatalf("%s: expected error", name)
		}
	}
	if _, err := Resolve([]string{"-config", filepath.Join(t.TempDir(), "missing.json")}, t.TempDir(), io.Discard); err == nil {
		t.Fatal("explicit missing config should fail")
	}
}

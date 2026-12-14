package gallery

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdministratorUsernameByteBoundaries(t *testing.T) {
	for _, tc := range []struct {
		label string
		name  string
		valid bool
	}{
		{"ASCII 100 bytes", strings.Repeat("a", 100), true},
		{"ASCII 101 bytes", strings.Repeat("a", 101), false},
		{"Unicode 100 bytes", strings.Repeat("读", 33) + "a", true},
		{"Unicode 101 bytes", strings.Repeat("读", 33) + "ab", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			cfg := coreConfig(t)
			cfg.Options["username"], cfg.Options["password"] = tc.name, "username-boundary-password"
			if !tc.valid {
				assertInvalidAdministratorStartup(t, cfg, tc.name)
				return
			}
			f := newCoreFixture(t, cfg)
			f.login(tc.name, "username-boundary-password")
			if current := f.refreshSession(); current["username"] != tc.name || current["authenticated"] != true {
				t.Fatalf("accepted username failed exact login: %v", current)
			}
		})
	}
}

func TestAdministratorUsernamePreservesExistingNames(t *testing.T) {
	// These names have never been child-account map keys: "default" is the
	// global settings key, and the administrator credential remains in Options.
	for _, name := range []string{"default", ".owner", "team/admin"} {
		t.Run(name, func(t *testing.T) {
			cfg := coreConfig(t)
			cfg.Options["username"], cfg.Options["password"] = name, "existing-administrator-password"
			f := newCoreFixture(t, cfg)
			f.login(name, "existing-administrator-password")
			if current := f.refreshSession(); current["username"] != name {
				t.Fatalf("existing administrator changed: %v", current)
			}
			if validUsername(name) {
				t.Fatal("administrator compatibility broadened child-account names")
			}
		})
	}
}

func assertInvalidAdministratorStartup(t *testing.T, cfg Config, name string) {
	t.Helper()
	s, err := NewServer(cfg)
	if err == nil {
		s.Close()
		t.Fatal("startup accepted an administrator name that authentication cannot use")
	}
	if !strings.Contains(err.Error(), "administrator username must be at most 100 bytes") {
		t.Fatalf("unexpected startup error: %v", err)
	}
	if strings.Contains(err.Error(), name) || strings.Contains(err.Error(), stringValue(cfg.Options["password"])) {
		t.Fatal("username validation disclosed supplied credentials")
	}
}

func TestAdministratorUsernameValidationFromConfigurationSources(t *testing.T) {
	for _, source := range []string{"environment", "JSON", "runtime"} {
		t.Run(source, func(t *testing.T) {
			cleanGalleryEnv(t)
			cfg := coreConfig(t)
			name := strings.Repeat("u", 101)
			cfg.Options["username"], cfg.Options["password"] = "admin", "configuration-source-password"
			switch source {
			case "environment":
				t.Setenv("GALLERY_ROOT", cfg.Root)
				t.Setenv("GALLERY_STATE_DIR", cfg.StateDir)
				t.Setenv("GALLERY_USERNAME", name)
				t.Setenv("GALLERY_PASSWORD", "configuration-source-password")
				var err error
				cfg, err = LoadConfig("")
				if err != nil {
					t.Fatal(err)
				}
			case "JSON":
				file := filepath.Join(t.TempDir(), "gallery.json")
				data, _ := json.Marshal(map[string]any{"root": cfg.Root, "state_dir": cfg.StateDir, "username": name, "password": "configuration-source-password"})
				if err := os.WriteFile(file, data, 0600); err != nil {
					t.Fatal(err)
				}
				var err error
				cfg, err = LoadConfig(file)
				if err != nil {
					t.Fatal(err)
				}
			case "runtime":
				adminSaveRuntime(t, cfg, runtimeConfig{Options: map[string]any{"username": name, "password": "runtime-source-password"}})
			}
			assertInvalidAdministratorStartup(t, cfg, name)
		})
	}
}

func TestAdministratorUsernameRejectedSettingsPreserveCredentials(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "unchanged-administrator-password"
	cfg.Options["allow_settings"] = true
	f := newCoreFixture(t, cfg)
	f.login("admin", "unchanged-administrator-password")
	if status, body := f.post("settings", map[string]any{"is_default": true, "data": map[string]any{"layout": "columns"}}); status != http.StatusOK {
		t.Fatalf("initial settings: %d %s", status, body)
	}
	f.refreshSession()
	f.login("admin", "unchanged-administrator-password")
	runtimePath := filepath.Join(cfg.StateDir, "runtime.json")
	before, err := os.ReadFile(runtimePath)
	if err != nil {
		t.Fatal(err)
	}
	generation := f.app.generation
	for _, name := range []string{strings.Repeat("a", 101), strings.Repeat("读", 33) + "ab"} {
		status, body := f.post("settings", map[string]any{"is_default": true, "data": map[string]any{
			"username": name, "password": "rejected-replacement-password", "layout": "rows",
		}})
		if status != http.StatusBadRequest || !bytes.Contains(body, []byte("administrator username must be at most 100 bytes")) {
			t.Fatalf("invalid administrator update: %d %s", status, body)
		}
		if bytes.Contains(body, []byte(name)) || bytes.Contains(body, []byte("rejected-replacement-password")) {
			t.Fatal("rejected settings echoed supplied credentials")
		}
		after, err := os.ReadFile(runtimePath)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("rejected settings changed persistent configuration: %v", err)
		}
		if f.app.generation != generation {
			t.Fatal("rejected settings revoked existing sessions")
		}
		if status, body := f.post("settings", map[string]any{"load": true}); status != http.StatusOK {
			t.Fatalf("existing session became unusable: %d %s", status, body)
		}
		if _, ok := f.app.credentials("admin", "unchanged-administrator-password"); !ok {
			t.Fatal("rejected settings changed the valid password")
		}
		if _, ok := f.app.credentials("admin", "rejected-replacement-password"); ok {
			t.Fatal("rejected replacement password became valid")
		}
	}

	// An exact-boundary update is still accepted, persisted, and usable after
	// restarting from runtime settings rather than the initial configuration.
	name := strings.Repeat("读", 33) + "a"
	if status, body := f.post("settings", map[string]any{"is_default": true, "data": map[string]any{"username": name}}); status != http.StatusOK {
		t.Fatalf("valid boundary update: %d %s", status, body)
	}
	f.refreshSession()
	f.login(name, "unchanged-administrator-password")
	restarted := newCoreFixture(t, cfg)
	restarted.login(name, "unchanged-administrator-password")
}

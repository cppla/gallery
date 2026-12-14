package gallery

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func adminEnvironment(t *testing.T) Config {
	t.Helper()
	// Isolate the fixture from settings used to launch the developer's process.
	for _, pair := range os.Environ() {
		key, value, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(key, "GALLERY_") {
			t.Setenv(key, value)
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	c := coreConfig(t)
	t.Setenv("GALLERY_ROOT", c.Root)
	t.Setenv("GALLERY_STATE_DIR", c.StateDir)
	t.Setenv("GALLERY_USERNAME", "env-admin")
	t.Setenv("GALLERY_PASSWORD", "test-environment-password-never-echo")
	t.Setenv("GALLERY_ALLOW_SETTINGS", "true")
	return c
}

func adminLoadEnvironment(t *testing.T) Config {
	t.Helper()
	c, err := LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func adminSaveRuntime(t *testing.T, c Config, runtime runtimeConfig) {
	t.Helper()
	data, err := json.Marshal(runtime)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(c.StateDir, "runtime.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAdminEnvironmentOptionsOverrideRuntime(t *testing.T) {
	c := adminEnvironment(t)
	t.Setenv("GALLERY_LAYOUT", "columns")
	t.Setenv("GALLERY_UPLOAD_MAX_FILESIZE", "123456")
	t.Setenv("GALLERY_ALLOW_SYMLINKS", "false")
	t.Setenv("GALLERY_FILES_EXCLUDE", "")
	adminSaveRuntime(t, c, runtimeConfig{
		Options: map[string]any{"layout": "grid", "upload_max_filesize": 999999, "allow_symlinks": true, "files_exclude": "private", "lang_default": "en", "username": "stale-admin", "password": "stale-password"},
		Users:   map[string]map[string]any{"persisted-user": {"password": "persisted-user-password"}},
	})
	f := newCoreFixture(t, adminLoadEnvironment(t))
	f.login("env-admin", "test-environment-password-never-echo")
	if stringValue(f.app.cfg.Options["layout"]) != "columns" || intValue(f.app.cfg.Options["upload_max_filesize"]) != 123456 || boolValue(f.app.cfg.Options["allow_symlinks"]) || stringValue(f.app.cfg.Options["files_exclude"]) != "" {
		t.Fatal("runtime replaced explicitly configured environment options")
	}
	if stringValue(f.app.cfg.Options["lang_default"]) != "en" {
		t.Fatal("non-environment runtime setting was lost")
	}
	if _, ok := f.app.cfg.Users["persisted-user"]; !ok {
		t.Fatal("runtime users without GALLERY_USERS were lost")
	}
	if _, valid := f.app.credentials("stale-admin", "stale-password"); valid {
		t.Fatal("stale persisted admin credentials remained valid")
	}
}

func TestAdminEnvironmentSettingsRejectChangesAndAcceptRoundTrip(t *testing.T) {
	adminEnvironment(t)
	t.Setenv("GALLERY_LAYOUT", "columns")
	t.Setenv("GALLERY_UPLOAD_MAX_FILESIZE", "123456")
	t.Setenv("GALLERY_ALLOW_SYMLINKS", "false")
	c := adminLoadEnvironment(t)
	f := newCoreFixture(t, c)
	f.login("env-admin", "test-environment-password-never-echo")
	for _, data := range []map[string]any{
		{"layout": "rows"}, {"allow_symlinks": true}, {"allow_symlinks": 0},
		{"upload_max_filesize": 123457}, {"username": map[string]any{"secret": "must-not-echo"}},
		{"password": "submitted-password-never-echo"}, {"password": map[string]any{"secret": "must-not-echo"}},
	} {
		status, body := f.post("settings", map[string]any{"is_default": true, "data": data})
		if status != 400 {
			t.Fatalf("fixed environment option accepted: %d %s", status, body)
		}
		for _, secret := range []string{"test-environment-password-never-echo", "submitted-password-never-echo", "must-not-echo"} {
			if bytes.Contains(body, []byte(secret)) {
				t.Fatal("settings rejection disclosed a credential")
			}
		}
	}
	status, body := f.post("settings", map[string]any{"is_default": true, "data": map[string]any{"layout": "columns", "upload_max_filesize": 123456, "allow_symlinks": false, "username": "env-admin", "password": "test-environment-password-never-echo", "cache_key": 7}})
	if status != 200 {
		t.Fatalf("unchanged environment settings rejected: %d %s", status, body)
	}
	if bytes.Contains(body, []byte("test-environment-password-never-echo")) {
		t.Fatal("save echoed the environment password")
	}
	f.refreshSession()
	f.login("env-admin", "test-environment-password-never-echo")
	status, body = f.post("settings", map[string]any{"load": true})
	var loaded map[string]map[string]any
	if status != 200 || json.Unmarshal(body, &loaded) != nil {
		t.Fatalf("load settings: %d %s", status, body)
	}
	if status, body = f.post("settings", map[string]any{"is_default": true, "data": loaded["default"]}); status != 200 {
		t.Fatalf("settings JSON round trip rejected: %d %s", status, body)
	}
	f2 := newCoreFixture(t, c)
	f2.login("env-admin", "test-environment-password-never-echo")
	if intValue(f2.app.cfg.Options["cache_key"]) != 7 || stringValue(f2.app.cfg.Options["layout"]) != "columns" {
		t.Fatal("restart lost ordinary setting or environment precedence")
	}
}

func TestAdminEnvironmentUsersPreventWebMutations(t *testing.T) {
	c := adminEnvironment(t)
	t.Setenv("GALLERY_USERS", `{"env-user":{"password":"environment-user-password","allow_all":false}}`)
	adminSaveRuntime(t, c, runtimeConfig{Users: map[string]map[string]any{"stale-user": {"password": "stale-user-password"}}})
	f := newCoreFixture(t, adminLoadEnvironment(t))
	f.login("env-admin", "test-environment-password-never-echo")
	if _, valid := f.app.credentials("env-user", "environment-user-password"); !valid {
		t.Fatal("environment user missing")
	}
	if _, exists := f.app.cfg.Users["stale-user"]; exists {
		t.Fatal("runtime users replaced environment users")
	}
	for _, data := range []map[string]any{
		{"username": "created", "is_new": true, "data": map[string]any{"password": "submitted-password-never-echo"}},
		{"username": "env-user", "data": map[string]any{"password": "submitted-password-never-echo"}},
		{"username": "env-user", "new_name": "renamed", "data": map[string]any{"password": "submitted-password-never-echo"}},
		{"username": "env-user", "remove": true},
		{"username": "env-user", "remove": true, "is_default": true},
	} {
		status, body := f.post("settings", data)
		if status != 400 {
			t.Fatalf("environment users changed: %d %s", status, body)
		}
		if bytes.Contains(body, []byte("submitted-password-never-echo")) || bytes.Contains(body, []byte("environment-user-password")) {
			t.Fatal("user error disclosed password")
		}
	}
	if _, valid := f.app.credentials("env-user", "environment-user-password"); !valid {
		t.Fatal("rejected mutation changed credentials")
	}
	if status, body := f.post("settings", map[string]any{"is_default": true, "data": map[string]any{"layout": "columns"}}); status != 200 {
		t.Fatalf("fixed users blocked independent global settings: %d %s", status, body)
	}
	f2 := newCoreFixture(t, adminLoadEnvironment(t))
	f2.login("env-user", "environment-user-password")
}

func TestAdminEnvironmentGlobalPermissionsAllowUserOverrides(t *testing.T) {
	adminEnvironment(t)
	t.Setenv("GALLERY_ALLOW_ALL", "false")
	t.Setenv("GALLERY_ALLOW_NEW_FOLDER", "false")
	t.Setenv("GALLERY_MAX_EXTRACT_BYTES", "12345")
	f := newCoreFixture(t, adminLoadEnvironment(t))
	f.login("env-admin", "test-environment-password-never-echo")
	userData := map[string]any{"password": "user-password", "allow_new_folder": true, "max_extract_bytes": 99999}
	if status, body := f.post("settings", map[string]any{"username": "writer", "is_new": true, "data": userData}); status != 400 {
		t.Fatalf("user bypassed deployment resource limit: %d %s", status, body)
	}
	for _, key := range []string{"max_zip_entries", "max_zip_uncompressed", "max_text_edit_size", "max_recursive_entries", "image_resize_memory_limit", "image_resize_max_pixels", "upload_concurrency", "upload_idle_timeout_seconds"} {
		aliasData := map[string]any{"password": "user-password", "allow_new_folder": true, key: 999999}
		if status, body := f.post("settings", map[string]any{"username": "writer", "is_new": true, "data": aliasData}); status != 400 {
			t.Fatalf("user bypassed resource limit through %s: %d %s", key, status, body)
		}
	}
	userData["max_extract_bytes"] = 12345
	if status, body := f.post("settings", map[string]any{"username": "writer", "is_new": true, "data": userData}); status != 200 {
		t.Fatalf("global environment permission incorrectly locked user-specific permission: %d %s", status, body)
	}
	f.refreshSession()
	f.login("writer", "user-password")
	if status, body := f.post("new_folder", map[string]any{"items": operationItems("", true), "name": "permitted"}); status != 200 {
		t.Fatalf("explicit user permission denied: %d %s", status, body)
	}
}

func TestAdminEnvironmentEmptyUsersSuppressPersistedUsers(t *testing.T) {
	c := adminEnvironment(t)
	t.Setenv("GALLERY_USERS", `{}`)
	adminSaveRuntime(t, c, runtimeConfig{Users: map[string]map[string]any{"stale-user": {"password": "stale-user-password"}}})
	f := newCoreFixture(t, adminLoadEnvironment(t))
	f.login("env-admin", "test-environment-password-never-echo")
	if len(f.app.cfg.Users) != 0 {
		t.Fatal("explicit empty environment users restored old runtime accounts")
	}
	if status, body := f.post("settings", map[string]any{"username": "new-user", "is_new": true, "data": map[string]any{"password": "new-user-password"}}); status != 400 {
		t.Fatalf("empty environment users permitted a web account creation: %d %s", status, body)
	}
}

func TestAdminEnvironmentCanonicalLimitsOverrideFileAliases(t *testing.T) {
	c := adminEnvironment(t)
	t.Setenv("GALLERY_MAX_EXTRACT_BYTES", "4")
	t.Setenv("GALLERY_MAX_EXTRACT_FILES", "1")
	t.Setenv("GALLERY_MAX_TEXT_BYTES", "4")
	configFile := filepath.Join(t.TempDir(), "old-settings.json")
	if err := os.WriteFile(configFile, []byte(`{"max_zip_entries":99999,"max_zip_uncompressed":99999999,"max_text_edit_size":99999999}`), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(configFile)
	if err != nil {
		t.Fatal(err)
	}
	coreWrite(t, c.Root, "one.txt", "1")
	coreWrite(t, c.Root, "two.txt", "2")
	coreWrite(t, c.Root, "large.txt", "12345")
	f := newCoreFixture(t, loaded)
	f.login("env-admin", "test-environment-password-never-echo")
	if status, body := f.post("text_edit", map[string]any{"items": operationItems("one.txt", false), "text": "12345"}); status != 400 {
		t.Fatalf("file alias overrode text limit: %d %s", status, body)
	}
	if status, body := f.post("zip", map[string]any{"items": []Item{{Path: "one.txt"}, {Path: "two.txt"}}, "name": "too-many.zip"}); status != 400 {
		t.Fatalf("file alias overrode archive entry limit: %d %s", status, body)
	}
	if status, body := f.post("zip", map[string]any{"items": operationItems("large.txt", false), "name": "too-large.zip"}); status != 400 {
		t.Fatalf("file alias overrode archive size limit: %d %s", status, body)
	}
	if body, err := os.ReadFile(filepath.Join(c.Root, "one.txt")); err != nil || string(body) != "1" {
		t.Fatal("rejected text edit changed source")
	}
}

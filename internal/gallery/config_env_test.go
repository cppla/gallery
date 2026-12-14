package gallery

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func cleanGalleryEnv(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GALLERY_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestEveryDeclaredOptionSupportsEnvironment(t *testing.T) {
	cleanGalleryEnv(t)
	expected := map[string]any{}
	for key, example := range DefaultConfig().Options {
		if key == "root" {
			continue
		}
		value := "literal-value"
		switch example.(type) {
		case bool:
			value = "true"
			expected[key] = true
		case int, int64:
			value = "4321"
			expected[key] = int64(4321)
		case string:
			expected[key] = value
		default:
			t.Fatalf("missing environment type for %s", key)
		}
		t.Setenv("GALLERY_"+strings.ToUpper(key), value)
	}
	cfg, err := LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range expected {
		if !reflect.DeepEqual(cfg.Options[key], value) {
			t.Errorf("%s: got %#v, want %#v", key, cfg.Options[key], value)
		}
	}
}

func TestEnvironmentOverridesStartupJSON(t *testing.T) {
	cleanGalleryEnv(t)
	name := filepath.Join(t.TempDir(), "config.json")
	data := []byte(`{"allow_settings":false,"upload_max_filesize":1,"start_path":"old","files_include":"old","username":"old","password":"old"}`)
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"ROOT": t.TempDir(), "STATE_DIR": t.TempDir(), "LISTEN": "127.0.0.1:12345", "ALLOW_SETTINGS": "true", "UPLOAD_MAX_FILESIZE": "104857600", "START_PATH": "相册/2026", "FILES_INCLUDE": "", "USERNAME": "new-admin", "PASSWORD": "new-password", "IMAGE_RESIZE_DIMENSIONS_ALLOWED": "[320,480,960]"} {
		t.Setenv("GALLERY_"+k, v)
	}
	cfg, err := LoadConfig(name)
	if err != nil {
		t.Fatal(err)
	}
	if !boolValue(cfg.Options["allow_settings"]) || intValue(cfg.Options["upload_max_filesize"]) != 104857600 || cfg.Options["start_path"] != "相册/2026" || cfg.Options["files_include"] != "" || cfg.Options["username"] != "new-admin" {
		t.Fatalf("environment options were not applied")
	}
	if cfg.Root != os.Getenv("GALLERY_ROOT") || cfg.StateDir != os.Getenv("GALLERY_STATE_DIR") || cfg.Listen != "127.0.0.1:12345" {
		t.Fatal("environment deployment paths not applied")
	}
	if !reflect.DeepEqual(cfg.Options["image_resize_dimensions_allowed"], []any{int64(320), int64(480), int64(960)}) {
		t.Fatal("dimension array not parsed")
	}
	if cfg.optionOverrides["files_include"] != "" || !boolValue(cfg.optionOverrides["allow_settings"]) {
		t.Fatal("empty/boolean environment override not retained")
	}
}

func TestInvalidEnvironmentIsRejectedWithoutDisclosingValues(t *testing.T) {
	cases := []struct{ key, value string }{
		{"ALLOW_UPLOAD", "secret-invalid-boolean"}, {"MAX_REQUEST_BYTES", "secret-invalid-number"}, {"MAX_REQUEST_BYTES", "-1"}, {"MAX_REQUEST_BYTES", "99999999999999999999999999"},
		{"IMAGE_RESIZE_DIMENSIONS_ALLOWED", "[1,9000]"}, {"IMAGE_RESIZE_DIMENSIONS_ALLOWED", "[\"secret-invalid-dimension\"]"},
		{"USERS", `{"secret-user":{"password":"secret-password",`}, {"USERS", "null"}, {"USERS", "[]"},
	}
	for i, tc := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			cleanGalleryEnv(t)
			t.Setenv("GALLERY_"+tc.key, tc.value)
			_, err := LoadConfig("")
			if err == nil {
				t.Fatal("expected invalid environment error")
			}
			if strings.Contains(err.Error(), "secret-") || !strings.Contains(err.Error(), "GALLERY_"+tc.key) {
				t.Fatalf("bad diagnostic: %s", err)
			}
		})
	}
}

func TestUsersJSONAndPasswordFileEnvironment(t *testing.T) {
	cleanGalleryEnv(t)
	users := map[string]map[string]any{"viewer": {"password": "fixture-viewer-password", "root": "相册", "allow_all": false}}
	raw, err := json.Marshal(users)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GALLERY_USERS", string(raw))
	t.Setenv("GALLERY_USERNAME", "admin")
	t.Setenv("GALLERY_PASSWORD", "overridden-password")
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte("file-password\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GALLERY_PASSWORD_FILE", file)
	cfg, err := LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.usersFromEnvironment || !reflect.DeepEqual(cfg.Users, users) {
		t.Fatal("users JSON not applied")
	}
	if cfg.Options["password"] != "file-password" || cfg.credentialOverrides["password"] != "file-password" {
		t.Fatal("password file did not take precedence")
	}
}

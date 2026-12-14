package gallery

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPasswordByteBoundaries(t *testing.T) {
	for _, account := range []string{"administrator", "named user"} {
		for _, tc := range []struct {
			name, password string
			valid          bool
		}{
			{"ASCII exact", strings.Repeat("a", maxPasswordBytes), true},
			{"ASCII over", strings.Repeat("a", maxPasswordBytes+1), false},
			{"Unicode exact", strings.Repeat("密", maxPasswordBytes/3) + "a", true},
			{"Unicode over", strings.Repeat("密", maxPasswordBytes/3) + "ab", false},
		} {
			t.Run(account+"/"+tc.name, func(t *testing.T) {
				cfg := coreConfig(t)
				cfg.Options["username"], cfg.Options["password"] = "admin", "existing-admin-password"
				user := "admin"
				if account == "named user" {
					user = "reader"
					cfg.Users[user] = map[string]any{"password": tc.password}
				} else {
					cfg.Options["password"] = tc.password
				}
				if !tc.valid {
					assertInvalidPasswordStartup(t, cfg, tc.password)
					return
				}
				f := newCoreFixture(t, cfg)
				status, body, _ := f.request("GET", "/api/session", nil, passwordBasicHeader(user, tc.password))
				var session map[string]any
				if status != http.StatusOK || json.Unmarshal(body, &session) != nil || session["authenticated"] != true || session["username"] != user {
					t.Fatalf("accepted boundary password failed authentication: status %d", status)
				}
			})
		}
	}
}

func passwordBasicHeader(user, password string) map[string]string {
	return map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))}
}

func assertInvalidPasswordStartup(t *testing.T, cfg Config, supplied string) {
	t.Helper()
	s, err := NewServer(cfg)
	if err == nil {
		s.Close()
		t.Fatal("startup accepted a password authentication cannot use")
	}
	if err.Error() != "password must be at most 65536 bytes" {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if strings.Contains(err.Error(), supplied) {
		t.Fatal("validation disclosed submitted password")
	}
}

func TestPasswordValidationFromConfigurationSources(t *testing.T) {
	for _, source := range []string{"environment", "JSON", "runtime", "password file", "users environment"} {
		t.Run(source, func(t *testing.T) {
			cleanGalleryEnv(t)
			cfg := coreConfig(t)
			cfg.Options["username"], cfg.Options["password"] = "admin", "existing-source-password"
			password := strings.Repeat("s", maxPasswordBytes+1)
			var err error
			switch source {
			case "environment", "password file", "users environment":
				t.Setenv("GALLERY_ROOT", cfg.Root)
				t.Setenv("GALLERY_STATE_DIR", cfg.StateDir)
				t.Setenv("GALLERY_USERNAME", "admin")
				t.Setenv("GALLERY_PASSWORD", "existing-source-password")
				switch source {
				case "environment":
					t.Setenv("GALLERY_PASSWORD", password)
				case "password file":
					file := filepath.Join(t.TempDir(), "password")
					if err := os.WriteFile(file, []byte(password+"\r\n"), 0600); err != nil {
						t.Fatal(err)
					}
					t.Setenv("GALLERY_PASSWORD_FILE", file)
				case "users environment":
					data, _ := json.Marshal(map[string]any{"reader": map[string]any{"password": password}})
					t.Setenv("GALLERY_USERS", string(data))
				}
				cfg, err = LoadConfig("")
			case "JSON":
				file := filepath.Join(t.TempDir(), "gallery.json")
				data, _ := json.Marshal(map[string]any{"root": cfg.Root, "state_dir": cfg.StateDir, "username": "admin", "password": password})
				if err := os.WriteFile(file, data, 0600); err != nil {
					t.Fatal(err)
				}
				cfg, err = LoadConfig(file)
			case "runtime":
				adminSaveRuntime(t, cfg, runtimeConfig{Options: map[string]any{"password": password}})
			}
			if err != nil {
				t.Fatal(err)
			}
			assertInvalidPasswordStartup(t, cfg, password)
		})
	}
}

func TestPasswordRejectedSettingsPreserveAccountsAndSessions(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "unchanged-admin-password"
	cfg.Options["allow_settings"] = true
	cfg.Users["reader"] = map[string]any{"password": "unchanged-reader-password"}
	f := newCoreFixture(t, cfg)
	f.login("admin", "unchanged-admin-password")
	if status, _ := f.post("settings", Params{"is_default": true, "data": Params{"layout": "grid"}}); status != http.StatusOK {
		t.Fatalf("initial persistence status %d", status)
	}
	f.refreshSession()
	f.login("admin", "unchanged-admin-password")
	runtimePath := filepath.Join(cfg.StateDir, "runtime.json")
	before, err := os.ReadFile(runtimePath)
	if err != nil {
		t.Fatal(err)
	}
	generation := f.app.generation
	password := strings.Repeat("x", maxPasswordBytes+1)
	for _, change := range []Params{
		{"is_default": true, "data": Params{"password": password, "layout": "rows"}},
		{"username": "reader", "data": Params{"password": password, "allow_delete": true}},
		{"username": "new-user", "is_new": true, "data": Params{"password": password}},
	} {
		status, body := f.post("settings", change)
		if status != http.StatusBadRequest || bytes.Contains(body, []byte(password)) {
			t.Fatalf("overlong settings password: status %d", status)
		}
		after, err := os.ReadFile(runtimePath)
		if err != nil || !bytes.Equal(before, after) || f.app.generation != generation {
			t.Fatal("rejected password changed persisted configuration or revoked sessions")
		}
		if session := f.refreshSession(); session["authenticated"] != true || session["username"] != "admin" {
			t.Fatal("rejected password revoked existing administrator session")
		}
		for user, old := range map[string]string{"admin": "unchanged-admin-password", "reader": "unchanged-reader-password"} {
			if status, _, _ := f.request("GET", "/api/session", nil, passwordBasicHeader(user, old)); status != http.StatusOK {
				t.Fatalf("rejected password broke existing %s credential: %d", user, status)
			}
		}
		if _, exists := f.app.cfg.Users["new-user"]; exists {
			t.Fatal("rejected password created an unusable account")
		}
	}
}

func TestPasswordWebLoginEncodedBoundary(t *testing.T) {
	for _, format := range []string{"JSON", "form"} {
		for _, tc := range []struct{ label, password string }{
			{"ASCII", strings.Repeat("p", maxPasswordBytes)},
			{"Unicode", strings.Repeat("密", maxPasswordBytes/3) + "a"},
			{"escaped controls", strings.Repeat("\x01", maxPasswordBytes)},
		} {
			t.Run(format+"/"+tc.label, func(t *testing.T) {
				cfg := coreConfig(t)
				cfg.Options["username"], cfg.Options["password"] = "admin", tc.password
				f := newCoreFixture(t, cfg)
				var body string
				contentType, want := "application/json", http.StatusOK
				if format == "JSON" {
					encoded, err := json.Marshal(Params{"username": "admin", "password": tc.password})
					if err != nil {
						t.Fatal(err)
					}
					body = string(encoded)
				} else {
					contentType, want = "application/x-www-form-urlencoded", http.StatusSeeOther
					body = url.Values{"username": {"admin"}, "password": {tc.password}}.Encode()
				}
				req, err := http.NewRequest(http.MethodPost, f.server.URL+"/api/login", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", contentType)
				req.Header.Set("X-Gallery-CSRF", f.token)
				res, err := f.client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
				if res.StatusCode != want {
					t.Fatalf("%d-byte password encoded in %d-byte %s body: status %d, want %d", len(tc.password), len(body), format, res.StatusCode, want)
				}
				if session := f.refreshSession(); session["authenticated"] != true || session["username"] != "admin" {
					t.Fatal("accepted long login did not create an authenticated session")
				}
			})
		}
	}
}

func TestPasswordLoginBodyRemainsBounded(t *testing.T) {
	for _, mediaType := range []string{"application/json", "application/x-www-form-urlencoded"} {
		for _, chunked := range []bool{false, true} {
			t.Run(mediaType+map[bool]string{false: "/length", true: "/chunked"}[chunked], func(t *testing.T) {
				f := logoutFixture(t)
				body := "{}" + strings.Repeat(" ", maxLoginBodyBytes)
				if mediaType != "application/json" {
					body = "unused=" + strings.Repeat("x", maxLoginBodyBytes)
				}
				var reader io.Reader = strings.NewReader(body)
				if chunked {
					reader = io.NopCloser(reader)
				}
				req, err := http.NewRequest(http.MethodPost, f.server.URL+"/api/login", reader)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", mediaType)
				req.Header.Set("X-Gallery-CSRF", f.token)
				res, err := f.client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
				if res.StatusCode != http.StatusRequestEntityTooLarge || !res.Close {
					t.Fatalf("oversized login body status %d, close %v", res.StatusCode, res.Close)
				}
				if session := f.refreshSession(); session["authenticated"] != false {
					t.Fatal("oversized login request created a session")
				}
			})
		}
	}
}

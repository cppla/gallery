package gallery

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type coreFixture struct {
	t      *testing.T
	app    *Server
	server *httptest.Server
	client *http.Client
	cfg    Config
	token  string
}

func coreConfig(t *testing.T) Config {
	t.Helper()
	c := DefaultConfig()
	c.Root, c.StateDir = t.TempDir(), t.TempDir()
	return c
}

// Optional services can create private directories during startup. Compare the
// initialized fixture with its state after the rejected request.
func expectUnchangedRootEntries(t *testing.T, root string) {
	t.Helper()
	before, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		after, err := os.ReadDir(root)
		if err != nil {
			t.Error(err)
			return
		}
		if !slices.EqualFunc(before, after, func(a, b os.DirEntry) bool {
			return a.Name() == b.Name() && a.Type() == b.Type()
		}) {
			t.Errorf("root entries changed after rejected request: before %v, after %v", before, after)
		}
	})
}

func newCoreFixture(t *testing.T, cfg Config) *coreFixture {
	t.Helper()
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(func() { ts.Close(); s.Close() })
	jar, _ := cookiejar.New(nil)
	f := &coreFixture{t: t, app: s, server: ts, cfg: cfg, client: &http.Client{Jar: jar, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}
	f.refreshSession()
	return f
}

func (f *coreFixture) request(method, target string, data any, headers map[string]string) (int, []byte, http.Header) {
	f.t.Helper()
	var body io.Reader
	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			f.t.Fatal(err)
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequest(method, f.server.URL+target, body)
	if err != nil {
		f.t.Fatal(err)
	}
	if data != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	resp, err := f.client.Do(r)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, b, resp.Header
}

func (f *coreFixture) refreshSession() map[string]any {
	f.t.Helper()
	status, b, _ := f.request("GET", "/api/session", nil, nil)
	var out map[string]any
	if status != 200 || json.Unmarshal(b, &out) != nil {
		f.t.Fatalf("session %d: %s", status, b)
	}
	f.token, _ = out["csrf_token"].(string)
	if f.token == "" {
		f.t.Fatal("missing CSRF token")
	}
	return out
}

func (f *coreFixture) post(action string, data any) (int, []byte) {
	f.t.Helper()
	status, b, _ := f.request("POST", "/api/"+action, data, map[string]string{"X-Gallery-CSRF": f.token})
	return status, b
}

func (f *coreFixture) login(user, password string) {
	f.t.Helper()
	status, b := f.post("login", map[string]any{"username": user, "password": password})
	var out map[string]any
	if status != 200 || json.Unmarshal(b, &out) != nil || out["success"] != true {
		f.t.Fatalf("login %d: %s", status, b)
	}
	f.token, _ = out["session_token"].(string)
	if f.token == "" {
		f.t.Fatal("missing rotated CSRF token")
	}
}

func coreWrite(t *testing.T, root, name, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestCoreAnonymousWritesAndCSRF(t *testing.T) {
	c := coreConfig(t)
	coreWrite(t, c.Root, "readme.txt", "readable")
	f := newCoreFixture(t, c)
	if status, b, _ := f.request("GET", "/readme.txt", nil, nil); status != 200 || string(b) != "readable" {
		t.Fatalf("public read %d: %s", status, b)
	}
	data := map[string]any{"items": operationItems("", true), "name": "created.txt"}
	if status, b := f.post("new_file", data); status != 403 {
		t.Fatalf("anonymous write %d: %s", status, b)
	}
	if _, err := os.Stat(filepath.Join(c.Root, "created.txt")); !os.IsNotExist(err) {
		t.Fatal("anonymous mutation reached filesystem")
	}

	c = coreConfig(t)
	c.Options["allow_anonymous_write"] = true
	f = newCoreFixture(t, c)
	for label, headers := range map[string]map[string]string{
		"missing token": {}, "wrong token": {"X-Gallery-CSRF": "wrong"},
		"cross origin": {"X-Gallery-CSRF": f.token, "Origin": "https://unrelated.example"},
		"cross site":   {"X-Gallery-CSRF": f.token, "Sec-Fetch-Site": "cross-site"},
	} {
		t.Run(label, func(t *testing.T) {
			if status, b, _ := f.request("POST", "/api/new_file", data, headers); status != 403 {
				t.Fatalf("%d: %s", status, b)
			}
		})
	}
	if status, b := f.post("new_file", data); status != 200 {
		t.Fatalf("valid CSRF %d: %s", status, b)
	}
}

func TestCoreLoginRotatesAndExpiresSession(t *testing.T) {
	c := coreConfig(t)
	c.Options["username"] = "Admin"
	c.Options["password"] = "test-only-admin-password"
	coreWrite(t, c.Root, "private.txt", "private contents")
	f := newCoreFixture(t, c)
	oldToken := f.token
	u, _ := url.Parse(f.server.URL)
	oldCookie := f.client.Jar.Cookies(u)[0].Value
	if status, b, _ := f.request("GET", "/api/file?file=private.txt", nil, nil); status != 401 {
		t.Fatalf("private API %d: %s", status, b)
	}
	if status, b, _ := f.request("POST", "/api/login", map[string]any{"username": "Admin", "password": "test-only-admin-password"}, nil); status != 403 {
		t.Fatalf("login CSRF %d: %s", status, b)
	}
	f.login("admin", "test-only-admin-password")
	newCookie := f.client.Jar.Cookies(u)[0].Value
	if oldCookie == newCookie || oldToken == f.token {
		t.Fatal("login did not rotate session ID and CSRF token")
	}
	if status, b, _ := f.request("GET", "/private.txt", nil, nil); status != 200 || string(b) != "private contents" {
		t.Fatalf("authenticated read %d: %s", status, b)
	}
	if status, b, _ := f.request("POST", "/api/new_file", map[string]any{"items": operationItems("", true), "name": "new.txt"}, map[string]string{"X-Gallery-CSRF": oldToken}); status != 403 {
		t.Fatalf("old token accepted %d: %s", status, b)
	}
	f.app.mu.RLock()
	_, exists := f.app.sessions[oldCookie]
	f.app.mu.RUnlock()
	if exists {
		t.Fatal("old session remained valid after login")
	}
	f.app.mu.Lock()
	sess := f.app.sessions[newCookie]
	sess.Generation--
	f.app.sessions[newCookie] = sess
	f.app.mu.Unlock()
	if status, b, _ := f.request("GET", "/api/file?file=private.txt", nil, nil); status != 401 {
		t.Fatalf("revoked session %d: %s", status, b)
	}
}

func TestCoreUsersAreReadOnlyWithoutExplicitPermission(t *testing.T) {
	c := coreConfig(t)
	c.Options["username"] = "admin"
	c.Options["password"] = "administrator-test-only"
	c.Options["allow_settings"] = true
	c.Options["allow_tasks"] = true
	c.Options["allow_tests"] = true
	c.Options["clean_cache_allow_manual"] = true
	c.Users["viewer"] = map[string]any{"password": "viewer-test-only"}
	c.Users["editor"] = map[string]any{"password": "editor-test-only", "allow_all": true, "allow_new_file": false}
	f := newCoreFixture(t, c)
	f.login("viewer", "viewer-test-only")
	for _, action := range []string{"new_file", "settings", "tasks", "clean_cache"} {
		if status, b := f.post(action, map[string]any{"items": operationItems("", true), "name": "denied.txt", "load": true}); status != 403 {
			t.Fatalf("viewer inherited %s %d: %s", action, status, b)
		}
	}
	if status, b, _ := f.request("GET", "/api/tests", nil, nil); status != 403 {
		t.Fatalf("viewer inherited tests %d: %s", status, b)
	}
	f.login("editor", "editor-test-only")
	if status, b := f.post("new_file", map[string]any{"items": operationItems("", true), "name": "denied.txt"}); status != 403 {
		t.Fatalf("allow_all overrode explicit denial %d: %s", status, b)
	}
	if status, b := f.post("new_folder", map[string]any{"items": operationItems("", true), "name": "allowed"}); status != 200 {
		t.Fatalf("explicit allow_all %d: %s", status, b)
	}
}

func TestCoreUserRootContainsAllFileRoutes(t *testing.T) {
	c := coreConfig(t)
	c.Options["username"] = "admin"
	c.Options["password"] = "administrator-test-only"
	coreWrite(t, c.Root, "personal/own.txt", "personal")
	coreWrite(t, c.Root, "private.txt", "outside user root")
	if err := os.Symlink("../private.txt", filepath.Join(c.Root, "personal", "escape.txt")); err != nil {
		t.Fatal(err)
	}
	c.Users["member"] = map[string]any{"password": "member-test-only", "root": "personal", "allow_all": true}
	f := newCoreFixture(t, c)
	f.login("member", "member-test-only")
	if status, b, _ := f.request("GET", "/own.txt", nil, nil); status != 200 || string(b) != "personal" {
		t.Fatalf("own root %d: %s", status, b)
	}
	for _, name := range []string{"../private.txt", "escape.txt", "personal/own.txt", "/private.txt"} {
		for _, action := range []string{"file", "download"} {
			if status, b, _ := f.request("GET", "/api/"+action+"?file="+url.QueryEscape(name), nil, nil); status == 200 || bytes.Contains(b, []byte("outside user root")) {
				t.Fatalf("escaped via %s %q: %d %s", action, name, status, b)
			}
		}
		if status, b := f.post("load_text_file", map[string]any{"file": name}); status == 200 {
			t.Fatalf("text escaped %q: %s", name, b)
		}
	}
	if status, b := f.post("new_file", map[string]any{"items": operationItems("", true), "name": "member.txt"}); status != 200 {
		t.Fatalf("member write %d: %s", status, b)
	}
	if _, err := os.Stat(filepath.Join(c.Root, "personal", "member.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.Root, "member.txt")); !os.IsNotExist(err) {
		t.Fatal("write escaped user root")
	}
}

func TestCoreFiltersProtectDirectAndArchiveReads(t *testing.T) {
	c := coreConfig(t)
	c.Options["files_include"] = `\.txt$`
	c.Options["files_exclude"] = `^private\.txt$`
	c.Options["dirs_include"] = `^public(?:/|$)`
	c.Options["dirs_exclude"] = `(?:^|/)hidden(?:/|$)`
	c.Options["download_dir"] = "zip"
	for name, body := range map[string]string{"public/allowed.txt": "allowed", "public/private.txt": "file secret", "public/hidden/nested.txt": "directory secret", "secret/secret.txt": "outside include", "public/image.jpg": "excluded extension"} {
		coreWrite(t, c.Root, name, body)
	}
	if err := os.Symlink("private.txt", filepath.Join(c.Root, "public", "alias.txt")); err != nil {
		t.Fatal(err)
	}
	f := newCoreFixture(t, c)
	if status, b, _ := f.request("GET", "/public/allowed.txt", nil, nil); status != 200 || string(b) != "allowed" {
		t.Fatalf("allowed %d: %s", status, b)
	}
	for _, name := range []string{"public/private.txt", "public/hidden/nested.txt", "secret/secret.txt", "public/image.jpg", "public/alias.txt"} {
		for _, target := range []string{"/" + name, "/api/download?file=" + url.QueryEscape(name)} {
			if status, b, _ := f.request("GET", target, nil, nil); status == 200 {
				t.Fatalf("filter bypass %s: %s", target, b)
			}
		}
		if status, b := f.post("load_text_file", map[string]any{"file": name}); status == 200 {
			t.Fatalf("text filter bypass %s: %s", name, b)
		}
	}
	status, b, _ := f.request("GET", "/api/download_dir_zip?dir=public", nil, nil)
	if status != 200 {
		t.Fatalf("filtered archive %d: %s", status, b)
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range z.File {
		if !entry.FileInfo().IsDir() && entry.Name != "public/allowed.txt" {
			t.Fatalf("filtered archive disclosed %q", entry.Name)
		}
	}
}

func TestCoreSettingsPersistAndRevokeSessions(t *testing.T) {
	c := coreConfig(t)
	c.Options["username"] = "admin"
	c.Options["password"] = "administrator-test-only"
	c.Options["allow_settings"] = true
	coreWrite(t, c.Root, "private.txt", "private")
	f := newCoreFixture(t, c)
	f.login("admin", "administrator-test-only")
	if status, b := f.post("settings", map[string]any{"is_default": true, "data": map[string]any{"layout": "columns"}}); status != 200 {
		t.Fatalf("settings %d: %s", status, b)
	}
	if status, b, _ := f.request("GET", "/api/file?file=private.txt", nil, nil); status != 401 {
		t.Fatalf("old session after settings %d: %s", status, b)
	}
	runtimePath := filepath.Join(c.StateDir, "runtime.json")
	data, err := os.ReadFile(runtimePath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("administrator-test-only")) {
		t.Fatal("persisted plaintext password")
	}
	info, err := os.Stat(runtimePath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("runtime file permission %v %v", info, err)
	}
	f2 := newCoreFixture(t, c)
	f2.login("admin", "administrator-test-only")
	status, b := f2.post("settings", map[string]any{"load": true})
	var settings map[string]map[string]any
	if status != 200 || json.Unmarshal(b, &settings) != nil || settings["default"]["layout"] != "columns" {
		t.Fatalf("persisted setting %d: %s", status, b)
	}
	for _, name := range []string{"runtime.json", "../runtime.json"} {
		if status, b, _ := f2.request("GET", "/api/file?file="+url.QueryEscape(name), nil, nil); status == 200 {
			t.Fatalf("runtime served: %s", b)
		}
	}
	// Replacing only the test fixture's persistence path with a directory forces
	// an atomic rename failure without relying on Unix permissions or root UID.
	if err := os.Remove(runtimePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(runtimePath, 0700); err != nil {
		t.Fatal(err)
	}
	if status, b := f2.post("settings", map[string]any{"is_default": true, "data": map[string]any{"layout": "rows"}}); status != 500 {
		t.Fatalf("forced persistence failure %d: %s", status, b)
	}
	status, b = f2.post("settings", map[string]any{"load": true})
	if status != 200 || json.Unmarshal(b, &settings) != nil || settings["default"]["layout"] != "columns" {
		t.Fatalf("failed save changed live configuration %d: %s", status, b)
	}
}

func TestCoreLongPasswordsRemainHashedAndDistinct(t *testing.T) {
	password := strings.Repeat("长", 40) + "first"
	stored := stringValue(hashPassword(password))
	if stored == password || !strings.HasPrefix(stored, longPasswordPrefix) {
		t.Fatal("long password was not securely hashed")
	}
	if !passwordMatch(stored, password) || passwordMatch(stored, strings.Repeat("长", 40)+"second") {
		t.Fatal("long password comparison lost suffix distinction")
	}
	if stringValue(hashPassword(stored)) != stored {
		t.Fatal("existing long password hash was rehashed")
	}
}

func TestCoreRootAndStateMustBeSeparate(t *testing.T) {
	c := coreConfig(t)
	c.StateDir = filepath.Join(c.Root, "state")
	if s, err := NewServer(c); err == nil {
		s.Close()
		t.Fatal("nested state directory accepted")
	}
	c = coreConfig(t)
	alias := filepath.Join(t.TempDir(), "root-alias")
	if err := os.Symlink(c.Root, alias); err != nil {
		t.Fatal(err)
	}
	c.StateDir = alias
	if s, err := NewServer(c); err == nil {
		s.Close()
		t.Fatal("symlink alias bypassed state/root separation")
	}
}

func TestCoreExcludedDirectoryProtectsDescendants(t *testing.T) {
	c := coreConfig(t)
	c.Options["dirs_exclude"] = `^hidden$`
	coreWrite(t, c.Root, "hidden/nested/secret.txt", "private ancestor contents")
	f := newCoreFixture(t, c)
	for _, target := range []string{"/hidden/nested/secret.txt", "/api/download?file=hidden/nested/secret.txt"} {
		if status, body, _ := f.request("GET", target, nil, nil); status == 200 {
			t.Fatalf("excluded ancestor bypass via %s: %s", target, body)
		}
	}
}

func TestCoreDeploymentConfigurationOverridesPersistedSettings(t *testing.T) {
	c := coreConfig(t)
	configFile := filepath.Join(t.TempDir(), "settings.json")
	configData, _ := json.Marshal(map[string]any{"root": c.Root, "state_dir": c.StateDir, "username": "file-admin", "password": "file-password", "allow_settings": true, "max_request_bytes": 1234567})
	if err := os.WriteFile(configFile, configData, 0600); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(secretFile, []byte("deployed-password\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GALLERY_ROOT", c.Root)
	t.Setenv("GALLERY_STATE_DIR", c.StateDir)
	t.Setenv("GALLERY_LISTEN", "127.0.0.1:8080")
	t.Setenv("GALLERY_USERNAME", "deployed-admin")
	t.Setenv("GALLERY_PASSWORD", "environment-password")
	t.Setenv("GALLERY_PASSWORD_FILE", secretFile)
	runtimeData, _ := json.Marshal(runtimeConfig{Options: map[string]any{"username": "stale-admin", "password": "stale-password", "allow_anonymous_write": true, "max_request_bytes": 1, "ffmpeg_path": "untrusted-executable", "layout": "columns"}})
	if err := os.WriteFile(filepath.Join(c.StateDir, "runtime.json"), runtimeData, 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(configFile)
	if err != nil {
		t.Fatal(err)
	}
	f := newCoreFixture(t, loaded)
	f.login("deployed-admin", "deployed-password")
	if _, valid := f.app.credentials("stale-admin", "stale-password"); valid {
		t.Fatal("persisted credentials overrode deployment environment")
	}
	if _, valid := f.app.credentials("deployed-admin", "environment-password"); valid {
		t.Fatal("environment value overrode password file")
	}
	if boolValue(f.app.cfg.Options["allow_anonymous_write"]) || intValue(f.app.cfg.Options["max_request_bytes"]) != 1234567 || stringValue(f.app.cfg.Options["ffmpeg_path"]) != "ffmpeg" {
		t.Fatal("persisted runtime replaced deployment options")
	}
	if stringValue(f.app.cfg.Options["layout"]) != "columns" {
		t.Fatal("ordinary runtime option was lost")
	}
	for _, data := range []map[string]any{{"username": "replacement"}, {"password": "replacement-password"}, {"allow_anonymous_write": true}, {"max_request_bytes": 99999999}, {"ffmpeg_path": "replacement"}} {
		if status, b := f.post("settings", map[string]any{"is_default": true, "data": data}); status != 400 {
			t.Fatalf("deployment setting modification accepted %#v: %d %s", data, status, b)
		}
	}
	if status, b := f.post("settings", map[string]any{"is_default": true, "data": map[string]any{"username": "deployed-admin", "password": "deployed-password", "layout": "rows"}}); status != 200 {
		t.Fatalf("unchanged deployment credentials blocked ordinary settings %d: %s", status, b)
	}
	f2 := newCoreFixture(t, loaded)
	f2.login("deployed-admin", "deployed-password")
}

func TestPlainPasswordWithHashLikePrefix(t *testing.T) {
	for _, plain := range []string{"$2not-a-hash-password", "$gallery-sha256-bcrypt$not-a-hash"} {
		hashed := stringValue(hashPassword(plain))
		if hashed == plain || !passwordMatch(hashed, plain) {
			t.Fatal("hash-like plaintext password cannot authenticate")
		}
	}
}

package gallery

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIdentityRejectsCollidingAccountsAtStartup(t *testing.T) {
	for _, tc := range []struct {
		name, admin, first, second string
	}{
		{"administrator long s", "boss", "boſs", ""},
		{"sibling long s", "admin", "boss", "boſs"},
		{"administrator final sigma", "οσ", "ος", ""},
		{"sibling case", "admin", "Reader", "reader"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := coreConfig(t)
			cfg.Options["username"], cfg.Options["password"] = tc.admin, "administrator-password"
			cfg.Users[tc.first] = map[string]any{"password": "ordinary-password"}
			if tc.second != "" {
				cfg.Users[tc.second] = map[string]any{"password": "second-password"}
			}
			s, err := NewServer(cfg)
			if err == nil {
				s.Close()
				t.Fatal("accepted ambiguous account identities")
			}
			if !strings.Contains(err.Error(), "duplicate username") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestIdentityRejectsCollidingRuntimeAccounts(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "boss", "administrator-password"
	adminSaveRuntime(t, cfg, runtimeConfig{Users: map[string]map[string]any{
		"boſs": {"password": "ordinary-password", "allow_all": false},
	}})
	if s, err := NewServer(cfg); err == nil {
		s.Close()
		t.Fatal("persisted colliding account bypassed startup validation")
	}
}

func TestIdentityRejectsSettingsCollisionsWithoutChangingAccounts(t *testing.T) {
	for _, tc := range []struct {
		name, admin string
		payload     map[string]any
	}{
		{"create administrator alias", "boss", map[string]any{"username": "boſs", "is_new": true}},
		{"rename into administrator alias", "boss", map[string]any{"username": "reader", "new_name": "boſs"}},
		{"create sibling alias", "owner", map[string]any{"username": "boſs", "is_new": true}},
		{"rename into sibling alias", "owner", map[string]any{"username": "reader", "new_name": "boſs"}},
		{"rename administrator into sibling alias", "owner", map[string]any{"is_default": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := coreConfig(t)
			cfg.Options["username"], cfg.Options["password"] = tc.admin, "administrator-password"
			cfg.Options["allow_settings"] = true
			cfg.Users["reader"] = map[string]any{"password": "reader-password", "allow_all": false}
			if tc.admin != "boss" {
				cfg.Users["boss"] = map[string]any{"password": "boss-reader-password", "allow_all": false}
			}
			f := newCoreFixture(t, cfg)
			f.login(tc.admin, "administrator-password")
			generation := f.app.generation
			payload := cloneMap(tc.payload)
			payload["data"] = map[string]any{"password": "submitted-password", "allow_all": false}
			if boolValue(payload["is_default"]) {
				payload["data"] = map[string]any{"username": "boſs"}
			}
			status, body := f.post("settings", payload)
			if status != http.StatusBadRequest && status != http.StatusConflict {
				t.Fatalf("colliding settings accepted: %d %s", status, body)
			}
			if f.app.generation != generation {
				t.Fatal("rejected settings revoked valid sessions")
			}
			if _, err := os.Stat(filepath.Join(cfg.StateDir, "runtime.json")); !os.IsNotExist(err) {
				t.Fatalf("rejected settings were persisted: %v", err)
			}
			if _, valid := f.app.credentials(tc.admin, "submitted-password"); valid {
				t.Fatal("rejected password changed the administrator")
			}
			if _, valid := f.app.credentials(tc.admin, "administrator-password"); !valid {
				t.Fatal("administrator credentials changed after rejection")
			}
			if status, body := f.post("settings", map[string]any{"load": true}); status != http.StatusOK {
				t.Fatalf("rejected settings disrupted the active administrator: %d %s", status, body)
			}
		})
	}
}

func TestIdentityLoginKeepsCaseAliasesAndDistinctUnicodeUsers(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "Boss", "administrator-password"
	cfg.Options["allow_settings"] = true
	cfg.Users["读者"] = map[string]any{"password": "reader-password", "allow_all": false}
	cfg.Users["οσ"] = map[string]any{"password": "sigma-password", "allow_all": false}
	f := newCoreFixture(t, cfg)
	for _, tc := range []struct{ user, pass, canonical string }{
		{"bOsS", "administrator-password", "Boss"},
		{"boſs", "administrator-password", "Boss"},
		{"读者", "reader-password", "读者"},
		{"ος", "sigma-password", "οσ"},
	} {
		req, _ := http.NewRequest("GET", f.server.URL+"/api/session", nil)
		req.SetBasicAuth(tc.user, tc.pass)
		resp, err := f.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var session map[string]any
		err = json.NewDecoder(resp.Body).Decode(&session)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || session["username"] != tc.canonical {
			t.Fatalf("login for %q: status=%d session=%v error=%v", tc.user, resp.StatusCode, session, err)
		}
	}
	f.login("读者", "reader-password")
	if status, body := f.post("settings", map[string]any{"load": true}); status != http.StatusForbidden {
		t.Fatalf("ordinary Unicode user received administrator access: %d %s", status, body)
	}
}

func TestIdentityCacheWarmRequiresExactAccountAndMatchingPassword(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "boss", "administrator-password"
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.mu.Lock()
	clear(s.authSuccesses)
	s.warmConfiguredPasswordLocked("boſs", "administrator-password")
	s.warmConfiguredPasswordLocked("boss", "ordinary-password")
	if len(s.authSuccesses) != 0 {
		s.mu.Unlock()
		t.Fatal("warming an alias or incorrect password populated the authentication cache")
	}
	s.warmConfiguredPasswordLocked("boss", "administrator-password")
	if len(s.authSuccesses) != 1 {
		s.mu.Unlock()
		t.Fatal("correct exact-account credentials were not warmed")
	}
	s.mu.Unlock()
	r := httptest.NewRequest("GET", "http://gallery.test/api/session", nil)
	if _, _, status := s.authenticate(r, "boss", "ordinary-password"); status != http.StatusUnauthorized {
		t.Fatalf("incorrect warmed password authenticated: %d", status)
	}
	if name, _, status := s.authenticate(r, "BOSS", "administrator-password"); status != http.StatusOK || name != "boss" {
		t.Fatalf("valid cache entry lost case-insensitive login: %q %d", name, status)
	}
}

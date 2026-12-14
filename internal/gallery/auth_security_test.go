package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func authSecurityRequest(s *Server, method, target, peer, xff string, cookie *http.Cookie, body any, user, pass string) *httptest.ResponseRecorder {
	var buffer bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buffer).Encode(body)
	}
	r := httptest.NewRequest(method, target, &buffer)
	r.RemoteAddr = peer
	r.Header.Set("X-Forwarded-For", xff)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if user != "" {
		r.SetBasicAuth(user, pass)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func authSecurityServer(t *testing.T, storedPassword string) *Server {
	t.Helper()
	c := coreConfig(t)
	c.Options["username"] = "Admin"
	c.Options["password"] = storedPassword
	coreWrite(t, c.Root, "private.txt", "private fixture")
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(logger) })
	return s
}

func authSecuritySession(t *testing.T, s *Server) (*http.Cookie, string) {
	t.Helper()
	w := authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "203.0.113.10", nil, nil, "", "")
	var data map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || len(w.Result().Cookies()) != 1 {
		t.Fatalf("session: %d %s", w.Code, w.Body.String())
	}
	return w.Result().Cookies()[0], stringValue(data["csrf_token"])
}

func authSecurityLogin(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	cookie, token := authSecuritySession(t, s)
	w := authSecurityRequest(s, "POST", "http://gallery.test/api/login", "10.0.0.2:1234", "203.0.113.10", cookie, map[string]any{"username": "admin", "password": "security-test-password", "token": token}, "", "")
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	return w.Result().Cookies()[0]
}

func TestSecurityProxyFailuresDoNotLockValidCredentials(t *testing.T) {
	s := authSecurityServer(t, "security-test-password")
	cookie, token := authSecuritySession(t, s)
	for i := 0; i < 8; i++ {
		w := authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "198.51.100.20", nil, nil, "nonexistent-user", "wrong")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d", i, w.Code)
		}
	}
	w := authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "198.51.100.20", nil, nil, "nonexistent-user", "different-wrong")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("aggregate invalid-user rate not enforced: %d", w.Code)
	}
	w = authSecurityRequest(s, "POST", "http://gallery.test/api/login", "10.0.0.2:1234", "203.0.113.10", cookie, map[string]any{"username": "admin", "password": "security-test-password", "token": token}, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("unrelated proxy failures blocked valid login: %d %s", w.Code, w.Body.String())
	}
	w = authSecurityRequest(s, "GET", "http://gallery.test/api/file?file=private.txt", "10.0.0.2:1234", "203.0.113.10", nil, nil, "ADMIN", "security-test-password")
	if w.Code != http.StatusOK {
		t.Fatalf("valid Basic credentials were blocked: %d", w.Code)
	}
}

func TestSecurityVariedPasswordGuessesHaveShortAggregateBudget(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("security-test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	s := authSecurityServer(t, string(hash))
	for i := 0; i < 8; i++ {
		w := authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", fmt.Sprintf("198.51.100.%d", i), nil, nil, "admin", fmt.Sprintf("different-guess-%d", i))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("guess %d: %d", i, w.Code)
		}
	}
	w := authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "198.51.100.99", nil, nil, "admin", "new-password-guess")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("changing passwords/XFF bypassed peer budget: %d", w.Code)
	}
	// Advance the existing window without a timing-dependent one-second sleep.
	s.mu.Lock()
	for key, value := range s.attempts {
		value.Until = time.Now().Add(-time.Second)
		s.attempts[key] = value
	}
	s.mu.Unlock()
	w = authSecurityRequest(s, "GET", "http://gallery.test/api/file?file=private.txt", "10.0.0.2:1234", "203.0.113.10", nil, nil, "admin", "security-test-password")
	if w.Code != http.StatusOK {
		t.Fatalf("verification did not resume after short window: %d", w.Code)
	}
	s.mu.Lock()
	s.attempts["peer:10.0.0.2"] = loginAttempt{Count: 8, Until: time.Now().Add(time.Second)}
	s.attempts["global"] = loginAttempt{Count: 32, Until: time.Now().Add(time.Second)}
	s.mu.Unlock()
	w = authSecurityRequest(s, "GET", "http://gallery.test/api/file?file=private.txt", "10.0.0.2:1234", "203.0.113.10", nil, nil, "admin", "security-test-password")
	if w.Code != http.StatusOK {
		t.Fatalf("a successful verification was not cached: %d", w.Code)
	}
}

func TestSecurityGlobalVerificationBudgetAndRefill(t *testing.T) {
	s := authSecurityServer(t, "security-test-password")
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < 32; i++ {
		if !s.takeAuthBudgetLocked(fmt.Sprintf("192.0.2.%d", i/8), now) {
			t.Fatalf("budget refused allowed request %d", i)
		}
	}
	if s.takeAuthBudgetLocked("198.51.100.1", now) {
		t.Fatal("changing peer bypassed global guess budget")
	}
	if !s.takeAuthBudgetLocked("192.0.2.0", now.Add(time.Second)) {
		t.Fatal("verification budgets did not refill in one second")
	}
}

func TestSecurityAnonymousSessionsCannotEvictAdministrator(t *testing.T) {
	s := authSecurityServer(t, "security-test-password")
	cookie := authSecurityLogin(t, s)
	for i := 0; i < 10000; i++ {
		w := authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "198.51.100.20", nil, nil, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("anonymous session %d: %d", i, w.Code)
		}
	}
	s.mu.RLock()
	n := len(s.sessions)
	s.mu.RUnlock()
	if n != 1 {
		t.Fatalf("anonymous requests allocated server-side sessions: %d", n)
	}
	w := authSecurityRequest(s, "GET", "http://gallery.test/api/file?file=private.txt", "10.0.0.2:1234", "203.0.113.10", cookie, nil, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("anonymous churn evicted authenticated session: %d", w.Code)
	}
}

func TestSecurityAnonymousCookieIntegrityAndExpiration(t *testing.T) {
	s := authSecurityServer(t, "security-test-password")
	for _, mode := range []string{"tampered", "expired", "generation"} {
		t.Run(mode, func(t *testing.T) {
			cookie, token := authSecuritySession(t, s)
			parts := strings.Split(cookie.Value, ".")
			switch mode {
			case "tampered":
				parts[4] = strings.Repeat("0", 64)
				cookie.Value = strings.Join(parts, ".")
			case "expired":
				parts[2] = fmt.Sprint(time.Now().Add(-time.Minute).Unix())
				payload := strings.Join(parts[:5], ".")
				cookie.Value = payload + "." + s.authMAC("anonymous-cookie-v1", payload)
				token = s.authMAC("anonymous-csrf-v1", payload)
			case "generation":
				s.mu.Lock()
				s.generation++
				s.mu.Unlock()
			}
			w := authSecurityRequest(s, "POST", "http://gallery.test/api/login", "10.0.0.2:1234", "203.0.113.10", cookie, map[string]any{"username": "admin", "password": "security-test-password", "token": token}, "", "")
			if w.Code != http.StatusForbidden {
				t.Fatalf("%s anonymous cookie accepted: %d", mode, w.Code)
			}
		})
	}
}

func TestSecurityAuthenticatedCapacityDoesNotEvictExistingUsers(t *testing.T) {
	s := authSecurityServer(t, "security-test-password")
	cookie := authSecurityLogin(t, s)
	s.mu.Lock()
	for i := 1; i < maxAuthenticatedSessions; i++ {
		// Model a full shared table across accounts, each within its own quota.
		s.sessions[fmt.Sprintf("synthetic-%d", i)] = session{Username: fmt.Sprintf("Other-%d", i/maxSessionsPerAccount), Token: "synthetic-token", Expires: time.Now().Add(time.Hour), Generation: s.generation}
	}
	s.mu.Unlock()
	anonymousCookie, token := authSecuritySession(t, s)
	w := authSecurityRequest(s, "POST", "http://gallery.test/api/login", "10.0.0.2:1234", "203.0.113.10", anonymousCookie, map[string]any{"username": "admin", "password": "security-test-password", "token": token}, "", "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("capacity should refuse only the new login: %d", w.Code)
	}
	w = authSecurityRequest(s, "GET", "http://gallery.test/api/file?file=private.txt", "10.0.0.2:1234", "203.0.113.10", cookie, nil, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("new login displaced existing session: %d", w.Code)
	}
	// An existing browser can still rotate its own slot even when the shared
	// table is full. This does not create capacity or revoke another browser.
	currentToken := sessionQuotaToken(t, s, cookie, "Admin")
	w = sessionQuotaLogin(s, cookie, currentToken, "admin", "security-test-password")
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
		t.Fatalf("full-table rotation: %d %s", w.Code, w.Body.String())
	}
	sessionQuotaToken(t, s, w.Result().Cookies()[0], "Admin")
	s.mu.RLock()
	count := len(s.sessions)
	_, oldExists := s.sessions[cookie.Value]
	s.mu.RUnlock()
	if count != maxAuthenticatedSessions || oldExists {
		t.Fatalf("rotation changed shared capacity or kept old cookie: count=%d old=%v", count, oldExists)
	}
}

func TestSecurityCredentialCacheRevokedByAccountChanges(t *testing.T) {
	for _, change := range []string{"password", "rename", "remove", "admin"} {
		t.Run(change, func(t *testing.T) {
			c := coreConfig(t)
			c.Options["username"], c.Options["password"], c.Options["allow_settings"] = "Admin", "security-test-password", true
			c.Users["Member"] = map[string]any{"password": "member-old-password"}
			f := newCoreFixture(t, c)
			f.login("admin", "security-test-password")
			verify := func(user, pass string) int {
				return authSecurityRequest(f.app, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "", nil, nil, user, pass).Code
			}
			if verify("member", "member-old-password") != 200 {
				t.Fatal("initial member credentials failed")
			}
			data := map[string]any{"username": "Member", "data": map[string]any{"password": "member-new-password"}}
			switch change {
			case "rename":
				data["new_name"] = "Renamed"
			case "remove":
				data = map[string]any{"username": "Member", "remove": true}
			case "admin":
				data = map[string]any{"is_default": true, "data": map[string]any{"username": "NewAdmin", "password": "new-administrator-password"}}
			}
			if status, b := f.post("settings", data); status != 200 {
				t.Fatalf("change %s failed: %d %s", change, status, b)
			}
			if change == "admin" {
				if verify("admin", "security-test-password") != 401 || verify("newadmin", "new-administrator-password") != 200 {
					t.Fatal("admin rename/password change left cached credentials usable")
				}
			} else {
				if verify("member", "member-old-password") != 401 {
					t.Fatal("old member cache survived account change")
				}
				if change == "password" && verify("member", "member-new-password") != 200 {
					t.Fatal("new password rejected")
				}
				if change == "rename" && verify("renamed", "member-new-password") != 200 {
					t.Fatal("renamed account rejected")
				}
			}
		})
	}
}

func TestSecurityVerificationWaitIsBoundedAndCancelable(t *testing.T) {
	s := authSecurityServer(t, "security-test-password")
	for i := 0; i < cap(s.authSlots); i++ {
		s.authSlots <- struct{}{}
	}
	defer func() {
		for len(s.authSlots) > 0 {
			<-s.authSlots
		}
	}()
	r := httptest.NewRequest("GET", "http://gallery.test/api/session", nil)
	r.RemoteAddr = "10.0.0.2:1234"
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	start := time.Now()
	_, _, status := s.authenticate(r.WithContext(ctx), "admin", "not-the-password")
	if status != http.StatusServiceUnavailable || time.Since(start) > time.Second {
		t.Fatal("cancelled verification waited indefinitely")
	}
	start = time.Now()
	_, _, status = s.authenticate(r, "admin", "another-wrong-password")
	if status != http.StatusServiceUnavailable || time.Since(start) > time.Second {
		t.Fatal("occupied verification slots did not return promptly")
	}
	_, _, status = s.authenticate(r, "admin", "security-test-password")
	if status != http.StatusOK {
		t.Fatal("busy verification workers blocked cached valid credentials")
	}
}

func TestSecurityCacheSurvivesIdleAndUnrelatedSettings(t *testing.T) {
	c := coreConfig(t)
	c.Options["username"], c.Options["password"], c.Options["allow_settings"] = "Admin", "security-test-password", true
	f := newCoreFixture(t, c)
	f.login("admin", "security-test-password")
	if status, b := f.post("settings", map[string]any{"is_default": true, "data": map[string]any{"layout": "grid"}}); status != 200 {
		t.Fatalf("unrelated settings change failed: %d %s", status, b)
	}
	f.app.mu.Lock()
	// A quiet day and an unrelated generation change must not turn the
	// provisioned admin password back into a rate-limited unknown guess.
	f.app.cleanAuthLocked(time.Now().Add(24 * time.Hour))
	f.app.attempts["peer:10.0.0.2"] = loginAttempt{Count: 8, Until: time.Now().Add(time.Second)}
	f.app.attempts["global"] = loginAttempt{Count: 32, Until: time.Now().Add(time.Second)}
	encoded, _ := json.Marshal(f.app.authSuccesses)
	stored := stringValue(f.app.cfg.Options["password"])
	f.app.mu.Unlock()
	if bytes.Contains(encoded, []byte("security-test-password")) || bytes.Contains(encoded, []byte(stored)) {
		t.Fatal("credential cache retained plaintext or an offline password verifier")
	}
	w := authSecurityRequest(f.app, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "203.0.113.10", nil, nil, "admin", "security-test-password")
	if w.Code != http.StatusOK {
		t.Fatalf("valid idle administrator was locked out after unrelated settings update: %d", w.Code)
	}
}

func TestSecurityCredentialCachePreservesRawPasswordBytes(t *testing.T) {
	password := "security-password-\xff"
	s := authSecurityServer(t, password)
	w := authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "", nil, nil, "admin", "security-password-\xfe")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("different invalid UTF-8 bytes collided in the credential cache: %d", w.Code)
	}
	w = authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.2:1234", "", nil, nil, "admin", password)
	if w.Code != http.StatusOK {
		t.Fatalf("exact raw password bytes rejected: %d", w.Code)
	}
	if s.authMAC("test", "a\x00b", "c") == s.authMAC("test", "a", "b\x00c") || s.authMAC("one", "value") == s.authMAC("two", "value") {
		t.Fatal("authentication MAC tuples or domains are ambiguous")
	}
}

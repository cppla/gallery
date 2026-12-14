package gallery

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func sessionQuotaServer(t *testing.T) *Server {
	t.Helper()
	c := coreConfig(t)
	c.Options["username"], c.Options["password"] = "Admin", "security-test-password"
	c.Users["Boss"] = map[string]any{"password": "reader-test-password", "allow_all": false}
	coreWrite(t, c.Root, "private.txt", "fixture")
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

func sessionQuotaLogin(s *Server, cookie *http.Cookie, token, name, password string) *httptest.ResponseRecorder {
	return authSecurityRequest(s, "POST", "http://gallery.test/api/login", "10.0.0.3:1234", "", cookie,
		map[string]any{"username": name, "password": password, "token": token}, "", "")
}

func sessionQuotaToken(t *testing.T, s *Server, cookie *http.Cookie, username string) string {
	t.Helper()
	w := authSecurityRequest(s, "GET", "http://gallery.test/api/session", "10.0.0.3:1234", "", cookie, nil, "", "")
	var data map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &data) != nil || data["username"] != username {
		t.Fatalf("expected session for %q: %d %s", username, w.Code, w.Body.String())
	}
	return stringValue(data["csrf_token"])
}

func fillAccountSessions(t *testing.T, s *Server) []*http.Cookie {
	t.Helper()
	anon, token := authSecuritySession(t, s)
	cookies := make([]*http.Cookie, 0, maxSessionsPerAccount)
	// All aliases resolve to one configured identity, including Unicode folding.
	aliases := []string{"Boss", "boss", "BOSS", "boſs"}
	for i := 0; i < maxSessionsPerAccount; i++ {
		w := sessionQuotaLogin(s, anon, token, aliases[i%len(aliases)], "reader-test-password")
		if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
			t.Fatalf("login %d: %d %s", i, w.Code, w.Body.String())
		}
		cookies = append(cookies, w.Result().Cookies()[0])
	}
	return cookies
}

func TestSessionQuotaIsolatesAccountsAndKeepsExistingAccess(t *testing.T) {
	s := sessionQuotaServer(t)
	admin := authSecurityLogin(t, s)
	cookies := fillAccountSessions(t, s)
	anon, token := authSecuritySession(t, s)
	w := sessionQuotaLogin(s, anon, token, "boſs", "reader-test-password")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("account cap: %d %s", w.Code, w.Body.String())
	}
	// Denial must not evict any earlier session or stop Basic authentication.
	for _, cookie := range cookies {
		sessionQuotaToken(t, s, cookie, "Boss")
	}
	sessionQuotaToken(t, s, admin, "Admin")
	w = authSecurityRequest(s, "GET", "http://gallery.test/api/file?file=private.txt", "10.0.0.3:1234", "", nil, nil, "Boss", "reader-test-password")
	if w.Code != http.StatusOK {
		t.Fatalf("full account cannot use Basic: %d", w.Code)
	}
	w = authSecurityRequest(s, "POST", "http://gallery.test/api/new_file", "10.0.0.3:1234", "", nil, map[string]any{"name": "x.txt", "items": []Item{{Path: "", IsDir: true}}}, "Boss", "reader-test-password")
	if w.Code != http.StatusForbidden {
		t.Fatalf("reader unexpectedly has writes: %d", w.Code)
	}
	w = sessionQuotaLogin(s, anon, token, "Admin", "security-test-password")
	if w.Code != http.StatusOK {
		t.Fatalf("reader quota blocked fresh administrator login: %d %s", w.Code, w.Body.String())
	}
	// A different account's cookie must not let the full target claim rotation.
	adminToken := sessionQuotaToken(t, s, admin, "Admin")
	w = sessionQuotaLogin(s, admin, adminToken, "Boss", "reader-test-password")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("account switch bypassed target quota: %d", w.Code)
	}
	sessionQuotaToken(t, s, admin, "Admin")
	// Rotation at the cap stays available and invalidates only its old cookie.
	old := cookies[0]
	readerToken := sessionQuotaToken(t, s, old, "Boss")
	w = sessionQuotaLogin(s, old, readerToken, "boſs", "reader-test-password")
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
		t.Fatalf("own rotation blocked: %d %s", w.Code, w.Body.String())
	}
	sessionQuotaToken(t, s, w.Result().Cookies()[0], "Boss")
	sessionQuotaToken(t, s, old, "")
	s.mu.RLock()
	count := 0
	for _, sess := range s.sessions {
		if sess.Username == "Boss" {
			count++
		}
	}
	s.mu.RUnlock()
	if count != maxSessionsPerAccount {
		t.Fatalf("rotation changed account usage: %d", count)
	}
}

func TestSessionQuotaReclaimsExpiredRevokedAndLoggedOutSlots(t *testing.T) {
	for _, mode := range []string{"expired", "generation", "logout", "switch account"} {
		t.Run(mode, func(t *testing.T) {
			s := sessionQuotaServer(t)
			cookies := fillAccountSessions(t, s)
			first := cookies[0]
			switch mode {
			case "expired":
				s.mu.Lock()
				v := s.sessions[first.Value]
				v.Expires = time.Now().Add(-time.Minute)
				s.sessions[first.Value] = v
				s.mu.Unlock()
			case "generation":
				s.mu.Lock()
				s.generation++
				s.mu.Unlock()
			case "logout":
				token := sessionQuotaToken(t, s, first, "Boss")
				r := httptest.NewRequest("POST", "http://gallery.test/logout", nil)
				r.AddCookie(first)
				r.Header.Set("X-Gallery-CSRF", token)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				if w.Code != http.StatusOK {
					t.Fatalf("logout: %d", w.Code)
				}
			case "switch account":
				token := sessionQuotaToken(t, s, first, "Boss")
				w := sessionQuotaLogin(s, first, token, "Admin", "security-test-password")
				if w.Code != http.StatusOK {
					t.Fatalf("switch: %d", w.Code)
				}
			}
			anon, token := authSecuritySession(t, s)
			w := sessionQuotaLogin(s, anon, token, "Boss", "reader-test-password")
			if w.Code != http.StatusOK {
				t.Fatalf("released slot unusable: %d %s", w.Code, w.Body.String())
			}
			if mode != "generation" {
				w = sessionQuotaLogin(s, anon, token, "Boss", "reader-test-password")
				if w.Code != http.StatusTooManyRequests {
					t.Fatalf("more than one slot released: %d", w.Code)
				}
			}
		})
	}
}

func TestSessionQuotaConcurrentCreationCannotOverbook(t *testing.T) {
	s := sessionQuotaServer(t)
	anon, token := authSecuritySession(t, s)
	results := make(chan int, 2*maxSessionsPerAccount)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := 0; i < cap(results); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			results <- sessionQuotaLogin(s, anon, token, "Boss", "reader-test-password").Code
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	created, rejected := 0, 0
	for status := range results {
		switch status {
		case http.StatusOK:
			created++
		case http.StatusTooManyRequests:
			rejected++
		default:
			t.Errorf("unexpected status: %d", status)
		}
	}
	if created != maxSessionsPerAccount || rejected != maxSessionsPerAccount {
		t.Fatalf("concurrent results: created=%d rejected=%d", created, rejected)
	}
	s.mu.RLock()
	count := len(s.sessions)
	s.mu.RUnlock()
	if count != maxSessionsPerAccount {
		t.Fatalf("concurrent requests overbooked table: %d", count)
	}
}

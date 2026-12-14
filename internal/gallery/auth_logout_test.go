package gallery

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func logoutFixture(t *testing.T) *coreFixture {
	t.Helper()
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "logout-test-password"
	coreWrite(t, cfg.Root, "private.txt", "private logout fixture")
	return newCoreFixture(t, cfg)
}

func TestUnauthenticatedBackgroundRequestPreservesLoginCookie(t *testing.T) {
	f := logoutFixture(t)
	// Each request starts without a cookie, as when the login document and a
	// previous album's thumbnail requests are in flight at the same time.
	f.client.Jar = nil
	for _, tc := range []struct {
		target       string
		status       int
		issuesCookie bool
	}{
		{"/?dir=album", http.StatusOK, true},
		{"/api/preview?file=photo.jpg", http.StatusUnauthorized, false},
		{"/_gallery_custom/css/custom.css", http.StatusUnauthorized, false},
		{"/api/session", http.StatusOK, true},
	} {
		status, _, headers := f.request(http.MethodGet, tc.target, nil, nil)
		hasCookie := strings.HasPrefix(headers.Get("Set-Cookie"), "gallery_session=")
		if status != tc.status || hasCookie != tc.issuesCookie {
			t.Errorf("%s: status %d, issues session cookie %t", tc.target, status, hasCookie)
		}
	}
}

func TestLateSessionProbePreservesNewLogin(t *testing.T) {
	f := logoutFixture(t)
	target := "/api/session?probe=1"
	// An old tab checks the session without a valid cookie. Deliver its
	// response cookies only after another tab has finished signing in.
	resp, err := http.Get(f.server.URL + target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var probe struct {
		Authenticated bool   `json:"authenticated"`
		Token         string `json:"csrf_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&probe); err != nil {
		t.Fatal(err)
	}
	f.login("admin", "logout-test-password")
	f.client.Jar.SetCookies(resp.Request.URL, resp.Cookies())
	if got := f.refreshSession(); got["authenticated"] != true {
		t.Fatal("the delayed session probe signed out the new login")
	}
	if resp.StatusCode != http.StatusOK || probe.Authenticated || probe.Token != "" || len(resp.Cookies()) != 0 {
		t.Fatal("a signed-out probe must report guest status without creating CSRF state")
	}
	status, body, headers := f.request(http.MethodGet, target, nil, nil)
	var signedIn map[string]any
	if status != http.StatusOK || json.Unmarshal(body, &signedIn) != nil || signedIn["authenticated"] != true ||
		signedIn["username"] != "admin" || signedIn["csrf_token"] != f.token || stringValue(signedIn["upload_scope"]) == "" || headers.Get("Set-Cookie") != "" {
		t.Fatal("the signed-in probe did not return the existing account, token and upload scope")
	}
}

func TestMediaResponsesDoNotStartBrowserSessions(t *testing.T) {
	f := logoutFixture(t)
	f.client.Jar = nil
	status, _, headers := f.request(http.MethodGet, "/private.txt", nil, map[string]string{"Sec-Fetch-Dest": "image"})
	if status != http.StatusUnauthorized || headers.Get("Set-Cookie") != "" {
		t.Errorf("protected embedded file: status %d, issued cookie %t", status, headers.Get("Set-Cookie") != "")
	}
	status, _, headers = f.request(http.MethodGet, "/private.txt", nil, map[string]string{"Sec-Fetch-Dest": "document"})
	if status != http.StatusOK || headers.Get("Set-Cookie") == "" {
		t.Error("direct file navigation did not establish a login form session")
	}

	cfg := coreConfig(t)
	coreWrite(t, cfg.Root, "public.txt", "public file")
	public := newCoreFixture(t, cfg)
	public.client.Jar = nil
	for _, target := range []string{"/public.txt", "/api/file?file=public.txt"} {
		status, body, headers := public.request(http.MethodGet, target, nil, nil)
		if status != http.StatusOK || string(body) != "public file" || headers.Get("Set-Cookie") != "" {
			t.Errorf("%s: status %d, issued cookie %t", target, status, headers.Get("Set-Cookie") != "")
		}
	}
}

func TestLogoutRejectsUnsafeRequestsWithoutRevokingSession(t *testing.T) {
	f := logoutFixture(t)
	f.login("admin", "logout-test-password")
	for _, tc := range []struct {
		name, method string
		headers      map[string]string
		want         int
	}{
		{"GET", http.MethodGet, nil, http.StatusMethodNotAllowed},
		{"HEAD", http.MethodHead, nil, http.StatusMethodNotAllowed},
		{"same-site embedded GET", http.MethodGet, map[string]string{"Sec-Fetch-Site": "same-site", "Referer": "http://peer.example.test/"}, http.StatusMethodNotAllowed},
		{"POST without CSRF", http.MethodPost, nil, http.StatusForbidden},
		{"POST wrong CSRF", http.MethodPost, map[string]string{"X-Gallery-CSRF": "invalid"}, http.StatusForbidden},
		{"POST different origin", http.MethodPost, map[string]string{"Origin": "https://peer.example.test", "Sec-Fetch-Site": "same-site", "X-Gallery-CSRF": f.token}, http.StatusForbidden},
		{"POST cross-site", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site", "X-Gallery-CSRF": f.token}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body, headers := f.request(tc.method, "/logout", nil, tc.headers)
			if status != tc.want {
				t.Fatalf("logout status %d, want %d: %s", status, tc.want, body)
			}
			if tc.want == http.StatusMethodNotAllowed && headers.Get("Allow") != http.MethodPost {
				t.Fatalf("wrong allowed method: %q", headers.Get("Allow"))
			}
			if headers.Get("Set-Cookie") != "" {
				t.Fatal("rejected logout changed the browser cookie")
			}
			if status, body, _ := f.request(http.MethodGet, "/api/file?file=private.txt", nil, nil); status != http.StatusOK || string(body) != "private logout fixture" {
				t.Fatalf("rejected logout revoked the session: %d %s", status, body)
			}
		})
	}

	u, _ := url.Parse(f.server.URL)
	previous := f.client.Jar.Cookies(u)[0]
	status, body, headers := f.request(http.MethodPost, "/logout", nil, map[string]string{"X-Gallery-CSRF": f.token, "Origin": f.server.URL})
	var result map[string]any
	if status != http.StatusOK || json.Unmarshal(body, &result) != nil || result["success"] != true || headers.Get("Location") != "" {
		t.Fatalf("protected logout failed: %d %s", status, body)
	}
	f.app.mu.RLock()
	_, retained := f.app.sessions[previous.Value]
	f.app.mu.RUnlock()
	if retained {
		t.Fatal("logout retained the server-side session")
	}
	req, err := http.NewRequest(http.MethodGet, f.server.URL+"/api/file?file=private.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(previous)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old logout cookie remained usable: %d", resp.StatusCode)
	}
}

func TestLogoutSupportsAnonymousCSRFAndBasicCredentials(t *testing.T) {
	for _, basic := range []bool{false, true} {
		t.Run(map[bool]string{false: "anonymous token", true: "Basic credentials"}[basic], func(t *testing.T) {
			f := logoutFixture(t)
			req, err := http.NewRequest(http.MethodPost, f.server.URL+"/logout", nil)
			if err != nil {
				t.Fatal(err)
			}
			if basic {
				f.login("admin", "logout-test-password")
				req.SetBasicAuth("admin", "logout-test-password")
			} else {
				req.Header.Set("X-Gallery-CSRF", f.token)
			}
			resp, err := f.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("compatible logout rejected: %d", resp.StatusCode)
			}
			if session := f.refreshSession(); session["authenticated"] != false {
				t.Fatalf("logout retained authentication: %#v", session)
			}
		})
	}
}

func TestLoginUsesNormalizedMediaType(t *testing.T) {
	for _, tc := range []struct {
		name, contentType string
		json              bool
	}{
		{"mixed-case JSON", "Application/JSON; Charset=UTF-8", true},
		{"JSON with form-data parameter", `application/json; note="multipart/form-data"`, true},
		{"form with JSON parameter", `application/x-www-form-urlencoded; note="application/json"`, false},
		{"mixed-case form", "Application/X-Www-Form-Urlencoded; Charset=UTF-8", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := logoutFixture(t)
			var reader io.Reader
			if tc.json {
				body, err := json.Marshal(map[string]string{"username": "admin", "password": "logout-test-password", "token": f.token})
				if err != nil {
					t.Fatal(err)
				}
				reader = bytes.NewReader(body)
			} else {
				reader = strings.NewReader(url.Values{"username": {"admin"}, "password": {"logout-test-password"}, "token": {f.token}}.Encode())
			}
			req, err := http.NewRequest(http.MethodPost, f.server.URL+"/api/login", reader)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", tc.contentType)
			resp, err := f.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if tc.json {
				var data map[string]any
				if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &data) != nil || data["success"] != true {
					t.Fatalf("JSON login failed: %d %s", resp.StatusCode, body)
				}
			} else if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
				t.Fatalf("form login failed: %d %s", resp.StatusCode, body)
			}
			if session := f.refreshSession(); session["authenticated"] != true || session["username"] != "admin" {
				t.Fatalf("login did not establish a session: %#v", session)
			}
		})
	}
}

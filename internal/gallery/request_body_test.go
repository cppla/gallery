package gallery

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func ordinaryBodyTestServer(t *testing.T, maxBytes int64, limits ordinaryBodyLimits) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
			return
		}
		// Exercise the production response wrapper as well as the real socket.
		w = &responseAudit{ResponseWriter: w}
		params, err := readOrdinaryParamsWithLimits(w, r, maxBytes, limits)
		if err != nil {
			ordinaryBodyError(w, err, "Invalid ordinary request")
			return
		}
		writeJSON(w, http.StatusOK, params)
	}))
	s.Config.ReadHeaderTimeout = 10 * time.Second
	s.Config.IdleTimeout = 90 * time.Second
	s.Config.MaxHeaderBytes = 1 << 20
	s.Start()
	t.Cleanup(s.Close)
	return s
}

func ordinaryBodyConn(t *testing.T, s *httptest.Server) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", strings.TrimPrefix(s.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err = c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return c
}

func ordinaryBodyResponse(t *testing.T, conn net.Conn, want int) *http.Response {
	t.Helper()
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read HTTP response: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	if response.StatusCode != want {
		t.Fatalf("response %d, want %d: %s", response.StatusCode, want, body)
	}
	return response
}

func TestOrdinaryBodyTimeoutRejectsStalledRequests(t *testing.T) {
	for _, tc := range []struct {
		name, mediaType, body string
		chunked               bool
	}{
		{"JSON", "application/json", `{`, false},
		{"form", "application/x-www-form-urlencoded", `name=`, false},
		{"JSON trailing body", "application/json", `{}`, false},
		{"chunked JSON", "application/json", `{"a"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ordinaryBodyTestServer(t, 1024, ordinaryBodyLimits{idle: 100 * time.Millisecond, total: time.Second})
			c := ordinaryBodyConn(t, s)
			framing := "Content-Length: 64\r\n"
			body := tc.body
			if tc.chunked {
				framing = "Transfer-Encoding: chunked\r\n"
				body = fmt.Sprintf("%x\r\n%s\r\n", len(body), body)
			}
			if _, err := fmt.Fprintf(c, "POST /api/login HTTP/1.1\r\nHost: test\r\nContent-Type: %s\r\n%s\r\n%s", tc.mediaType, framing, body); err != nil {
				t.Fatal(err)
			}
			response := ordinaryBodyResponse(t, c, http.StatusRequestTimeout)
			if !response.Close {
				t.Fatal("timed-out request was left reusable")
			}
			// One stalled request must not prevent a separate healthy request.
			response, err := s.Client().Get(s.URL + "/healthz")
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("health response %d", response.StatusCode)
			}
		})
	}
}

func TestOrdinaryBodyTimeoutAllowsProgressAndLimitsTrickling(t *testing.T) {
	t.Run("reads that progress refresh idle deadline", func(t *testing.T) {
		s := ordinaryBodyTestServer(t, 1024, ordinaryBodyLimits{idle: 200 * time.Millisecond, total: 3 * time.Second})
		c := ordinaryBodyConn(t, s)
		payload := `{"name":"progress"}`
		if _, err := fmt.Fprintf(c, "POST /api/login HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(payload)); err != nil {
			t.Fatal(err)
		}
		// Six reads over 250 ms outlast one 200 ms idle interval, but each
		// gap is well below it. This is a tiny fixture, not a load test.
		for offset := 0; offset < len(payload); offset += 3 {
			if offset > 0 {
				time.Sleep(50 * time.Millisecond)
			}
			if _, err := io.WriteString(c, payload[offset:min(offset+3, len(payload))]); err != nil {
				t.Fatal(err)
			}
		}
		ordinaryBodyResponse(t, c, http.StatusOK)
	})
	t.Run("a total limit still bounds continuous trickling", func(t *testing.T) {
		s := ordinaryBodyTestServer(t, 1024, ordinaryBodyLimits{idle: 200 * time.Millisecond, total: 350 * time.Millisecond})
		c := ordinaryBodyConn(t, s)
		if _, err := io.WriteString(c, "POST /api/login HTTP/1.1\r\nHost: test\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: 64\r\n\r\nx="); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			ticker := time.NewTicker(40 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					if _, err := io.WriteString(c, "a"); err != nil {
						return
					}
				}
			}
		}()
		defer func() { close(done); <-stopped }()
		if response := ordinaryBodyResponse(t, c, http.StatusRequestTimeout); !response.Close {
			t.Fatal("total deadline did not close the connection")
		}
	})
}

func TestOrdinaryBodyErrorsDoNotDrainUnboundedBodies(t *testing.T) {
	for _, tc := range []struct {
		name, mediaType, body string
		declared, want        int
		closeWrite            bool
	}{
		{"malformed JSON", "application/json", `!`, 512, http.StatusBadRequest, false},
		{"truncated JSON", "application/json", `{"name":`, 512, http.StatusBadRequest, true},
		{"JSON byte budget", "application/json", `{"name":"` + strings.Repeat("x", 100), 512, http.StatusRequestEntityTooLarge, false},
		{"form byte budget", "application/x-www-form-urlencoded", "name=" + strings.Repeat("x", 100), 512, http.StatusRequestEntityTooLarge, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ordinaryBodyTestServer(t, 32, ordinaryBodyLimits{idle: 2 * time.Second, total: 4 * time.Second})
			c := ordinaryBodyConn(t, s)
			if _, err := fmt.Fprintf(c, "POST /api/login HTTP/1.1\r\nHost: test\r\nContent-Type: %s\r\nContent-Length: %d\r\n\r\n%s", tc.mediaType, tc.declared, tc.body); err != nil {
				t.Fatal(err)
			}
			if tc.closeWrite {
				if err := c.(*net.TCPConn).CloseWrite(); err != nil {
					t.Fatal(err)
				}
			}
			// The parser already knows this body is invalid. It must respond
			// without waiting for the 2-second idle deadline or missing tail.
			if err := c.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if response := ordinaryBodyResponse(t, c, tc.want); !response.Close {
				t.Fatal("rejected incomplete body was left reusable")
			}
		})
	}
}

type ordinaryDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *ordinaryDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

func TestOrdinaryBodySuccessClearsDeadlineAndSupportsRecorders(t *testing.T) {
	for _, tc := range []struct{ name, mediaType, body string }{
		{"JSON", "Application/JSON; charset=utf-8", `{"name":"中文"}`},
		{"form", "application/x-www-form-urlencoded", "name=%E4%B8%AD%E6%96%87"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.mediaType)
			w := &ordinaryDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			params, err := readOrdinaryParams(w, r, 1024)
			if err != nil || params.String("name") != "中文" {
				t.Fatalf("params %v, error %v", params, err)
			}
			if len(w.deadlines) < 2 || !w.deadlines[len(w.deadlines)-1].IsZero() {
				t.Fatalf("successful request retained read deadline: %v", w.deadlines)
			}
			if w.Header().Get("Connection") != "" {
				t.Fatal("successful request unnecessarily closes connection")
			}
			r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.mediaType)
			if _, err := readOrdinaryParams(httptest.NewRecorder(), r, 1024); err != nil {
				t.Fatalf("in-memory recorder rejected: %v", err)
			}
		})
	}
}

func TestOrdinaryBodyKeepAliveAndSuccessfulLongResponse(t *testing.T) {
	limits := ordinaryBodyLimits{idle: 75 * time.Millisecond, total: time.Second}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		params, err := readOrdinaryParamsWithLimits(w, r, 1024, limits)
		if err != nil {
			ordinaryBodyError(w, err, "invalid")
			return
		}
		// Reading is done; ordinary body deadlines must not limit the work
		// or response that follows, such as a directory stream or archive.
		time.Sleep(120 * time.Millisecond)
		writeJSON(w, http.StatusOK, params)
	}))
	defer s.Close()
	c := ordinaryBodyConn(t, s)
	reader := bufio.NewReader(c)
	for i := range 2 {
		payload := fmt.Sprintf(`{"request":%d}`, i)
		if _, err := fmt.Fprintf(c, "POST /api/files_stream HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(payload), payload); err != nil {
			t.Fatal(err)
		}
		response, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		var got map[string]any
		if err != nil || response.StatusCode != http.StatusOK || response.Close || json.Unmarshal(body, &got) != nil || got["request"] != float64(i) {
			t.Fatalf("keep-alive request %d: status=%d close=%v body=%s error=%v", i, response.StatusCode, response.Close, body, err)
		}
	}
}

func TestOrdinaryBodyExactLimitAndTrailingBudget(t *testing.T) {
	payload := []byte(`{"value":"ok"}`)
	for _, extra := range []int{0, 1} {
		body := append(bytes.Clone(payload), bytes.Repeat([]byte(" "), extra)...)
		r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		params, err := readOrdinaryParams(w, r, int64(len(payload)))
		if extra == 0 {
			if err != nil || params.String("value") != "ok" {
				t.Fatalf("exact byte limit rejected: %v, %v", params, err)
			}
		} else {
			if err == nil {
				t.Fatal("JSON decoder's early success escaped body byte budget")
			}
			ordinaryBodyError(w, err, "invalid")
			if w.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("over-limit status %d, want 413", w.Code)
			}
		}
	}
}

func TestUnreadBodyGuardRejectsEarlyWithoutDraining(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "ordinary-body-test-password"
	coreWrite(t, cfg.Root, "small.txt", "safe")
	app, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	s := httptest.NewUnstartedServer(app)
	s.Config.ReadHeaderTimeout = 10 * time.Second
	s.Config.IdleTimeout = 90 * time.Second
	s.Start()
	defer s.Close()
	for _, tc := range []struct {
		name, method, target, extra string
		want                        int
	}{
		{"failed Basic", "POST", "/api/files", "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("unknown:wrong-password")) + "\r\n", http.StatusUnauthorized},
		{"cross origin", "POST", "/api/files", "Origin: https://other.example\r\n", http.StatusForbidden},
		{"unsupported method", "PUT", "/api/files", "", http.StatusMethodNotAllowed},
		{"GET body", "GET", "/api/file?file=small.txt", "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("admin:ordinary-body-test-password")) + "\r\n", http.StatusOK},
		{"ignored session body", "POST", "/api/session", "", http.StatusOK},
		{"unauthenticated multipart", "POST", "/api/upload", "Content-Type: multipart/form-data; boundary=test\r\n", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := ordinaryBodyConn(t, s)
			if err := c.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := fmt.Fprintf(c, "%s %s HTTP/1.1\r\nHost: test\r\nContent-Length: 64\r\n%s\r\n{", tc.method, tc.target, tc.extra); err != nil {
				t.Fatal(err)
			}
			if response := ordinaryBodyResponse(t, c, tc.want); !response.Close {
				t.Fatal("response to unread body was left reusable")
			}
		})
	}
}

func TestUnreadBodyGuardPreservesCompleteMultipartKeepAlive(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "ordinary-body-test-password"
	cfg.Options["allow_all"] = true
	cfg.Options["upload_max_filesize"] = int64(1024)
	cfg.Options["max_request_bytes"] = int64(4096)
	app, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	s := httptest.NewServer(app)
	defer s.Close()
	c := ordinaryBodyConn(t, s)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "small.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(part, "complete multipart body"); err != nil {
		t.Fatal(err)
	}
	if err = mw.Close(); err != nil {
		t.Fatal(err)
	}
	r, _ := http.NewRequest(http.MethodPost, s.URL+"/api/upload", &body)
	r.SetBasicAuth("admin", "ordinary-body-test-password")
	r.Header.Set("Content-Type", mw.FormDataContentType())
	if err = r.Write(c); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(c)
	response, err := http.ReadResponse(reader, r)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || response.Close {
		t.Fatalf("complete multipart was not reusable: status=%d close=%v body=%s error=%v", response.StatusCode, response.Close, data, err)
	}
	r, _ = http.NewRequest(http.MethodGet, s.URL+"/healthz", nil)
	if err = r.Write(c); err != nil {
		t.Fatal(err)
	}
	response, err = http.ReadResponse(reader, r)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("second request on upload connection got %d", response.StatusCode)
	}
}

func TestUnreadBodyGuardRecognizesExactLengthWithoutEOF(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("exact"))
	w := &ordinaryDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	beforeResponse := guardUnreadRequestBody(w, r)
	// ReadFull consumes exactly Content-Length without requiring one extra
	// read for EOF. This matches parsers that already know framing is done.
	if _, err := io.ReadFull(r.Body, make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
	beforeResponse(http.StatusOK)
	if r.Close || w.Header().Get("Connection") != "" || len(w.deadlines) != 0 {
		t.Fatal("a fully consumed request body was treated as incomplete")
	}
}

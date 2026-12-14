package gallery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func formLimitFixture(t *testing.T, requestLimit int64) *coreFixture {
	t.Helper()
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "form-limit-test-password"
	cfg.Options["allow_all"] = true
	cfg.Options["clean_cache_allow_manual"] = true
	cfg.Options["upload_max_filesize"] = int64(1 << 30)
	cfg.Options["max_request_bytes"] = requestLimit
	cfg.Users["reader"] = map[string]any{"password": "form-limit-reader-password", "allow_all": false}
	f := newCoreFixture(t, cfg)
	f.client.Timeout = 15 * time.Second
	f.login("admin", "form-limit-test-password")
	return f
}

func formLimitPost(t *testing.T, f *coreFixture, action, body string, chunked bool) (int, []byte) {
	t.Helper()
	var reader io.Reader = strings.NewReader(body)
	if chunked {
		// Hide the concrete reader's length so net/http sends chunked data.
		reader = io.NopCloser(reader)
	}
	req, err := http.NewRequest(http.MethodPost, f.server.URL+"/api/"+action, reader)
	if err != nil {
		t.Fatal(err)
	}
	if chunked && req.ContentLength != 0 {
		t.Fatal("test request unexpectedly has a known content length")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, data
}

func TestOrdinaryFormLimitAndUploadBudget(t *testing.T) {
	f := formLimitFixture(t, 1<<30)
	const formLimit = 16 << 20
	for _, tc := range []struct {
		name    string
		size    int
		chunked bool
		status  int
	}{
		{"exact boundary", formLimit, false, http.StatusOK},
		{"one byte over", formLimit + 1, false, http.StatusRequestEntityTooLarge},
		{"chunked one byte over", formLimit + 1, true, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "padding=" + strings.Repeat("x", tc.size-len("padding="))
			if status, data := formLimitPost(t, f, "ping", body, tc.chunked); status != tc.status {
				t.Fatalf("form of %d bytes: status %d, want %d: %s", tc.size, status, tc.status, data)
			}
		})
	}

	t.Run("authenticated read-only user", func(t *testing.T) {
		f.login("reader", "form-limit-reader-password")
		defer f.login("admin", "form-limit-test-password")
		if status, data := formLimitPost(t, f, "ping", "padding=ok", false); status != http.StatusOK {
			t.Fatalf("read-only ping rejected: %d %s", status, data)
		}
		body := "padding=" + strings.Repeat("x", formLimit+1-len("padding="))
		if status, data := formLimitPost(t, f, "ping", body, false); status != http.StatusRequestEntityTooLarge {
			t.Fatalf("read-only user's oversized form accepted: %d %s", status, data)
		}
	})

	for _, tc := range []struct{ name, mediaType string }{
		{"standard", "multipart/form-data"},
		{"mixed_case", "Multipart/Form-Data"},
	} {
		t.Run("multipart file larger than ordinary form limit/"+tc.name, func(t *testing.T) {
			// A bounded 17 MiB fixture proves the form cap does not cap uploads.
			// Both configured upload limits are 1 GiB; no full-GiB transfer is needed.
			payload := bytes.Repeat([]byte("u"), 17<<20)
			wantHash := sha256.Sum256(payload)
			filename := "above-form-limit-" + tc.name + ".bin"
			pr, pw := io.Pipe()
			defer pr.Close()
			defer pw.Close()
			mw := multipart.NewWriter(pw)
			writerDone := make(chan error, 1)
			go func() {
				part, err := mw.CreateFormFile("file", filename)
				if err == nil {
					_, err = io.Copy(part, bytes.NewReader(payload))
				}
				if err == nil {
					err = mw.Close()
				}
				pw.CloseWithError(err)
				writerDone <- err
			}()
			req, err := http.NewRequest(http.MethodPost, f.server.URL+"/api/upload", pr)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", strings.Replace(mw.FormDataContentType(), "multipart/form-data", tc.mediaType, 1))
			req.Header.Set("X-Gallery-CSRF", f.token)
			resp, err := f.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			data, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("upload status %d, read error %v: %s", resp.StatusCode, readErr, data)
			}
			if err := <-writerDone; err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(filepath.Join(f.cfg.Root, filename))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			hash := sha256.New()
			size, err := io.Copy(hash, file)
			if err != nil || size != int64(len(payload)) || !bytes.Equal(hash.Sum(nil), wantHash[:]) {
				t.Fatalf("uploaded file mismatch: size %d, error %v", size, err)
			}
		})
	}
}

func TestRequestMediaTypeClassification(t *testing.T) {
	f := formLimitFixture(t, 1<<30)
	status, data, _ := f.request("POST", "/api/new_folder", map[string]any{
		"items": operationItems("", true), "name": "mixed-json",
	}, map[string]string{"Content-Type": "Application/JSON; charset=UTF-8", "X-Gallery-CSRF": f.token})
	if status != http.StatusOK {
		t.Fatalf("mixed-case JSON media type rejected: %d %s", status, data)
	}
	if info, err := os.Stat(filepath.Join(f.cfg.Root, "mixed-json")); err != nil || !info.IsDir() {
		t.Fatalf("JSON body was not decoded: %v", err)
	}
	form := url.Values{"test": {"true"}, "session_token": {f.token}}
	req, err := http.NewRequest("POST", f.server.URL+"/api/clean_cache", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", `application/x-www-form-urlencoded; note="application/json"`)
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || resp.StatusCode != http.StatusOK || result["dry_run"] != true {
		t.Fatalf("media-type parameter changed request parser: %d %v %v", resp.StatusCode, result, err)
	}
}

func TestOrdinaryFormRespectsSmallerRequestLimit(t *testing.T) {
	f := formLimitFixture(t, 1024)
	for _, size := range []int{1024, 1025} {
		want := http.StatusOK
		if size > 1024 {
			want = http.StatusRequestEntityTooLarge
		}
		body := "padding=" + strings.Repeat("x", size-len("padding="))
		if status, data := formLimitPost(t, f, "ping", body, false); status != want {
			t.Fatalf("form of %d bytes under 1024-byte request limit: %d, want %d: %s", size, status, want, data)
		}
	}
}

func TestOrdinaryFormParametersCSRFAndMalformedBody(t *testing.T) {
	f := formLimitFixture(t, 1<<30)
	form := url.Values{"test": {"true"}, "session_token": {f.token}}
	status, data := formLimitPost(t, f, "clean_cache", form.Encode(), false)
	var result map[string]any
	if status != http.StatusOK || json.Unmarshal(data, &result) != nil || result["success"] != true || result["dry_run"] != true {
		t.Fatalf("form parameters or form CSRF token lost: %d %s", status, data)
	}
	form.Del("session_token")
	if status, data := formLimitPost(t, f, "clean_cache", form.Encode(), false); status != http.StatusForbidden {
		t.Fatalf("missing CSRF token accepted: %d %s", status, data)
	}
	if status, data := formLimitPost(t, f, "ping", "padding=%zz", false); status != http.StatusBadRequest {
		t.Fatalf("malformed form should remain a 400: %d %s", status, data)
	}
}

type formLimitUnreadBody struct{ t *testing.T }

func (b formLimitUnreadBody) Read([]byte) (int, error) {
	b.t.Error("unauthenticated API request read the form body")
	return 0, io.EOF
}
func (formLimitUnreadBody) Close() error { return nil }

func TestOrdinaryFormRequiresAuthenticationBeforeReading(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "form-limit-test-password"
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/ping", formLimitUnreadBody{t})
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated form returned %d: %s", w.Code, w.Body.String())
	}
}

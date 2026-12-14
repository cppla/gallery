package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenameValidatesEntireSourceAndDestinationTree(t *testing.T) {
	for _, rule := range []string{`^parent/secret(?:/|$)`, `^renamed/secret(?:/|$)`} {
		t.Run(rule, func(t *testing.T) {
			cfg := coreConfig(t)
			cfg.Options["username"], cfg.Options["password"] = "admin", "test-admin-password"
			cfg.Users["limited"] = map[string]any{"password": "test-limited-password", "allow_rename": true, "dirs_exclude": rule}
			coreWrite(t, cfg.Root, "parent/secret/value.txt", "restricted-value")
			f := newCoreFixture(t, cfg)
			f.login("limited", "test-limited-password")
			status, body := f.post("rename", map[string]any{"items": operationItems("parent", true), "name": "renamed"})
			if status != http.StatusBadRequest {
				t.Fatalf("filtered subtree relocated: %d %s", status, body)
			}
			if data, err := os.ReadFile(filepath.Join(cfg.Root, "parent/secret/value.txt")); err != nil || string(data) != "restricted-value" {
				t.Fatalf("rejected rename changed original: %q %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(cfg.Root, "renamed")); !os.IsNotExist(err) {
				t.Fatalf("rejected rename created destination: %v", err)
			}
		})
	}
	t.Run("allowed tree preserves relative links", func(t *testing.T) {
		f := newOperationFixture(t, map[string]any{"dirs_exclude": `^private(?:/|$)`})
		coreWrite(t, f.root, "parent/nested/value.txt", "visible-value")
		if err := os.Symlink("nested/value.txt", filepath.Join(f.root, "parent/link.txt")); err != nil {
			t.Fatal(err)
		}
		f.good("rename", map[string]any{"items": operationItems("parent", true), "name": "renamed"})
		if data, err := os.ReadFile(filepath.Join(f.root, "renamed/link.txt")); err != nil || string(data) != "visible-value" {
			t.Fatalf("allowed rename damaged subtree/link: %q %v", data, err)
		}
	})
}

type securityUploadResult struct {
	status int
	body   []byte
	err    error
}

// Begin a genuine streaming HTTP request and leave its multipart body open.
// All paths belong to this test's temporary root.
func startSecurityUpload(t *testing.T, f *coreFixture, name string) (*io.PipeWriter, *multipart.Writer, io.Writer, <-chan securityUploadResult) {
	t.Helper()
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	req, err := http.NewRequest("POST", f.server.URL+"/api/upload", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("uploader", "test-uploader-password")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	done := make(chan securityUploadResult, 1)
	go func() {
		resp, err := f.client.Do(req)
		result := securityUploadResult{err: err}
		if resp != nil {
			result.status = resp.StatusCode
			result.body, result.err = io.ReadAll(resp.Body)
			resp.Body.Close()
		}
		done <- result
	}()
	t.Cleanup(func() { pw.CloseWithError(io.ErrUnexpectedEOF); pr.Close() })
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write([]byte("initial-data")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		entries, _ := os.ReadDir(f.cfg.Root)
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".gallery-tmp-") {
				return pw, mw, part, done
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("upload did not begin staging")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func uploadSecurityFixture(t *testing.T, options map[string]any) *coreFixture {
	t.Helper()
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "test-admin-password"
	for key, value := range options {
		cfg.Options[key] = value
	}
	cfg.Users["uploader"] = map[string]any{"password": "test-uploader-password", "allow_upload": true}
	return newCoreFixture(t, cfg)
}

func securityUploadRequest(f *coreFixture, name, contents string) securityUploadResult {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		return securityUploadResult{err: err}
	}
	io.WriteString(part, contents)
	mw.Close()
	req, _ := http.NewRequest("POST", f.server.URL+"/api/upload", &body)
	req.SetBasicAuth("uploader", "test-uploader-password")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := f.client.Do(req)
	result := securityUploadResult{err: err}
	if resp != nil {
		result.status = resp.StatusCode
		result.body, result.err = io.ReadAll(resp.Body)
		resp.Body.Close()
	}
	return result
}

func waitForUploadCleanup(t *testing.T, f *coreFixture, forbidden string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		entries, err := os.ReadDir(f.cfg.Root)
		if err != nil {
			t.Fatal(err)
		}
		pending := len(f.app.uploadSlots) != 0
		for _, entry := range entries {
			if entry.Name() == forbidden {
				t.Fatalf("incomplete upload was committed: %s", forbidden)
			}
			pending = pending || strings.HasPrefix(entry.Name(), ".gallery-tmp-")
		}
		if !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("incomplete upload retained a temporary file or admission slot")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStalledUploadDoesNotBlockOtherUserMutation(t *testing.T) {
	f := uploadSecurityFixture(t, nil)
	pw, _, _, done := startSecurityUpload(t, f, "unfinished.txt")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", f.server.URL+"/api/new_file", strings.NewReader(`{"items":[{"path":"","is_dir":true}],"name":"admin-created.txt"}`))
	req.SetBasicAuth("admin", "test-admin-password")
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatalf("stalled upload blocked independent mutation: %v", err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("independent mutation: %d", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(f.cfg.Root, "admin-created.txt")); err != nil {
		t.Fatal(err)
	}
	pw.CloseWithError(io.ErrUnexpectedEOF)
	select {
	case result := <-done:
		if result.status == 200 {
			t.Fatal("canceled upload reported success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled upload did not return")
	}
	waitForUploadCleanup(t, f, "unfinished.txt")
}

func TestUploadAdmissionAndIdleTimeoutReleaseStaging(t *testing.T) {
	f := uploadSecurityFixture(t, map[string]any{"upload_concurrency": 1, "upload_idle_timeout_seconds": 1})
	_, _, _, done := startSecurityUpload(t, f, "idle.txt")
	blocked := securityUploadRequest(f, "second.txt", "must not be staged")
	if blocked.err != nil || blocked.status != http.StatusTooManyRequests {
		t.Fatalf("upload admission limit: %d %s %v", blocked.status, blocked.body, blocked.err)
	}
	select {
	case result := <-done:
		if result.err != nil || result.status != http.StatusRequestTimeout {
			t.Fatalf("idle upload should time out: %d %s %v", result.status, result.body, result.err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("idle upload did not time out")
	}
	waitForUploadCleanup(t, f, "idle.txt")
	if result := securityUploadRequest(f, "after-timeout.txt", "works"); result.err != nil || result.status != 200 {
		t.Fatalf("upload slot not reusable after timeout: %d %s %v", result.status, result.body, result.err)
	}
}

func TestActiveUploadCanExceedIdleTimeout(t *testing.T) {
	f := uploadSecurityFixture(t, map[string]any{"upload_idle_timeout_seconds": 1})
	pw, mw, part, done := startSecurityUpload(t, f, "active.txt")
	for range 4 {
		time.Sleep(400 * time.Millisecond)
		if _, err := part.Write([]byte("-progress")); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	pw.Close()
	select {
	case result := <-done:
		if result.err != nil || result.status != 200 {
			t.Fatalf("active upload incorrectly hit total deadline: %d %s %v", result.status, result.body, result.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("completed upload did not return")
	}
	data, err := os.ReadFile(filepath.Join(f.cfg.Root, "active.txt"))
	if err != nil || string(data) != "initial-data"+strings.Repeat("-progress", 4) {
		t.Fatalf("active upload content: %q %v", data, err)
	}
}

func TestConcurrentUploadsKeepCollisionDecisionsAtomic(t *testing.T) {
	f := uploadSecurityFixture(t, map[string]any{"upload_concurrency": 2})
	results := make(chan securityUploadResult, 2)
	for i := range 2 {
		go func(i int) { results <- securityUploadRequest(f, "same.txt", fmt.Sprintf("body-%d", i)) }(i)
	}
	paths := map[string]bool{}
	contents := map[string]bool{}
	for range 2 {
		result := <-results
		var reply map[string]any
		if result.err != nil || result.status != 200 || json.Unmarshal(result.body, &reply) != nil {
			t.Fatalf("parallel upload: %d %s %v", result.status, result.body, result.err)
		}
		name, _ := reply["path"].(string)
		if paths[name] || (name != "same.txt" && name != "same-2.txt") {
			t.Fatalf("non-atomic collision allocation: %q", name)
		}
		paths[name] = true
		data, err := os.ReadFile(filepath.Join(f.cfg.Root, name))
		if err != nil {
			t.Fatal(err)
		}
		contents[string(data)] = true
	}
	if len(contents) != 2 || !contents["body-0"] || !contents["body-1"] {
		t.Fatalf("parallel upload lost data: %#v", contents)
	}
	waitForUploadCleanup(t, f, "never-committed.txt")
}

func TestUploadChecksFiltersBeforeCreatingDestination(t *testing.T) {
	f := uploadSecurityFixture(t, map[string]any{"files_exclude": `^denied[.]txt$`})
	result := securityUploadRequest(f, "denied.txt", "not allowed")
	if result.err != nil || result.status != http.StatusBadRequest {
		t.Fatalf("new file bypassed filter: %d %s %v", result.status, result.body, result.err)
	}
	waitForUploadCleanup(t, f, "denied.txt")
}

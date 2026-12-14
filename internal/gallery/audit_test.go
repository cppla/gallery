package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

type auditBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *auditBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *auditBuffer) text() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func captureAudit(t *testing.T) *auditBuffer {
	t.Helper()
	b := &auditBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(b, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return b
}

func auditEvent(t *testing.T, b *auditBuffer, requestID string) map[string]any {
	t.Helper()
	if len(requestID) != 64 {
		t.Fatalf("invalid generated request ID %q", requestID)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range strings.Split(b.text(), "\n") {
			var event map[string]any
			if json.Unmarshal([]byte(line), &event) == nil && event["request_id"] == requestID {
				return event
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("missing audit request %s", requestID)
	return nil
}

func auditOperations(t *testing.T, event map[string]any) []any {
	t.Helper()
	operations, ok := event["operations"].([]any)
	if !ok {
		t.Fatalf("missing operation results: %v", event)
	}
	return operations
}

func TestAuditUploadRecordsCommittedDestinationAndNotContents(t *testing.T) {
	for _, mode := range []string{"increment", "overwrite"} {
		t.Run(mode, func(t *testing.T) {
			logs := captureAudit(t)
			cfg := coreConfig(t)
			cfg.Options["username"], cfg.Options["password"] = "admin", "audit-upload-secret-password"
			cfg.Options["allow_all"], cfg.Options["upload_exists"] = true, mode
			coreWrite(t, cfg.Root, "nested/item.txt", "old")
			f := newCoreFixture(t, cfg)
			f.login("admin", "audit-upload-secret-password")
			const contents = "private uploaded body must not enter the audit log"
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("file", "item.txt")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.WriteString(part, contents)
			// The destination field deliberately follows the file body.
			_ = writer.WriteField("dir", "nested")
			_ = writer.Close()
			r, _ := http.NewRequest(http.MethodPost, f.server.URL+"/api/upload", &body)
			r.Header.Set("Content-Type", writer.FormDataContentType())
			r.Header.Set("X-Gallery-CSRF", f.token)
			r.Header.Set("X-Request-ID", "untrusted-request-id")
			resp, err := f.client.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]any
			err = json.NewDecoder(resp.Body).Decode(&result)
			resp.Body.Close()
			if resp.StatusCode != 200 || err != nil {
				t.Fatalf("upload: %d %v %v", resp.StatusCode, result, err)
			}
			destination := result["path"].(string)
			stored, err := os.ReadFile(filepath.Join(cfg.Root, filepath.FromSlash(destination)))
			if err != nil || string(stored) != contents {
				t.Fatalf("stored upload: %s %v", stored, err)
			}
			if (destination == "nested/item.txt") != (mode == "overwrite") {
				t.Fatalf("unexpected collision destination %q", destination)
			}
			event := auditEvent(t, logs, resp.Header.Get("X-Request-ID"))
			operations := auditOperations(t, event)
			if event["username"] != "admin" || event["outcome"] != "succeeded" || len(operations) != 1 {
				t.Fatalf("upload audit: %v", event)
			}
			operation := operations[0].(map[string]any)
			if operation["source"] != "item.txt" || operation["destination"] != destination || operation["outcome"] != "succeeded" {
				t.Fatalf("incorrect final upload destination: %v", operation)
			}
			for _, secret := range []string{contents, "audit-upload-secret-password", f.token, "untrusted-request-id"} {
				if strings.Contains(logs.text(), secret) {
					t.Fatalf("audit includes a secret or untrusted request ID")
				}
			}
		})
	}
}

func TestAuditBatchPartialFailureAndActualDestinations(t *testing.T) {
	logs := captureAudit(t)
	cfg := coreConfig(t)
	cfg.Options["allow_anonymous_write"], cfg.Options["allow_all"] = true, true
	coreWrite(t, cfg.Root, "source/good.txt", "copied")
	coreWrite(t, cfg.Root, "source/blocked.txt", "do not copy over directory")
	coreWrite(t, cfg.Root, "target/blocked.txt/keep.txt", "keep")
	f := newCoreFixture(t, cfg)
	status, body, headers := f.request(http.MethodPost, "/api/copy", Params{
		"items": []Item{{Path: "source/good.txt"}, {Path: "source/blocked.txt"}}, "dir": "target",
	}, map[string]string{"X-Gallery-CSRF": f.token})
	if status != 200 || !bytes.Contains(body, []byte(`"fail":1`)) {
		t.Fatalf("partial operation response: %d %s", status, body)
	}
	event := auditEvent(t, logs, headers.Get("X-Request-ID"))
	operations := auditOperations(t, event)
	if event["outcome"] != "partial" || len(operations) != 2 {
		t.Fatalf("partial operation audit: %v", event)
	}
	first, second := operations[0].(map[string]any), operations[1].(map[string]any)
	if first["destination"] != "target/good.txt" || first["outcome"] != "succeeded" || second["destination"] != "target/blocked.txt" || second["outcome"] != "failed" {
		t.Fatalf("incorrect item outcomes: %v", operations)
	}
	summary := event["operation_summary"].(map[string]any)
	if summary["succeeded"] != float64(1) || summary["failed"] != float64(1) || summary["scope"] != "top_level_operations" {
		t.Fatalf("incorrect summary: %v", summary)
	}
	if b, e := os.ReadFile(filepath.Join(cfg.Root, "target/good.txt")); e != nil || string(b) != "copied" {
		t.Fatalf("successful copy not committed: %s %v", b, e)
	}
	if b, e := os.ReadFile(filepath.Join(cfg.Root, "target/blocked.txt/keep.txt")); e != nil || string(b) != "keep" {
		t.Fatalf("failed destination changed: %s %v", b, e)
	}
}

func TestAuditRejectedUploadHasNoCommittedDestination(t *testing.T) {
	for _, late := range []bool{false, true} {
		name := "file_type_rejection"
		if late {
			name = "commit_collision"
		}
		t.Run(name, func(t *testing.T) {
			logs := captureAudit(t)
			cfg := coreConfig(t)
			cfg.Options["allow_anonymous_write"], cfg.Options["allow_all"] = true, true
			if late {
				cfg.Options["upload_exists"] = "fail"
			} else {
				cfg.Options["upload_allowed_file_types"] = ".png"
			}
			coreWrite(t, cfg.Root, "keep.txt", "existing")
			f := newCoreFixture(t, cfg)
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("file", "keep.txt")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.WriteString(part, "rejected content must not be logged")
			_ = writer.Close()
			r, _ := http.NewRequest(http.MethodPost, f.server.URL+"/api/upload", &body)
			r.Header.Set("Content-Type", writer.FormDataContentType())
			r.Header.Set("X-Gallery-CSRF", f.token)
			resp, err := f.client.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatal(resp.StatusCode)
			}
			event := auditEvent(t, logs, resp.Header.Get("X-Request-ID"))
			operations := auditOperations(t, event)
			if event["outcome"] != "failed" || len(operations) != 1 {
				t.Fatalf("rejected upload audit: %v", event)
			}
			operation := operations[0].(map[string]any)
			if operation["source"] != "keep.txt" || operation["destination"] != nil || operation["outcome"] != "failed" {
				t.Fatalf("uncommitted upload reported a destination: %v", operation)
			}
			if (operation["possible_partial_change"] == true) != late {
				t.Fatalf("incorrect commit uncertainty: %v", operation)
			}
			if b, e := os.ReadFile(filepath.Join(cfg.Root, "keep.txt")); e != nil || string(b) != "existing" {
				t.Fatalf("rejected upload changed existing file: %s %v", b, e)
			}
			if strings.Contains(logs.text(), "rejected content must not be logged") {
				t.Fatal("rejected body entered audit")
			}
		})
	}
}

func TestAuditRenameAndTextEditResults(t *testing.T) {
	logs := captureAudit(t)
	cfg := coreConfig(t)
	cfg.Options["allow_anonymous_write"], cfg.Options["allow_all"] = true, true
	coreWrite(t, cfg.Root, "before.txt", "before")
	f := newCoreFixture(t, cfg)
	for _, step := range []struct {
		action, source, destination string
		params                      Params
	}{
		{"rename", "before.txt", "after.txt", Params{"items": []Item{{Path: "before.txt"}}, "name": "after.txt"}},
		{"text_edit", "after.txt", "after.txt", Params{"items": []Item{{Path: "after.txt"}}, "text": "private editor body"}},
	} {
		status, body, headers := f.request(http.MethodPost, "/api/"+step.action, step.params, map[string]string{"X-Gallery-CSRF": f.token})
		if status != http.StatusOK {
			t.Fatalf("%s: %d %s", step.action, status, body)
		}
		event := auditEvent(t, logs, headers.Get("X-Request-ID"))
		operations := auditOperations(t, event)
		operation := operations[0].(map[string]any)
		if len(operations) != 1 || operation["source"] != step.source || operation["destination"] != step.destination || operation["outcome"] != "succeeded" {
			t.Fatalf("%s incorrect committed result: %v", step.action, event)
		}
	}
	if b, e := os.ReadFile(filepath.Join(cfg.Root, "after.txt")); e != nil || string(b) != "private editor body" {
		t.Fatalf("text update not committed: %s %v", b, e)
	}
	if strings.Contains(logs.text(), "private editor body") {
		t.Fatal("editor body entered audit")
	}
}

func TestAuditIdentityAndCredentialPrivacy(t *testing.T) {
	logs := captureAudit(t)
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "audit-configured-password"
	f := newCoreFixture(t, cfg)
	status, _, headers := f.request(http.MethodPost, "/api/login", Params{"username": "admin", "password": "audit-configured-password"}, map[string]string{"X-Gallery-CSRF": f.token})
	if status != http.StatusOK {
		t.Fatal(status)
	}
	event := auditEvent(t, logs, headers.Get("X-Request-ID"))
	if event["attempted_username"] != "admin" || event["username"] != "admin" || event["outcome"] != "succeeded" {
		t.Fatalf("successful login audit: %v", event)
	}
	r, _ := http.NewRequest(http.MethodGet, f.server.URL+"/api/session", nil)
	r.SetBasicAuth("unknown-account", "audit-rejected-password")
	resp, err := f.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad credential status: %d", resp.StatusCode)
	}
	event = auditEvent(t, logs, resp.Header.Get("X-Request-ID"))
	if event["attempted_username"] != "unknown-account" || event["username"] != "" || event["outcome"] != "failed" {
		t.Fatalf("failed login audit: %v", event)
	}
	for _, secret := range []string{"audit-configured-password", "audit-rejected-password", r.Header.Get("Authorization"), f.token} {
		if strings.Contains(logs.text(), secret) {
			t.Fatal("credentials or token included in logs")
		}
	}
}

func TestAuditBoundedIdentifiersAndItemResults(t *testing.T) {
	r, a := beginRequestAudit(httptest.NewRequest(http.MethodPost, "/api/copy", nil))
	long := strings.Repeat("路径", 3000)
	recordAuditAttempt(r, long)
	for i := 0; i < 105; i++ {
		recordAuditOperation(r, long, long, i%2 == 0, false)
	}
	recordAuditUnattempted(r, 3)
	if a.operationTextBytes > auditMaxTextBytes || len(a.operations) > auditMaxItems || a.succeeded+a.failed != 105 || a.omittedOperations == 0 || a.truncatedFields == 0 {
		t.Fatalf("operation budget exceeded: %+v", a)
	}
	if len(a.attemptedUsername) > 100 || !utf8.ValidString(a.attemptedUsername) || a.identityTruncated == 0 {
		t.Fatal("invalid identity truncation")
	}
	var items []Item
	for i := 0; i < 105; i++ {
		items = append(items, Item{Path: long})
	}
	input := Params{"file": long, "items": items, "password": "must-not-log-password", "text": "must-not-log-body"}
	targets := auditTargets(input)
	data, err := json.Marshal(targets)
	if err != nil || len(data) > 40<<10 || targets["items_omitted"] == nil || targets["fields_truncated"] == nil || targets["password"] != nil || targets["text"] != nil {
		t.Fatalf("invalid bounded targets: size=%d fields=%v err=%v", len(data), targets, err)
	}
	shortRequest, short := beginRequestAudit(httptest.NewRequest(http.MethodPost, "/api/delete", nil))
	for i := 0; i < 105; i++ {
		recordAuditOperation(shortRequest, "a", "b", true, false)
	}
	if len(short.operations) != 100 || short.omittedOperations != 5 {
		t.Fatalf("item count limit: %+v", short)
	}
}

type auditFailedResponseWriter struct {
	*httptest.ResponseRecorder
	short bool
}

func (w *auditFailedResponseWriter) Write(data []byte) (int, error) {
	if w.short && len(data) > 1 {
		return w.ResponseRecorder.Write(data[:1])
	}
	return 0, io.ErrClosedPipe
}

func TestAuditFailedResponsePreservesCommittedOperation(t *testing.T) {
	for _, short := range []bool{false, true} {
		name := "write_error"
		if short {
			name = "short_write"
		}
		t.Run(name, func(t *testing.T) {
			logs := captureAudit(t)
			cfg := coreConfig(t)
			cfg.Options["username"], cfg.Options["password"], cfg.Options["allow_all"] = "admin", "audit-write-test-password", true
			app, err := NewServer(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			r := httptest.NewRequest(http.MethodPost, "/api/new_file", strings.NewReader(`{"items":[{"path":"","is_dir":true}],"name":"committed.txt"}`))
			r.Header.Set("Content-Type", "application/json")
			r.SetBasicAuth("admin", "audit-write-test-password")
			w := &auditFailedResponseWriter{ResponseRecorder: httptest.NewRecorder(), short: short}
			app.ServeHTTP(w, r)
			event := auditEvent(t, logs, w.Header().Get("X-Request-ID"))
			if event["outcome"] != "incomplete" || event["response_incomplete"] != true {
				t.Fatalf("failed response logged as complete: %v", event)
			}
			operations := auditOperations(t, event)
			operation := operations[0].(map[string]any)
			if len(operations) != 1 || operation["outcome"] != "succeeded" || operation["destination"] != "committed.txt" {
				t.Fatalf("response failure changed committed-operation truth: %v", event)
			}
			if _, err := os.Stat(filepath.Join(cfg.Root, "committed.txt")); err != nil {
				t.Fatalf("expected committed file: %v", err)
			}
			wantBytes := float64(0)
			if short {
				wantBytes = 1
			}
			if event["bytes"] != wantBytes {
				t.Fatalf("counted bytes not accepted by writer: %v", event["bytes"])
			}
		})
	}
}

func TestAuditDirectoryStreamCompletion(t *testing.T) {
	app := mediaTestServer(t)
	coreWrite(t, app.root.Name(), "one.txt", "one")
	entries, err := os.ReadDir(app.root.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name                   string
		steps                  []browseReadStep
		failFlush, cancelAt    int
		wantStatus             int
		wantOutcome            string
		wantResponseIncomplete bool
	}{
		{"complete", []browseReadStep{{entries: entries, err: io.EOF}}, 0, 0, http.StatusOK, "succeeded", false},
		{"initial_error", []browseReadStep{{err: fs.ErrPermission}}, 0, 0, http.StatusForbidden, "failed", false},
		{"midstream_error", []browseReadStep{{entries: entries}, {err: fs.ErrPermission}}, 0, 0, http.StatusOK, "incomplete", true},
		{"cancel_after_files", []browseReadStep{{entries: entries}, {err: io.EOF}}, 0, 2, http.StatusOK, "incomplete", true},
		{"initial_flush_failure", []browseReadStep{{entries: entries, err: io.EOF}}, 1, 0, http.StatusOK, "incomplete", true},
		{"done_flush_failure", []browseReadStep{{entries: entries, err: io.EOF}}, 3, 0, http.StatusOK, "incomplete", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r, a := beginRequestAudit(httptest.NewRequest(http.MethodPost, "/api/files_stream", nil).WithContext(ctx))
			inner := &browseStreamWriter{ResponseRecorder: httptest.NewRecorder(), failFlush: test.failFlush}
			inner.onFlush = func(n int) {
				if n == test.cancelAt {
					cancel()
				}
			}
			w := &responseAudit{ResponseWriter: inner}
			reader := &browseBatchReader{t: t, steps: test.steps}
			app.writeDirectoryStream(w, r, ".", map[string]any{"path": ""}, reader)
			if w.writeFailed != (test.failFlush != 0) {
				t.Fatalf("Flush failure was not tracked: %v", w.writeFailed)
			}
			if w.status != test.wantStatus || a.responseIncomplete != test.wantResponseIncomplete {
				t.Fatalf("unexpected stream completion: status=%d incomplete=%t", w.status, a.responseIncomplete)
			}
			fields := a.fields(w.status)
			var outcome any
			for i := 0; i < len(fields); i += 2 {
				if fields[i] == "outcome" {
					outcome = fields[i+1]
				}
			}
			if outcome != test.wantOutcome {
				t.Fatalf("stream audit outcome=%v, want %s", outcome, test.wantOutcome)
			}
		})
	}
}

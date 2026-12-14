package gallery

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func filteredOperationFixture(t *testing.T, options map[string]any) *coreFixture {
	t.Helper()
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "test-admin-password"
	user := map[string]any{"password": "test-limited-password", "allow_all": true}
	for key, value := range options {
		user[key] = value
	}
	cfg.Users["limited"] = user
	f := newCoreFixture(t, cfg)
	f.login("limited", "test-limited-password")
	return f
}

func requireRejectedTarget(t *testing.T, f *coreFixture, target string, status int, body []byte) {
	t.Helper()
	if status != http.StatusBadRequest && status != http.StatusForbidden {
		t.Fatalf("filtered destination accepted: %d %s", status, body)
	}
	if _, err := os.Lstat(filepath.Join(f.cfg.Root, target)); !os.IsNotExist(err) {
		t.Fatalf("rejected target exists: %s: %v", target, err)
	}
}

func TestCreationOperationsEnforceFutureTargetFilters(t *testing.T) {
	cases := []struct {
		name, action, source, target, explicitName, filterKey, filter string
		sourceDir                                                     bool
	}{
		{"new file", "new_file", "", "denied.txt", "denied.txt", "files_exclude", `^denied[.]txt$`, true},
		{"new folder", "new_folder", "", "blocked", "blocked", "dirs_exclude", `^blocked$`, true},
		{"implicit file name", "new_file", "", "untitled-file.txt", "", "files_exclude", `^untitled-file[.]txt$`, true},
		{"implicit folder name", "new_folder", "", "untitled-folder", "", "dirs_exclude", `^untitled-folder$`, true},
		{"include rule", "new_file", "", "denied.txt", "denied.txt", "files_include", `^allowed[.]txt$`, true},
		{"duplicate generated name", "duplicate", "source.txt", "source-2.txt", "", "files_exclude", `^source-2[.]txt$`, false},
		{"duplicate explicit name", "duplicate", "source.txt", "denied.txt", "denied.txt", "files_exclude", `^denied[.]txt$`, false},
		{"zip explicit name", "zip", "source.txt", "denied.zip", "denied.zip", "files_exclude", `^denied[.]zip$`, false},
		{"zip generated name", "zip", "source.txt", "source.txt.zip", "", "files_exclude", `^source[.]txt[.]zip$`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := filteredOperationFixture(t, map[string]any{tc.filterKey: tc.filter})
			if tc.source != "" {
				coreWrite(t, f.cfg.Root, tc.source, "original")
			}
			p := map[string]any{"items": operationItems(tc.source, tc.sourceDir)}
			if tc.explicitName != "" {
				p["name"] = tc.explicitName
			}
			status, body := f.post(tc.action, p)
			requireRejectedTarget(t, f, tc.target, status, body)
			if tc.source != "" {
				b, err := os.ReadFile(filepath.Join(f.cfg.Root, tc.source))
				if err != nil || string(b) != "original" {
					t.Fatalf("source changed: %q %v", b, err)
				}
			}
		})
	}
}

func TestCopyAndUnzipValidateEntireFutureTree(t *testing.T) {
	t.Run("copy preflights before creating visible siblings", func(t *testing.T) {
		f := filteredOperationFixture(t, map[string]any{"dirs_exclude": `^target/source/blocked(?:/|$)`})
		coreWrite(t, f.cfg.Root, "source/allowed.txt", "allowed")
		coreWrite(t, f.cfg.Root, "source/blocked/payload.txt", "denied")
		if err := os.Mkdir(filepath.Join(f.cfg.Root, "target"), 0755); err != nil {
			t.Fatal(err)
		}
		status, body := f.post("copy", map[string]any{"items": operationItems("source", true), "dir": "target"})
		requireRejectedTarget(t, f, "target/source", status, body)
	})
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "implicit parent", true: "existing denied parent"}[existing], func(t *testing.T) {
			f := filteredOperationFixture(t, map[string]any{"dirs_exclude": `^blocked(?:/|$)`})
			if existing {
				coreWrite(t, f.cfg.Root, "blocked/existing.txt", "preserve")
			}
			var data bytes.Buffer
			zw := zip.NewWriter(&data)
			for _, name := range []string{"allowed.txt", "blocked/nested/payload.txt"} {
				w, err := zw.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				io.WriteString(w, "payload")
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.cfg.Root, "input.zip"), data.Bytes(), 0644); err != nil {
				t.Fatal(err)
			}
			status, body := f.post("unzip", map[string]any{"items": operationItems("input.zip", false), "dir": ""})
			requireRejectedTarget(t, f, "blocked/nested/payload.txt", status, body)
			requireRejectedTarget(t, f, "allowed.txt", status, body)
			if existing {
				b, e := os.ReadFile(filepath.Join(f.cfg.Root, "blocked/existing.txt"))
				if e != nil || string(b) != "preserve" {
					t.Fatalf("existing content changed: %q %v", b, e)
				}
			}
		})
	}
}

func TestFutureTargetsUnderRelativeSymlinkRespectPhysicalFilters(t *testing.T) {
	for _, action := range []string{"new_folder", "upload", "unzip"} {
		t.Run(action, func(t *testing.T) {
			f := filteredOperationFixture(t, map[string]any{"dirs_exclude": `^real/blocked(?:/|$)`})
			if e := os.Mkdir(filepath.Join(f.cfg.Root, "real"), 0755); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink("real", filepath.Join(f.cfg.Root, "alias")); e != nil {
				t.Fatal(e)
			}
			var status int
			var body []byte
			switch action {
			case "new_folder":
				status, body = f.post(action, map[string]any{"items": operationItems("alias", true), "name": "blocked"})
			case "upload":
				upload := func(relative string) (int, []byte) {
					var data bytes.Buffer
					mw := multipart.NewWriter(&data)
					part, err := mw.CreateFormFile("file", "payload.txt")
					if err != nil {
						t.Fatal(err)
					}
					if _, err = io.WriteString(part, "payload"); err != nil {
						t.Fatal(err)
					}
					if err = mw.WriteField("relativePath", relative); err != nil {
						t.Fatal(err)
					}
					if err = mw.Close(); err != nil {
						t.Fatal(err)
					}
					req, err := http.NewRequest("POST", f.server.URL+"/api/upload?dir=alias", bytes.NewReader(data.Bytes()))
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Content-Type", mw.FormDataContentType())
					req.Header.Set("X-Gallery-CSRF", f.token)
					resp, err := f.client.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					defer resp.Body.Close()
					body, err := io.ReadAll(resp.Body)
					if err != nil {
						t.Fatal(err)
					}
					return resp.StatusCode, body
				}
				status, body = upload("blocked/payload.txt")
				allowedStatus, allowedBody := upload("permitted/payload.txt")
				if allowedStatus != 200 {
					t.Fatalf("valid nested multipart rejected: %d %s", allowedStatus, allowedBody)
				}
				if data, err := os.ReadFile(filepath.Join(f.cfg.Root, "real/permitted/payload.txt")); err != nil || string(data) != "payload" {
					t.Fatalf("allowed nested multipart did not reach physical directory: %q %v", data, err)
				}
			case "unzip":
				var data bytes.Buffer
				zw := zip.NewWriter(&data)
				part, _ := zw.Create("blocked/payload.txt")
				io.WriteString(part, "payload")
				zw.Close()
				os.WriteFile(filepath.Join(f.cfg.Root, "input.zip"), data.Bytes(), 0644)
				status, body = f.post(action, map[string]any{"items": operationItems("input.zip", false), "dir": "alias"})
			}
			requireRejectedTarget(t, f, "real/blocked", status, body)
			status, body = f.post("new_file", map[string]any{"items": operationItems("alias", true), "name": "allowed.txt"})
			if status != 200 {
				t.Fatalf("allowed symlink destination rejected: %d %s", status, body)
			}
			if _, e := os.Stat(filepath.Join(f.cfg.Root, "real/allowed.txt")); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestDownloadablesDeduplicateAndShareTraversalBudget(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "test-admin-password"
	cfg.Options["max_recursive_entries"] = 6
	cfg.Users["limited"] = map[string]any{"password": "test-limited-password", "allow_download": true, "allow_mass_download": true}
	f := newCoreFixture(t, cfg)
	f.login("limited", "test-limited-password")
	for _, name := range []string{"one/a.txt", "one/b.txt", "one/c.txt", "two/a.txt", "two/b.txt", "two/c.txt"} {
		coreWrite(t, cfg.Root, name, "value")
	}
	status, body := f.post("get_downloadables", map[string]any{"items": []Item{{"one/a.txt", false}, {"one", true}, {"one", true}}})
	var entries []map[string]any
	if status != 200 || json.Unmarshal(body, &entries) != nil || len(entries) != 3 {
		t.Fatalf("overlap duplicated entries: %d %s", status, body)
	}
	status, body = f.post("get_downloadables", map[string]any{"items": []Item{{"one", true}, {"two", true}}})
	if status != 400 || !strings.Contains(string(body), "traversal limit") {
		t.Fatalf("per-request total exceeded: %d %s", status, body)
	}
	items := make([]Item, 7)
	for i := range items {
		items[i] = Item{"one", true}
	}
	status, body = f.post("get_downloadables", map[string]any{"items": items})
	if status != 400 {
		t.Fatalf("excessive selection accepted: %d %s", status, body)
	}
}

package gallery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"testing"
)

// Exercise the same uploaded name across each public API rather than checking
// independent validation helpers. These are generated fixture bytes, not user
// data. Each step must preserve both the filename and the content.
func TestSafeFilenameLifecycleConsistency(t *testing.T) {
	cfg := resumeTestConfig(t)
	f := resumeTestFixture(t, cfg)
	names := []string{"report..txt", "a#b.txt", "中文 相册 01.txt", " leading and trailing . ", "trailing.", "C:notes?.txt", "quote\"'&<>|*.txt", "preview-report.txt", "percent%20+plus.txt", "tab\tname.txt", "emoji-🙂.txt", "[brackets]{a}.txt"}
	for i, name := range names {
		t.Run(name, func(t *testing.T) {
			caseFixture := *f
			caseFixture.t = t
			f := &caseFixture
			base := fmt.Sprintf("case-%d", i)
			for _, dir := range []string{base, base + "/source", base + "/copy", base + "/moved", base + "/restore"} {
				if err := os.Mkdir(filepath.Join(cfg.Root, dir), 0755); err != nil {
					t.Fatal(err)
				}
			}
			content := append([]byte("fixture for "+name), 0, 255)
			source := base + "/source/" + name
			if i%2 == 0 {
				uploadNamedData(t, f, base+"/source", name, name, content)
			} else {
				rec := resumeCall(f, "upload_init", map[string]any{"dir": base + "/source", "filename": name, "size": len(content), "fingerprint": fingerprintBytes(content), "fingerprint_algorithm": resumeFingerprintAlgorithm}, 200)
				id := rec["id"].(string)
				resumeChunkTest(f, id, 0, content, 200)
				resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
				resumeCall(f, "upload_ack", map[string]any{"id": id}, 200)
			}
			assertContent := func(path string) {
				t.Helper()
				status, data, _ := f.request(http.MethodGet, "/api/download?file="+url.QueryEscape(path), nil, nil)
				if status != http.StatusOK || !bytes.Equal(data, content) {
					t.Fatalf("content changed at %q: status=%d bytes=%q", path, status, data)
				}
			}
			assertContent(source)
			status, body := f.post("files", map[string]any{"dir": base + "/source"})
			listing := resumeJSON(t, status, body, 200)["files"].(map[string]any)
			entry, ok := listing[name].(map[string]any)
			if !ok || entry["path"] != source {
				t.Fatalf("uploaded filename is not listed exactly: %v", listing)
			}
			status, body = f.post("files_stream", map[string]any{"dir": base + "/source"})
			if status != 200 || streamFiles(t, decodeBrowseFrames(t, body))[name] == nil {
				t.Fatalf("uploaded filename is absent from streamed listing: %d %s", status, body)
			}
			resumeCall(f, "copy", map[string]any{"items": operationItems(source, false), "dir": base + "/copy"}, 200)
			assertContent(base + "/copy/" + name)
			resumeCall(f, "move", map[string]any{"items": operationItems(source, false), "dir": base + "/moved"}, 200)
			moved := base + "/moved/" + name
			assertContent(moved)
			if _, err := os.Stat(filepath.Join(cfg.Root, source)); !os.IsNotExist(err) {
				t.Fatalf("move left old source: %v", err)
			}
			duplicate := resumeCall(f, "duplicate", map[string]any{"items": operationItems(moved, false)}, 200)
			// A batch operation reports its count; locate the unique new file.
			if duplicate["success"] != float64(1) {
				t.Fatalf("duplicate failed: %v", duplicate)
			}
			entries, err := os.ReadDir(filepath.Join(cfg.Root, base, "moved"))
			if err != nil || len(entries) != 2 {
				t.Fatalf("duplicate output: %v %v", entries, err)
			}
			for _, entry := range entries {
				assertContent(base + "/moved/" + entry.Name())
			}
			resumeCall(f, "zip", map[string]any{"items": operationItems(moved, false), "name": "bundle.zip"}, 200)
			resumeCall(f, "unzip", map[string]any{"items": operationItems(base+"/moved/bundle.zip", false), "dir": base + "/restore"}, 200)
			assertContent(base + "/restore/" + name)
			resumeCall(f, "delete", map[string]any{"items": operationItems(moved, false)}, 200)
			out := resumeCall(f, "trash_list", nil, 200)
			items := out["items"].([]any)
			if len(items) != 1 || items[0].(map[string]any)["path"] != moved {
				t.Fatalf("trash changed original filename: %v", out)
			}
			id := items[0].(map[string]any)["id"].(string)
			resumeCall(f, "trash_restore", map[string]any{"id": id}, 200)
			assertContent(moved)
			out = resumeCall(f, "trash_list", nil, 200)
			if len(out["items"].([]any)) != 0 {
				t.Fatalf("restored record remains: %v", out)
			}
		})
	}
}

func TestReturnedFileURLsDoNotCollideWithApplicationRoutes(t *testing.T) {
	f := newOperationFixture(t, nil)
	names := []string{"app.js", "app.css", "upload-hash.js", "logo.svg", "logo.png", "favicon.ico", "apple-touch-icon.png", "index.html", "healthz", "logout", "api/session", "api/login", "api/version", "_gallery_custom/note.txt", "ordinary #+%.txt"}
	uploadURLs := map[string]string{}
	for _, name := range names {
		if err := os.MkdirAll(filepath.Join(f.root, path.Dir(name)), 0755); err != nil {
			t.Fatal(err)
		}
		status, body := f.upload(path.Base(name), []byte("distinct fixture content: "+name), map[string]string{"dir": path.Dir(name)})
		out := resumeJSON(t, status, body, 200)
		uploadURLs[name] = out["url"].(string)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			caseFixture := *f
			caseFixture.t = t
			f := &caseFixture
			status, body := f.post("get_downloadables", map[string]any{"items": operationItems(name, false)})
			var entries []map[string]any
			if status != 200 || json.Unmarshal(body, &entries) != nil || len(entries) != 1 {
				t.Fatalf("get_downloadables: %d %s", status, body)
			}
			status, body = f.post("files", map[string]any{"dir": path.Dir(name)})
			listing := resumeJSON(t, status, body, 200)["files"].(map[string]any)
			listedURL := listing[path.Base(name)].(map[string]any)["url_path"].(string)
			for _, target := range []string{entries[0]["url_path"].(string), uploadURLs[name], listedURL} {
				req, err := http.NewRequest(http.MethodGet, f.server.URL+target, nil)
				if err != nil {
					t.Fatal(err)
				}
				status, body := f.do(req)
				if status != 200 || string(body) != "distinct fixture content: "+name {
					t.Errorf("file URL %q returned wrong resource: HTTP %d (%d bytes)", target, status, len(body))
				}
			}
		})
	}
}

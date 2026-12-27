package gallery

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSelectionZIPDownload(t *testing.T) {
	f := newOperationFixture(t, nil)
	coreWrite(t, f.root, "one.txt", "one")
	coreWrite(t, f.root, "folder/two.txt", "two")
	coreWrite(t, f.root, "folder/.env", "private")
	items, _ := json.Marshal([]Item{{Path: "one.txt"}, {Path: "folder", IsDir: true}, {Path: "folder/two.txt"}})
	r, _ := http.NewRequest("GET", f.server.URL+"/api/download_selection_zip?items="+url.QueryEscape(string(items)), nil)
	status, body := f.do(r)
	if status != 200 {
		t.Fatalf("selection ZIP %d: %s", status, body)
	}
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	contents := map[string]string{}
	for _, entry := range z.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if _, duplicate := contents[entry.Name]; duplicate {
			t.Fatalf("duplicate ZIP entry %s", entry.Name)
		}
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		contents[entry.Name] = string(b)
	}
	if len(contents) != 2 || contents["one.txt"] != "one" || contents["folder/two.txt"] != "two" {
		t.Fatalf("unexpected ZIP contents: %#v", contents)
	}
	for _, raw := range []string{`[]`, `null`, `[{"path":"../secret"}]`, `[{"path":"folder/.env"}]`, `[{"path":"one.txt","is_dir":true}]`} {
		r, _ := http.NewRequest("GET", f.server.URL+"/api/download_selection_zip?items="+url.QueryEscape(raw), nil)
		if status, body := f.do(r); status == 200 {
			t.Fatalf("invalid selection %s accepted: %s", raw, body)
		}
	}
	denied := newOperationFixture(t, map[string]any{"allow_all": false, "allow_download": true, "allow_mass_download": false})
	r, _ = http.NewRequest("GET", denied.server.URL+"/api/download_selection_zip?items="+url.QueryEscape(`[{"path":"","is_dir":true}]`), nil)
	if status, body := denied.do(r); status != 403 {
		t.Fatalf("mass download permission bypass %d: %s", status, body)
	}
}

type operationFixture struct {
	t      *testing.T
	root   string
	server *httptest.Server
	client *http.Client
	token  string
}

func newOperationFixture(t *testing.T, overrides map[string]any) *operationFixture {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Root, cfg.StateDir = t.TempDir(), t.TempDir()
	cfg.Options["allow_anonymous_write"] = true
	cfg.Options["allow_all"] = true
	cfg.Options["download_dir"] = "zip"
	for k, v := range overrides {
		cfg.Options[k] = v
	}
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(func() { ts.Close(); s.Close() })
	jar, _ := cookiejar.New(nil)
	f := &operationFixture{t: t, root: cfg.Root, server: ts, client: &http.Client{Jar: jar}}
	resp, err := f.client.Get(ts.URL + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var session map[string]any
	if err = json.NewDecoder(resp.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	f.token, _ = session["csrf_token"].(string)
	if f.token == "" {
		t.Fatal("missing CSRF token")
	}
	return f
}

func (f *operationFixture) post(action string, p map[string]any) (int, []byte) {
	f.t.Helper()
	body, err := json.Marshal(p)
	if err != nil {
		f.t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", f.server.URL+"/api/"+action, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gallery-CSRF", f.token)
	return f.do(req)
}

func (f *operationFixture) do(req *http.Request) (int, []byte) {
	f.t.Helper()
	resp, err := f.client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, body
}

func (f *operationFixture) good(action string, p map[string]any) map[string]any {
	f.t.Helper()
	status, body := f.post(action, p)
	if status != http.StatusOK {
		f.t.Fatalf("%s: status %d: %s", action, status, body)
	}
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil || result["success"] == false {
		f.t.Fatalf("%s failed: %s", action, body)
	}
	return result
}

func operationItems(name string, directory bool) []Item {
	return []Item{{Path: name, IsDir: directory}}
}

func (f *operationFixture) upload(name string, contents []byte, fields map[string]string) (int, []byte) {
	return f.uploadWithID("", name, contents, fields)
}

func (f *operationFixture) uploadWithID(id, name string, contents []byte, fields map[string]string) (int, []byte) {
	f.t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="file"; filename="`+name+`"`)
	header.Set("Content-Type", "application/octet-stream")
	part, err := writer.CreatePart(header)
	if err != nil {
		f.t.Fatal(err)
	}
	part.Write(contents)
	// Clients may append directory metadata after the file part.
	for k, v := range fields {
		writer.WriteField(k, v)
	}
	writer.Close()
	req, _ := http.NewRequest("POST", f.server.URL+"/api/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Gallery-CSRF", f.token)
	if id != "" {
		req.Header.Set("X-Gallery-Upload-ID", id)
	}
	return f.do(req)
}

func TestConcurrentMultipartRetriesPublishOnce(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"upload_exists": "increment", "upload_concurrency": 4})
	coreWrite(t, f.root, "album/keep.txt", "keep")
	id := randomID()
	var replies [4][]byte
	t.Run("requests", func(t *testing.T) {
		for i := range replies {
			t.Run("upload", func(t *testing.T) {
				t.Parallel()
				client := *f
				client.t = t
				status, body := client.uploadWithID(id, "note.txt", []byte("one"), map[string]string{"dir": "album"})
				if status != http.StatusOK {
					t.Fatalf("upload %d: %s", status, body)
				}
				replies[i] = body
			})
		}
	})
	for _, reply := range replies[1:] {
		if !bytes.Equal(replies[0], reply) {
			t.Fatalf("different receipts for concurrent retries: %s and %s", replies[0], reply)
		}
	}
	if data, err := os.ReadFile(filepath.Join(f.root, "album", "note.txt")); err != nil || string(data) != "one" {
		t.Fatalf("wrong contents: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "album", "note-2.txt")); !os.IsNotExist(err) {
		t.Fatalf("concurrent retry created a duplicate: %v", err)
	}
}

func TestMultipartRetryReplaysReceiptOnlyForIdenticalSubmission(t *testing.T) {
	for _, policy := range []string{"increment", "fail", "overwrite"} {
		t.Run(policy, func(t *testing.T) {
			f := newOperationFixture(t, map[string]any{"upload_exists": policy})
			id := randomID()
			send := func(id, data, dir string, want int) []byte {
				t.Helper()
				status, body := f.uploadWithID(id, "note.txt", []byte(data), map[string]string{"dir": dir})
				if status != want {
					t.Fatalf("upload %d, want %d: %s", status, want, body)
				}
				return body
			}
			send("invalid", "original", "", http.StatusBadRequest)
			first := send(id, "original", "", http.StatusOK)
			var result struct {
				FileID string `json:"file_id"`
			}
			if err := json.Unmarshal(first, &result); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(f.root, "note.txt")
			st, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			checkIdentity := func(want int) {
				t.Helper()
				if result.FileID == "" {
					if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
						t.Fatal("missing uploaded file identity")
					}
					return
				}
				req, _ := http.NewRequest(http.MethodHead, f.server.URL+"/api/file?file=note.txt&uploaded_file_id="+result.FileID, nil)
				resp, err := f.client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				if resp.StatusCode != want || (want == http.StatusOK && resp.Header.Get("X-Gallery-Entry-Version") == "") {
					t.Fatalf("wrong upload identity response: %d, want %d", resp.StatusCode, want)
				}
			}
			checkIdentity(http.StatusOK)
			checkReplay := func() {
				t.Helper()
				if replay := send(id, "original", "", http.StatusOK); !bytes.Equal(first, replay) {
					t.Fatalf("different receipts: %s and %s", first, replay)
				}
			}
			checkReplay()
			if after, err := os.Stat(file); err != nil || !os.SameFile(st, after) {
				t.Fatalf("retry replaced the saved file: %v", err)
			}
			send(id, "changed!", "", http.StatusConflict)
			coreWrite(t, f.root, "album/keep.txt", "keep")
			send(id, "original", "album", http.StatusConflict)
			if err := os.Rename(file, file+".moved"); err != nil {
				t.Fatal(err)
			}
			checkReplay()
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Fatalf("retry resurrected a moved file: %v", err)
			}
			send(randomID(), "new file", "", http.StatusOK)
			checkIdentity(http.StatusConflict)
			checkReplay()
			if data, err := os.ReadFile(file); err != nil || string(data) != "new file" {
				t.Fatalf("retry overwrote the new file: %q %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(f.root, "note-2.txt")); !os.IsNotExist(err) {
				t.Fatalf("retry created a numbered copy: %v", err)
			}
		})
	}
}

func TestOperationsRoundTrip(t *testing.T) {
	// This fixture exercises explicitly enabled anonymous legacy writes.
	// Authenticated recycle-bin deletion is covered separately by TestTrash*.
	f := newOperationFixture(t, map[string]any{"trash_enabled": false})
	f.good("new_folder", map[string]any{"items": operationItems("", true), "name": "相册"})
	status, body := f.upload("说明.txt", []byte("first upload"), map[string]string{"dir": "相册", "relativePath": "旅程/说明.txt"})
	if status != http.StatusOK {
		t.Fatalf("upload: %d %s", status, body)
	}
	status, body = f.upload("说明.txt", []byte("second upload"), map[string]string{"dir": "相册/旅程"})
	if status != http.StatusOK || !bytes.Contains(body, []byte("说明-2.txt")) {
		t.Fatalf("increment upload: %d %s", status, body)
	}
	f.good("rename", map[string]any{"items": operationItems("相册/旅程/说明.txt", false), "name": "改名.txt"})
	f.good("text_edit", map[string]any{"items": operationItems("相册/旅程/改名.txt", false), "text": "编辑后的内容"})
	f.good("duplicate", map[string]any{"items": operationItems("相册/旅程/改名.txt", false)})
	f.good("new_folder", map[string]any{"items": operationItems("", true), "name": "目标"})
	f.good("copy", map[string]any{"items": operationItems("相册/旅程/改名.txt", false), "dir": "目标"})
	f.good("move", map[string]any{"items": operationItems("相册/旅程/说明-2.txt", false), "dir": "目标"})
	f.good("zip", map[string]any{"items": operationItems("目标", true), "name": "打包.zip"})
	f.good("new_folder", map[string]any{"items": operationItems("", true), "name": "解压"})
	f.good("unzip", map[string]any{"items": operationItems("打包.zip", false), "dir": "解压"})
	got, err := os.ReadFile(filepath.Join(f.root, "解压/目标/改名.txt"))
	if err != nil || string(got) != "编辑后的内容" {
		t.Fatalf("archive roundtrip: %q %v", got, err)
	}
	status, body = f.post("get_downloadables", map[string]any{"items": operationItems("解压", true)})
	var downloadable []map[string]any
	if status != http.StatusOK || json.Unmarshal(body, &downloadable) != nil || len(downloadable) != 2 {
		t.Fatalf("downloadables: %d %s", status, body)
	}
	for _, item := range downloadable {
		if item["url_path"] == "" || item["filesize"].(float64) <= 0 {
			t.Fatalf("incomplete download entry: %#v", item)
		}
	}
	req, _ := http.NewRequest("GET", f.server.URL+"/api/download_dir_zip?dir="+"%E7%9B%AE%E6%A0%87", nil)
	status, body = f.do(req)
	if status != http.StatusOK {
		t.Fatalf("directory download: %d %s", status, body)
	}
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(z.File) != 3 {
		t.Fatalf("downloaded ZIP: %v", err)
	}
	f.good("new_file", map[string]any{"items": operationItems("", true), "name": "empty.txt"})
	f.good("text_edit", map[string]any{"items": operationItems("empty.txt", false), "text": ""})
	result := f.good("delete", map[string]any{"items": operationItems("解压", true)})
	changes, _ := result["album_changes"].(map[string]any)
	if result["trashed"] != nil || len(changes) != 1 || changes["解压"] != "" {
		t.Fatalf("unexpected permanent album deletion result: %v", result)
	}
	if _, err = os.Stat(filepath.Join(f.root, "解压")); !os.IsNotExist(err) {
		t.Fatalf("directory was not removed: %v", err)
	}
}

func TestUploadPathsLimitsAndCollisionModes(t *testing.T) {
	for _, attack := range []struct{ name, dir, relative string }{
		{"evil.txt", "../outside", ""},
		{"evil.txt", "", "../evil.txt"},
		{"../evil.txt", "", ""},
		{"evil.txt", "", "/tmp/evil.txt"},
		{"config.php", "", ""},
		{"evil.txt", "", "_files/config/evil.txt"},
	} {
		t.Run(attack.name+attack.dir+attack.relative, func(t *testing.T) {
			f := newOperationFixture(t, nil)
			expectUnchangedRootEntries(t, f.root)
			status, body := f.upload(attack.name, []byte("not executable"), map[string]string{"dir": attack.dir, "relativePath": attack.relative})
			if status < 400 {
				t.Fatalf("unsafe upload accepted: %d %s", status, body)
			}
		})
	}
	f := newOperationFixture(t, map[string]any{"upload_max_filesize": 4})
	status, _ := f.upload("big.txt", []byte("12345"), nil)
	if status < 400 {
		t.Fatal("oversized upload accepted")
	}
	os.Mkdir(filepath.Join(f.root, "selected"), 0755)
	status, _ = f.upload("escape.txt", []byte("safe"), map[string]string{"dir": "selected", "relativePath": "../escape.txt"})
	if status < 400 {
		t.Fatal("relative upload escaped the selected directory")
	}
	if _, err := os.Stat(filepath.Join(f.root, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("escaped upload was written")
	}
	for _, mode := range []string{"fail", "overwrite"} {
		t.Run(mode, func(t *testing.T) {
			f := newOperationFixture(t, map[string]any{"upload_exists": mode})
			if err := os.WriteFile(filepath.Join(f.root, "same.txt"), []byte("old"), 0644); err != nil {
				t.Fatal(err)
			}
			status, body := f.upload("same.txt", []byte("new"), nil)
			got, _ := os.ReadFile(filepath.Join(f.root, "same.txt"))
			if mode == "fail" && (status < 400 || string(got) != "old") {
				t.Fatalf("fail mode changed data: %d %s %q", status, body, got)
			}
			if mode == "overwrite" && (status != http.StatusOK || string(got) != "new") {
				t.Fatalf("overwrite failed: %d %s %q", status, body, got)
			}
		})
	}
}

func operationTestArchive(t *testing.T, members []struct {
	name, contents string
	mode           os.FileMode
}) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, member := range members {
		h := &zip.FileHeader{Name: member.name, Method: zip.Store}
		h.SetMode(member.mode)
		w, err := writer.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(member.contents))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestArchiveRejectsUnsafeMembersBeforeWriting(t *testing.T) {
	for _, attack := range []struct {
		name, contents string
		mode           os.FileMode
	}{
		{"../escape.txt", "escape", 0644},
		{"/absolute.txt", "escape", 0644},
		{"a/../../escape.txt", "escape", 0644},
		{`..\escape.txt`, "escape", 0644},
		{"link", "../outside", os.ModeSymlink | 0777},
		{"_files/config/config.php", "private", 0644},
		{"device", "", os.ModeNamedPipe | 0600},
	} {
		t.Run(attack.name, func(t *testing.T) {
			f := newOperationFixture(t, nil)
			archive := operationTestArchive(t, []struct {
				name, contents string
				mode           os.FileMode
			}{{"safe.txt", "safe", 0644}, attack})
			os.WriteFile(filepath.Join(f.root, "input.zip"), archive, 0644)
			status, body := f.post("unzip", map[string]any{"items": operationItems("input.zip", false), "dir": ""})
			if status < 400 {
				t.Fatalf("unsafe archive accepted: %d %s", status, body)
			}
			if _, err := os.Stat(filepath.Join(f.root, "safe.txt")); !os.IsNotExist(err) {
				t.Fatalf("preflight failed after writing safe member: %v", err)
			}
		})
	}
}

func TestArchiveBoundsAndCRCProtectExistingFiles(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"max_extract_bytes": 64})
	archive := operationTestArchive(t, []struct {
		name, contents string
		mode           os.FileMode
	}{{"first.txt", strings.Repeat("a", 40), 0644}, {"second.txt", strings.Repeat("b", 40), 0644}})
	os.WriteFile(filepath.Join(f.root, "large.zip"), archive, 0644)
	status, body := f.post("unzip", map[string]any{"items": operationItems("large.zip", false)})
	if status < 400 {
		t.Fatalf("uncompressed limit ignored: %d %s", status, body)
	}
	archive = operationTestArchive(t, []struct {
		name, contents string
		mode           os.FileMode
	}{{"existing.txt", "new contents", 0644}, {"broken.txt", "unique CRC fixture", 0644}})
	where := bytes.Index(archive, []byte("unique CRC fixture"))
	if where < 0 {
		t.Fatal("missing archive fixture bytes")
	}
	archive[where] ^= 1
	os.WriteFile(filepath.Join(f.root, "existing.txt"), []byte("preserve"), 0644)
	os.WriteFile(filepath.Join(f.root, "broken.zip"), archive, 0644)
	status, body = f.post("unzip", map[string]any{"items": operationItems("broken.zip", false)})
	if status < 400 {
		t.Fatalf("bad CRC accepted: %d %s", status, body)
	}
	got, _ := os.ReadFile(filepath.Join(f.root, "existing.txt"))
	if string(got) != "preserve" {
		t.Fatalf("bad archive replaced existing file: %q", got)
	}
}

func TestCopyMoveOverwritesOnlyOlderAndRejectsSelf(t *testing.T) {
	f := newOperationFixture(t, nil)
	os.Mkdir(filepath.Join(f.root, "source"), 0755)
	os.Mkdir(filepath.Join(f.root, "target"), 0755)
	for _, name := range []string{"source/file.txt", "target/file.txt"} {
		os.WriteFile(filepath.Join(f.root, name), []byte(name), 0644)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(f.root, "target/file.txt"), old, old)
	f.good("copy", map[string]any{"items": operationItems("source/file.txt", false), "dir": "target"})
	got, _ := os.ReadFile(filepath.Join(f.root, "target/file.txt"))
	if string(got) != "source/file.txt" {
		t.Fatalf("older file not replaced: %q", got)
	}
	sourceInfo, _ := os.Stat(filepath.Join(f.root, "source/file.txt"))
	targetInfo, _ := os.Stat(filepath.Join(f.root, "target/file.txt"))
	stampDifference := sourceInfo.ModTime().Sub(targetInfo.ModTime())
	if stampDifference > time.Microsecond || stampDifference < -time.Microsecond {
		t.Fatalf("copy lost source modification time: %s", stampDifference)
	}
	status, _ := f.post("copy", map[string]any{"items": operationItems("source/file.txt", false), "dir": "target"})
	if status < 400 {
		t.Fatal("equal or newer destination should be preserved")
	}
	os.Chtimes(filepath.Join(f.root, "target/file.txt"), old, old)
	f.good("move", map[string]any{"items": operationItems("source/file.txt", false), "dir": "target"})
	if _, err := os.Stat(filepath.Join(f.root, "source/file.txt")); !os.IsNotExist(err) {
		t.Fatal("move did not remove original")
	}
	status, _ = f.post("copy", map[string]any{"items": operationItems("source", true), "dir": "source"})
	if status < 400 {
		t.Fatal("copy into self accepted")
	}
	if err := os.Symlink("source", filepath.Join(f.root, "alias")); err == nil {
		status, _ = f.post("copy", map[string]any{"items": operationItems("source", true), "dir": "alias"})
		if status < 400 {
			t.Fatal("copy into self through a symlink accepted")
		}
	}
}

func TestFileOperationsRejectReplacedSelectionBeforeFirstChange(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"trash_enabled": false})
	coreWrite(t, f.root, "first.txt", "keep")
	coreWrite(t, f.root, "second.jpg", "old")
	coreWrite(t, f.root, "dest/existing.txt", "other")
	listing := f.good("files", map[string]any{"dir": ""})["files"].(map[string]any)
	version := listing["second.jpg"].(map[string]any)["image_version"]
	if version == nil {
		t.Skip("file identity not available")
	}
	items := []map[string]any{{"path": "first.txt"}, {"path": "second.jpg", "version": version}}
	// Give the replacement the same length and timestamp as the selected photo.
	target := filepath.Join(f.root, "second.jpg")
	old, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	coreWrite(t, f.root, "incoming.jpg", "new")
	if err := os.Chtimes(filepath.Join(f.root, "incoming.jpg"), old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.root, "incoming.jpg"), target); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"delete", "move", "copy", "rename", "duplicate", "zip", "unzip"} {
		params := map[string]any{"items": items, "dir": "dest"}
		if action == "rename" {
			params["items"], params["name"] = items[1:], "renamed.jpg"
		}
		status, body := f.post(action, params)
		if status != http.StatusConflict || !bytes.Contains(body, []byte("item_changed")) {
			t.Fatalf("stale %s selection: %d %s", action, status, body)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(f.root, "dest")); err != nil || len(entries) != 1 {
		t.Fatalf("stale batch changed destination: %v %v", entries, err)
	}
	for name, want := range map[string]string{"first.txt": "keep", "second.jpg": "new"} {
		if got, err := os.ReadFile(filepath.Join(f.root, name)); err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
	listing = f.good("files", map[string]any{"dir": ""})["files"].(map[string]any)
	items[0]["version"] = listing["first.txt"].(map[string]any)["entry_version"]
	items[1]["version"] = listing["second.jpg"].(map[string]any)["image_version"]
	if items[0]["version"] == nil || items[1]["version"] == version {
		t.Fatal("missing or stale entry version")
	}
	f.good("delete", map[string]any{"items": items})
}

func TestRenameReturnsNewVersionWithoutDeletePermission(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"allow_all": false, "allow_files": true, "allow_rename": true})
	coreWrite(t, f.root, "original.txt", "original")
	list := func(name string) any {
		files := f.good("files", map[string]any{"dir": ""})["files"].(map[string]any)
		return files[name].(map[string]any)["entry_version"]
	}
	version := list("original.txt")
	if version == nil && runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("file identity not available")
	}
	renamed := f.good("rename", map[string]any{
		"items": []map[string]any{{"path": "original.txt", "version": version}}, "name": "new.txt",
	})
	if version == nil || renamed["version"] == version || renamed["version"] != list("new.txt") {
		t.Fatalf("unexpected rename versions: %v, %v", version, renamed)
	}
}

func TestPartialTrashReportsOnlyDeletedAlbums(t *testing.T) {
	s, r := trashFixture(t)
	state(r).Options["trash_max_items"] = 1
	for _, album := range []string{"first", "second"} {
		coreWrite(t, s.root.Name(), album+"/photo.jpg", album)
	}
	w := httptest.NewRecorder()
	s.handleOperation(w, r, "delete", Params{"items": []Item{{Path: "first", IsDir: true}, {Path: "second", IsDir: true}}})
	var result struct {
		Success, Fail, Trashed int
		Albums                 map[string]string `json:"album_changes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	target, deleted := result.Albums["first"]
	if w.Code != http.StatusOK || result.Success != 1 || result.Trashed != 1 || result.Fail != 1 ||
		len(result.Albums) != 1 || !deleted || target != "" {
		t.Fatalf("unexpected partial trash response: %d %s", w.Code, w.Body.String())
	}
}

func TestPartialTrashReportsRequestedFileChanges(t *testing.T) {
	s, r := trashFixture(t)
	state(r).Options["trash_max_items"] = 2
	for _, name := range []string{"legacy.txt", "moved.txt", "stayed.txt"} {
		coreWrite(t, s.root.Name(), name, name)
	}
	status, legacy := s.operationResult(r, "delete", Params{"items": operationItems("legacy.txt", false)})
	if status != http.StatusOK || legacy.(map[string]any)["file_changes"] != nil {
		t.Fatalf("unexpected legacy delete response: %d %v", status, legacy)
	}
	status, response := s.operationResult(r, "delete", Params{
		"items": []Item{{Path: "moved.txt"}, {Path: "stayed.txt"}}, "report_file_changes": true,
	})
	result := response.(map[string]any)
	changes, _ := result["file_changes"].(map[string]string)
	target, deleted := changes["moved.txt"]
	if status != http.StatusOK || result["success"] != 1 || result["fail"] != 1 || len(changes) != 1 || !deleted || target != "" {
		t.Fatalf("unexpected partial trash result: %d %v", status, result)
	}
}

func TestCopyMoveKeepBoth(t *testing.T) {
	for _, action := range []string{"copy", "move"} {
		t.Run(action, func(t *testing.T) {
			f := newOperationFixture(t, nil)
			target := "target/IMG.jpg"
			coreWrite(t, f.root, target, "original photo")
			coreWrite(t, f.root, "target/IMG-2.jpg", "previous import")
			coreWrite(t, f.root, "target/旅行.秋/封面.jpg", "original cover")
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(filepath.Join(f.root, target), old, old); err != nil {
				t.Fatal(err)
			}
			sources := map[string]string{
				"phone/IMG.jpg": "phone", "camera/IMG.jpg": "camera",
				"phone/旅行.秋/封面.jpg": "new cover", "phone/其他.jpg": "other photo",
			}
			for name, content := range sources {
				coreWrite(t, f.root, name, content)
			}
			items := []Item{{Path: "phone/IMG.jpg"}, {Path: "camera/IMG.jpg"}, {Path: "phone/旅行.秋", IsDir: true}, {Path: "phone/其他.jpg"}}
			result := f.good(action, map[string]any{"items": items, "dir": "target", "conflict": "keep_both", "report_file_changes": true})
			if result["success"] != float64(len(items)) || result["fail"] != float64(0) || result["filename"] != nil {
				t.Fatalf("batch result: %v", result)
			}
			changes, _ := result["album_changes"].(map[string]any)
			if action == "move" && (len(changes) != 1 || changes["phone/旅行.秋"] != "target/旅行.秋-2") ||
				action == "copy" && len(changes) != 0 {
				t.Fatalf("%s reported incorrect album changes: %v", action, changes)
			}
			files, _ := result["file_changes"].(map[string]any)
			if action == "move" && (len(files) != 3 || files["phone/IMG.jpg"] != "target/IMG-3.jpg" ||
				files["camera/IMG.jpg"] != "target/IMG-4.jpg" || files["phone/其他.jpg"] != "target/其他.jpg") ||
				action == "copy" && len(files) != 0 {
				t.Fatalf("%s reported incorrect file changes: %v", action, files)
			}
			want := map[string]string{
				"IMG.jpg": "original photo", "IMG-2.jpg": "previous import", "IMG-3.jpg": "phone", "IMG-4.jpg": "camera",
				"旅行.秋/封面.jpg": "original cover", "旅行.秋-2/封面.jpg": "new cover", "其他.jpg": "other photo",
			}
			for name, content := range want {
				got, err := os.ReadFile(filepath.Join(f.root, "target", name))
				if err != nil || string(got) != content {
					t.Fatalf("target/%s: got %q, want %q, err %v", name, got, content, err)
				}
			}
			for name, content := range sources {
				got, err := os.ReadFile(filepath.Join(f.root, name))
				if action == "move" {
					if !os.IsNotExist(err) {
						t.Fatalf("move retained %s: %v", name, err)
					}
				} else if err != nil || string(got) != content {
					t.Fatalf("copy changed %s: %q, %v", name, got, err)
				}
			}
		})
	}
}

func TestKeepBothRejectsFilteredNameAndUnknownPolicy(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"files_exclude": "IMG-2.jpg"})
	coreWrite(t, f.root, "target/IMG.jpg", "original")
	coreWrite(t, f.root, "source/IMG.jpg", "new")
	for _, action := range []string{"copy", "move"} {
		for _, conflict := range []string{"keep_both", "typo"} {
			status, body := f.post(action, map[string]any{"items": operationItems("source/IMG.jpg", false), "dir": "target", "conflict": conflict})
			if status != http.StatusBadRequest {
				t.Fatalf("%s %s: HTTP %d %s", action, conflict, status, body)
			}
		}
	}
	for name, want := range map[string]string{"target/IMG.jpg": "original", "source/IMG.jpg": "new"} {
		got, err := os.ReadFile(filepath.Join(f.root, name))
		if err != nil || string(got) != want {
			t.Fatalf("unexpected change to %s: %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.root, "target/IMG-2.jpg")); !os.IsNotExist(err) {
		t.Fatalf("excluded name was created: %v", err)
	}
}

func TestKeepBothPreservesConcurrentHostFile(t *testing.T) {
	f := newOperationFixture(t, nil)
	app := f.server.Config.Handler.(*Server)
	r := &http.Request{}
	coreWrite(t, f.root, "source/photo.jpg", "selected photo")
	if err := os.Mkdir(filepath.Join(f.root, "target"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", filepath.Join(f.root, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"copy", "move"} {
		// A process outside Gallery claims the name after conflict resolution.
		target, err := operationUnique(app.root, "alias/photo.jpg", false)
		if err != nil {
			t.Fatal(err)
		}
		coreWrite(t, f.root, target, "external photo")
		if action == "copy" {
			err = app.copyTree(r, "source/photo.jpg", target, true)
		} else {
			err = app.moveItem(r, "source/photo.jpg", target, true)
		}
		if !os.IsExist(err) {
			t.Fatalf("%s after external collision: %v", action, err)
		}
		for name, want := range map[string]string{"source/photo.jpg": "selected photo", target: "external photo"} {
			got, err := os.ReadFile(filepath.Join(f.root, name))
			if err != nil || string(got) != want {
				t.Fatalf("%s: %s = %q, %v", action, name, got, err)
			}
		}
	}
}

func TestNewNamePreservesConcurrentHostFile(t *testing.T) {
	f := newOperationFixture(t, nil)
	app := f.server.Config.Handler.(*Server)
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	for _, action := range []string{"rename", "zip"} {
		t.Run(action, func(t *testing.T) {
			source := action + "-photo.txt"
			coreWrite(t, f.root, source, "original")
			name := action + "-result"
			if err := operationMustNotExist(app.root, name); err != nil {
				t.Fatal(err)
			}
			// A local tool claims the name after the API has checked it.
			coreWrite(t, f.root, name, "other file")
			var err error
			if action == "rename" {
				err = app.renameItem(r, source, name)
			} else {
				err = app.createArchive(r, []string{source}, name)
			}
			if !errors.Is(err, os.ErrExist) && !errors.Is(err, errDestinationExists) {
				t.Errorf("%s: expected a name conflict, got %v", action, err)
			}
			for file, want := range map[string]string{source: "original", name: "other file"} {
				if got, err := app.root.ReadFile(file); err != nil || string(got) != want {
					t.Errorf("%s changed or removed %s", action, file)
				}
			}
		})
	}
}

func TestExtractInWritableAlbumUnderReadOnlyRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user to enforce directory permissions")
	}
	for _, readOnly := range []string{".", "collection"} {
		t.Run("read-only "+readOnly, func(t *testing.T) {
			f := newOperationFixture(t, nil)
			coreWrite(t, f.root, "collection/album/notes.txt", "notes")
			f.good("zip", map[string]any{"items": operationItems("collection/album", true), "name": "bundle.zip"})
			note := filepath.Join(f.root, "collection/album/notes.txt")
			if err := os.Remove(note); err != nil {
				t.Fatal(err)
			}
			parent := filepath.Join(f.root, readOnly)
			if err := os.Chmod(parent, 0555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(parent, 0755) })
			f.good("unzip", map[string]any{"items": operationItems("collection/bundle.zip", false), "dir": "collection"})
			if got, err := os.ReadFile(note); err != nil || string(got) != "notes" {
				t.Fatalf("extracted note: %q, %v", got, err)
			}
		})
	}
}

func TestPublishArchiveMemberAcrossMounts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses the Linux shared-memory mount")
	}
	dest, err := os.MkdirTemp("/dev/shm", "gallery-unzip-")
	if err != nil {
		t.Skipf("shared-memory mount unavailable: %v", err)
	}
	defer os.RemoveAll(dest)
	source := filepath.Join(t.TempDir(), "staged")
	target := filepath.Join(dest, "photo")
	if err := os.WriteFile(source, []byte("new photo"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, target); err == nil {
		t.Skip("temporary directories share a filesystem")
	} else if !errors.Is(err, syscall.EXDEV) {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("old photo"), 0644); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1650000000, 0)
	if err := os.Chtimes(source, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot("/")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := publishArchiveMember(context.Background(), root, strings.TrimPrefix(source, "/"), strings.TrimPrefix(target, "/")); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new photo" {
		t.Fatalf("published photo: %q, %v", got, err)
	}
	if info, err := os.Stat(target); err != nil || !info.ModTime().Equal(stamp) {
		t.Fatal("did not preserve the staged modification time")
	}
}

func TestKeepBothLongPhotoName(t *testing.T) {
	f := newOperationFixture(t, nil)
	name := strings.Repeat("a", 251) + ".jpg"
	coreWrite(t, f.root, "source/"+name, "new")
	coreWrite(t, f.root, "target/"+name, "old")
	result := f.good("move", map[string]any{"items": operationItems("source/"+name, false), "dir": "target", "conflict": "keep_both"})
	saved := strings.Repeat("a", 249) + "-2.jpg"
	if result["filename"] != saved {
		t.Fatalf("reported filename: %v, want %q", result["filename"], saved)
	}
	got, err := os.ReadFile(filepath.Join(f.root, "target", saved))
	if err != nil || string(got) != "new" {
		t.Fatalf("numbered maximum-length name: %q, %v", got, err)
	}
}

func TestKeepBothCopyRebasesLinkFromFinalAlbum(t *testing.T) {
	f := newOperationFixture(t, nil)
	coreWrite(t, f.root, "library/shared.jpg", "shared photo")
	coreWrite(t, f.root, "library/album/nested/photo.jpg", "local photo")
	coreWrite(t, f.root, "other/target/album/existing.jpg", "original album")
	if err := os.Symlink("../../shared.jpg", filepath.Join(f.root, "library/album/nested/link.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other/target", filepath.Join(f.root, "shortcut")); err != nil {
		t.Fatal(err)
	}
	f.good("copy", map[string]any{"items": operationItems("library/album", true), "dir": "shortcut", "conflict": "keep_both"})
	link := filepath.Join(f.root, "other/target/album-2/nested/link.jpg")
	got, err := os.ReadFile(link)
	if err != nil || string(got) != "shared photo" {
		t.Fatalf("link in published directory: %q, %v", got, err)
	}
	if _, err = os.Readlink(link); err != nil {
		t.Fatalf("link lost its type: %v", err)
	}
}

func TestMovingRelativeSymlinkPreservesItsTarget(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"allow_symlinks": true})
	os.WriteFile(filepath.Join(f.root, "original.txt"), []byte("linked content"), 0644)
	os.Mkdir(filepath.Join(f.root, "target"), 0755)
	if err := os.Symlink("original.txt", filepath.Join(f.root, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	f.good("move", map[string]any{"items": operationItems("link.txt", false), "dir": "target"})
	got, err := os.ReadFile(filepath.Join(f.root, "target/link.txt"))
	if err != nil || string(got) != "linked content" {
		t.Fatalf("moved symlink target changed: %q %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(f.root, "link.txt")); !os.IsNotExist(err) {
		t.Fatalf("move retained original symlink: %v", err)
	}
	f.good("duplicate", map[string]any{"items": operationItems("target/link.txt", false), "name": "duplicate.txt"})
	got, err = os.ReadFile(filepath.Join(f.root, "target/duplicate.txt"))
	if err != nil || string(got) != "linked content" {
		t.Fatalf("copied symlink target changed: %q %v", got, err)
	}
}

func TestArchiveDownloadOmitsProtectedFilesAndDeleteRejectsRoot(t *testing.T) {
	f := newOperationFixture(t, nil)
	os.WriteFile(filepath.Join(f.root, "visible.txt"), []byte("public"), 0644)
	os.WriteFile(filepath.Join(f.root, ".env"), []byte("private"), 0644)
	os.Mkdir(filepath.Join(f.root, "_files"), 0755)
	os.WriteFile(filepath.Join(f.root, "_files/config.php"), []byte("private"), 0644)
	req, _ := http.NewRequest("GET", f.server.URL+"/api/download_dir_zip?dir=", nil)
	status, body := f.do(req)
	if status != http.StatusOK {
		t.Fatalf("root archive failed: %d %s", status, body)
	}
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(archive.File) != 1 || archive.File[0].Name != "visible.txt" {
		t.Fatalf("archive included protected paths: %v %#v", err, archive)
	}
	status, _ = f.post("delete", map[string]any{"items": operationItems("", true)})
	if status < 400 {
		t.Fatal("gallery root deletion accepted")
	}
}

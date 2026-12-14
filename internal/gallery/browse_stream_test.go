package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func browseRequest(t *testing.T, s *Server, action string, params any, user, password string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/"+action, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if user != "" {
		r.SetBasicAuth(user, password)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func decodeBrowseFrames(t *testing.T, body []byte) []map[string]any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(body))
	var frames []map[string]any
	for {
		var frame map[string]any
		if err := decoder.Decode(&frame); errors.Is(err, io.EOF) {
			return frames
		} else if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, frame)
	}
}

func streamFiles(t *testing.T, frames []map[string]any) map[string]any {
	t.Helper()
	files := map[string]any{}
	for _, frame := range frames {
		if frame["type"] != "files" {
			continue
		}
		for _, raw := range frame["files"].([]any) {
			file := raw.(map[string]any)
			name := file["basename"].(string)
			if files[name] != nil {
				t.Fatalf("duplicate stream entry %q", name)
			}
			files[name] = file
		}
	}
	return files
}

func TestBrowseStreamMatchesLegacyAndBatches(t *testing.T) {
	s := mediaTestServer(t)
	root := s.root.Name()
	s.cfg.Options["files_exclude"] = `^secret`
	s.cfg.Options["dirs_exclude"] = `^denied`
	for i := range directoryBatchSize + 4 {
		coreWrite(t, root, fmt.Sprintf("file-%03d.txt", i), "small generated file")
	}
	coreWrite(t, root, "secret.txt", "filtered")
	coreWrite(t, root, "denied/inside.txt", "filtered directory")
	coreWrite(t, root, "folder/inside.txt", "nested")
	coreWrite(t, root, ".hidden.txt", "protected")
	coreWrite(t, root, "index.php", "protected")
	coreWrite(t, root, "_files/private.txt", "protected")
	coreWrite(t, root, "README", "extensionless file")
	coreWrite(t, root, "module.ts", "const value = 1;")
	coreWrite(t, root, "movie.url", "[InternetShortcut]\nURL=https://example.test/video.mp4\n")
	coreWrite(t, root, "invalid.url", "URL=javascript:alert(1)\n")
	makeTestPNG(t, filepath.Join(root, "照片.png"), 12, 6)
	makeTestPNG(t, filepath.Join(root, "preview-照片.png.png"), 2, 1)
	makeTestPNG(t, filepath.Join(root, "preview-folder.png"), 2, 1)
	makeTestPNG(t, filepath.Join(root, "preview-secret.txt.png"), 2, 1)
	makeTestPNG(t, filepath.Join(root, "preview-missing.png"), 2, 1)
	if err := os.Symlink("README", filepath.Join(root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	w := browseRequest(t, s, "files_stream", Params{"dir": ""}, "", "")
	if w.Code != http.StatusOK || !w.Flushed {
		t.Fatalf("stream was not flushed: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Type") != "application/x-ndjson; charset=utf-8" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("stream headers: %v", w.Header())
	}
	frames := decodeBrowseFrames(t, w.Body.Bytes())
	if frames[0]["type"] != "directory" || frames[len(frames)-1]["type"] != "done" {
		t.Fatalf("invalid frame order: %v", frames)
	}
	for _, key := range []string{"files", "files_count", "images_count", "dirsize"} {
		if _, exists := frames[0]["directory"].(map[string]any)[key]; exists {
			t.Fatalf("initial directory contains premature %q", key)
		}
	}
	batchCount := 0
	previews := map[string]any{}
	for _, frame := range frames {
		switch frame["type"] {
		case "files":
			batchCount++
			if count := len(frame["files"].([]any)); count == 0 || count > directoryBatchSize {
				t.Fatalf("unexpected batch size %d", count)
			}
		case "previews":
			for key, value := range frame["previews"].(map[string]any) {
				previews[key] = value
			}
		}
	}
	if batchCount < 2 {
		t.Fatalf("expected multiple small batches, got %d", batchCount)
	}
	files := streamFiles(t, frames)
	for _, raw := range files {
		item := raw.(map[string]any)
		if item["image"] != nil || item["panorama_resized"] != nil {
			t.Fatal("lightweight list eagerly included image metadata")
		}
	}
	if !reflect.DeepEqual(previews, map[string]any{"照片.png": galleryURL("preview-照片.png.png"), "folder": galleryURL("preview-folder.png")}) {
		t.Fatalf("preview targets changed or disclosed filtered names: %v", previews)
	}
	legacy := browseRequest(t, s, "files", Params{"dir": ""}, "", "")
	var old map[string]any
	if legacy.Code != http.StatusOK || json.Unmarshal(legacy.Body.Bytes(), &old) != nil {
		t.Fatalf("legacy listing failed: %d %s", legacy.Code, legacy.Body.String())
	}
	for name, raw := range old["files"].(map[string]any) {
		item := raw.(map[string]any)
		if value := item["custom_preview"]; value != nil && previews[name] != value {
			t.Fatalf("custom preview differs for %q", name)
		}
		delete(item, "custom_preview")
		delete(item, "image")
		delete(item, "panorama_resized")
	}
	if !reflect.DeepEqual(files, old["files"]) {
		t.Fatalf("stream differs from legacy visible files\nstream: %#v\nlegacy: %#v", files, old["files"])
	}
	done := frames[len(frames)-1]
	for _, key := range []string{"files_count", "images_count", "dirsize"} {
		if done[key] != old[key] {
			t.Fatalf("%s differs: stream=%v legacy=%v", key, done[key], old[key])
		}
	}
}

func TestDirectoryMetadataOnly(t *testing.T) {
	s := mediaTestServer(t)
	coreWrite(t, s.root.Name(), "album/photo.txt", "fixture")
	w := browseRequest(t, s, "files", Params{"dir": "album", "metadata_only": true}, "", "")
	var dir map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &dir) != nil ||
		dir["path"] != "album" || dir["is_dir"] != true || dir["files"] != nil {
		t.Fatalf("unexpected directory metadata: %d %s", w.Code, w.Body.String())
	}
}

func TestBrowseStreamDefersMetadataAndDocumentEnumeration(t *testing.T) {
	s := mediaTestServer(t)
	s.cfg.Options["cache"] = true
	root := s.root.Name()
	coreWrite(t, root, "album/note.txt", "small generated text")
	makeTestPNG(t, filepath.Join(root, "image.png"), 12, 6)
	makeTestPNG(t, filepath.Join(root, "album", "nested.png"), 7, 3)
	for _, dir := range []string{"", "album"} {
		w := browseRequest(t, s, "files_stream", Params{"dir": dir}, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("stream failed: %d %s", w.Code, w.Body.String())
		}
	}
	document := httptest.NewRecorder()
	s.ServeHTTP(document, httptest.NewRequest(http.MethodGet, "/?dir=album", nil))
	_, bootstrap, ok := strings.Cut(document.Body.String(), "globalThis.__GALLERY__=")
	var config map[string]any
	if document.Code != http.StatusOK || !ok || json.NewDecoder(strings.NewReader(bootstrap)).Decode(&config) != nil {
		t.Fatalf("invalid document bootstrap: %d", document.Code)
	}
	dirs := config["dirs"].(map[string]any)
	if len(dirs) != 2 || config["query_path_invalid"] != false || config["start_path"] != "album" {
		t.Fatalf("root/start validation changed: %v", dirs)
	}
	for name, raw := range dirs {
		for _, key := range []string{"files", "files_count", "images_count", "dirsize"} {
			if _, exists := raw.(map[string]any)[key]; exists {
				t.Fatalf("document eagerly enumerated %q via %q", name, key)
			}
		}
	}
	cached, err := filepath.Glob(filepath.Join(s.cacheDir, "metadata", "*.json"))
	if err != nil || len(cached) != 0 {
		t.Fatalf("stream/document eagerly extracted cacheable PNG metadata: %v %v", cached, err)
	}
	metadata := browseRequest(t, s, "file_metadata", Params{"file": "image.png"}, "", "")
	var result map[string]any
	if metadata.Code != http.StatusOK || json.Unmarshal(metadata.Body.Bytes(), &result) != nil {
		t.Fatalf("on-demand metadata failed: %d %s", metadata.Code, metadata.Body.String())
	}
	image := result["image"].(map[string]any)
	if result["path"] != "image.png" || result["mime"] != "image/png" || image["width"] != float64(12) || image["height"] != float64(6) {
		t.Fatalf("wrong on-demand metadata: %v", result)
	}
	cached, _ = filepath.Glob(filepath.Join(s.cacheDir, "metadata", "*.json"))
	if len(cached) != 1 {
		t.Fatalf("on-demand metadata did not populate exactly its own cache: %v", cached)
	}
	plain := browseRequest(t, s, "file_metadata", Params{"file": "album/note.txt"}, "", "")
	if plain.Code != http.StatusOK || json.Unmarshal(plain.Body.Bytes(), &result) != nil {
		t.Fatalf("non-image metadata failed: %d", plain.Code)
	}
	var plainResult map[string]any
	if json.Unmarshal(plain.Body.Bytes(), &plainResult) != nil || plainResult["image"] != nil || plainResult["path"] != "album/note.txt" {
		t.Fatalf("unexpected non-image metadata: %v", plainResult)
	}
}

func TestBrowseStreamAndMetadataRespectAuthorization(t *testing.T) {
	c := coreConfig(t)
	c.Options["username"], c.Options["password"] = "admin", "browse-admin-password"
	c.Users["reader"] = map[string]any{"password": "browse-reader-password", "root": "scope", "files_exclude": `^secret`, "dirs_exclude": `^blocked`}
	coreWrite(t, c.Root, "scope/visible.txt", "visible")
	coreWrite(t, c.Root, "scope/secret.txt", "filtered")
	coreWrite(t, c.Root, "scope/blocked/inside.txt", "filtered")
	coreWrite(t, c.Root, "scope/.hidden.txt", "protected")
	makeTestPNG(t, filepath.Join(c.Root, "outside.png"), 2, 1)
	makeTestPNG(t, filepath.Join(c.Root, "scope", "image.png"), 2, 1)
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, action := range []string{"files_stream", "file_metadata"} {
		if w := browseRequest(t, s, action, Params{"dir": "", "file": "image.png"}, "", ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", action, w.Code)
		}
		get := httptest.NewRequest(http.MethodGet, "/api/"+action, nil)
		get.SetBasicAuth("reader", "browse-reader-password")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, get)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: %d", action, w.Code)
		}
	}
	w := browseRequest(t, s, "files_stream", Params{"dir": ""}, "reader", "browse-reader-password")
	if w.Code != http.StatusOK {
		t.Fatalf("scoped stream: %d %s", w.Code, w.Body.String())
	}
	files := streamFiles(t, decodeBrowseFrames(t, w.Body.Bytes()))
	if len(files) != 2 || files["visible.txt"] == nil || files["image.png"] == nil || files["image.png"].(map[string]any)["path"] != "image.png" {
		t.Fatalf("stream escaped user root or filters: %v", files)
	}
	for _, test := range []struct{ action, key, value string }{
		{"files_stream", "dir", "blocked"}, {"files_stream", "dir", "../"},
		{"files_stream", "dir", "visible.txt"}, {"files_stream", "dir", "missing"},
		{"file_metadata", "file", "../outside.png"}, {"file_metadata", "file", "outside.png"},
		{"file_metadata", "file", "secret.txt"}, {"file_metadata", "file", ".hidden.txt"},
		{"file_metadata", "file", "blocked/inside.txt"}, {"file_metadata", "file", ""},
	} {
		w := browseRequest(t, s, test.action, Params{test.key: test.value}, "reader", "browse-reader-password")
		if w.Code < 400 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || w.Flushed {
			t.Fatalf("%s %q not rejected before streaming: %d %s", test.action, test.value, w.Code, w.Body.String())
		}
	}
	if w := browseRequest(t, s, "file_metadata", Params{"file": "image.png"}, "reader", "browse-reader-password"); w.Code != http.StatusOK {
		t.Fatalf("scoped metadata: %d %s", w.Code, w.Body.String())
	}
	// The new routes must not bypass an explicit denial of legacy listing.
	s.mu.Lock()
	s.cfg.Users["reader"]["allow_files"] = false
	s.mu.Unlock()
	for _, action := range []string{"files", "files_stream", "file_metadata"} {
		if w := browseRequest(t, s, action, Params{"dir": "", "file": "image.png"}, "reader", "browse-reader-password"); w.Code != http.StatusForbidden {
			t.Fatalf("allow_files=false bypass by %s: %d", action, w.Code)
		}
	}
}

type browseReadStep struct {
	entries []os.DirEntry
	err     error
}

type browseBatchReader struct {
	t     *testing.T
	steps []browseReadStep
	calls int
}

func (r *browseBatchReader) ReadDir(n int) ([]os.DirEntry, error) {
	r.t.Helper()
	if n != directoryBatchSize {
		r.t.Fatalf("unbounded/wrong directory batch size: %d", n)
	}
	r.calls++
	if len(r.steps) == 0 {
		return nil, io.EOF
	}
	step := r.steps[0]
	r.steps = r.steps[1:]
	return step.entries, step.err
}

type browseStreamWriter struct {
	*httptest.ResponseRecorder
	flushes, writes int
	deadlines       []time.Time
	onFlush         func(int)
	failWrite       int
	failFlush       int
}

func (w *browseStreamWriter) Write(data []byte) (int, error) {
	w.writes++
	if w.writes == w.failWrite {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(data)
}

func (w *browseStreamWriter) FlushError() error {
	w.flushes++
	if w.onFlush != nil {
		w.onFlush(w.flushes)
	}
	if w.flushes == w.failFlush {
		return io.ErrClosedPipe
	}
	w.ResponseRecorder.Flush()
	return nil
}

func (w *browseStreamWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

func TestBrowseStreamStopsOnCancelAndWriteFailure(t *testing.T) {
	s := mediaTestServer(t)
	coreWrite(t, s.root.Name(), "one.txt", "one")
	entries, err := os.ReadDir(s.root.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name                           string
		cancelAt, failWrite, failFlush int
	}{
		{"cancel after directory", 1, 0, 0},
		{"cancel after files", 2, 0, 0},
		{"write failure", 0, 2, 0},
		{"flush failure", 0, 0, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := httptest.NewRequest(http.MethodPost, "/api/files_stream", nil).WithContext(ctx)
			reader := &browseBatchReader{t: t, steps: []browseReadStep{{entries: entries}, {entries: entries}}}
			w := &browseStreamWriter{ResponseRecorder: httptest.NewRecorder(), failWrite: test.failWrite, failFlush: test.failFlush}
			w.onFlush = func(n int) {
				if n == test.cancelAt {
					cancel()
				}
			}
			s.writeDirectoryStream(&responseAudit{ResponseWriter: w}, r, ".", map[string]any{"path": ""}, reader)
			if reader.calls != 1 {
				t.Fatalf("continued enumeration after cancellation or write failure: %d", reader.calls)
			}
			for _, frame := range decodeBrowseFrames(t, w.Body.Bytes()) {
				if frame["type"] == "done" {
					t.Fatal("incomplete stream reported done")
				}
			}
			if len(w.deadlines) < 2 || !w.deadlines[len(w.deadlines)-1].IsZero() {
				t.Fatalf("write deadline was not reset: %v", w.deadlines)
			}
			for _, deadline := range w.deadlines[:len(w.deadlines)-1] {
				if deadline.IsZero() || time.Until(deadline) > directoryWriteIdle {
					t.Fatalf("invalid per-write deadline: %v", deadline)
				}
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader := &browseBatchReader{t: t}
	w := httptest.NewRecorder()
	s.writeDirectoryStream(w, httptest.NewRequest(http.MethodPost, "/api/files_stream", nil).WithContext(ctx), ".", nil, reader)
	if reader.calls != 0 || w.Body.Len() != 0 {
		t.Fatal("already-canceled request started enumeration")
	}
}

func TestBrowseStreamErrorsAndEmptyDirectory(t *testing.T) {
	s := mediaTestServer(t)
	empty := browseRequest(t, s, "files_stream", Params{"dir": ""}, "", "")
	frames := decodeBrowseFrames(t, empty.Body.Bytes())
	if len(frames) != 2 || frames[0]["type"] != "directory" || frames[1]["type"] != "done" || frames[1]["files_count"] != float64(0) {
		t.Fatalf("empty directory protocol: %v", frames)
	}
	coreWrite(t, s.root.Name(), "one.txt", "one")
	entries, err := os.ReadDir(s.root.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, initial := range []bool{true, false} {
		t.Run(fmt.Sprint("initial=", initial), func(t *testing.T) {
			steps := []browseReadStep{{err: fs.ErrPermission}}
			if !initial {
				steps = append([]browseReadStep{{entries: entries}}, steps...)
			}
			reader := &browseBatchReader{t: t, steps: steps}
			w := httptest.NewRecorder()
			s.writeDirectoryStream(w, httptest.NewRequest(http.MethodPost, "/api/files_stream", nil), ".", map[string]any{"path": ""}, reader)
			if initial {
				if w.Code != http.StatusForbidden || w.Flushed || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
					t.Fatalf("initial failure response: %d %s", w.Code, w.Body.String())
				}
				return
			}
			frames := decodeBrowseFrames(t, w.Body.Bytes())
			if w.Code != http.StatusOK || len(frames) != 3 || frames[2]["type"] != "error" || frames[2]["error"] != "Access denied" {
				t.Fatalf("midstream failure response: %d %v", w.Code, frames)
			}
		})
	}
}

func TestBrowseStreamSplitsLongURLRecordsByEncodedBytes(t *testing.T) {
	s := mediaTestServer(t)
	// Six legal shortcut files total under 400 KiB on disk. JSON HTML escaping
	// and the preserved url/url_path fields would exceed the client's 4 MiB
	// single-line buffer if all six records shared one event.
	remote := "https://example.test/video.mp4?value=" + strings.Repeat("&", 60<<10)
	for i := range 6 {
		coreWrite(t, s.root.Name(), fmt.Sprintf("movie-%d.url", i), "[InternetShortcut]\nURL="+remote+"\n")
	}
	w := browseRequest(t, s, "files_stream", Params{"dir": ""}, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("long shortcut stream failed: %d", w.Code)
	}
	for _, line := range bytes.Split(bytes.TrimSuffix(w.Body.Bytes(), []byte{'\n'}), []byte{'\n'}) {
		if len(line)+1 > directoryEventMaxBytes {
			t.Fatalf("event exceeded encoded byte limit: %d", len(line)+1)
		}
	}
	frames := decodeBrowseFrames(t, w.Body.Bytes())
	files := streamFiles(t, frames)
	if len(files) != 6 || frames[len(frames)-1]["type"] != "done" || frames[len(frames)-1]["files_count"] != float64(6) {
		t.Fatalf("split stream lost entries or completion: %d files", len(files))
	}
	batchCount, encodedFileBytes := 0, 0
	for _, frame := range frames {
		if frame["type"] == "files" {
			batchCount++
			encoded, err := json.Marshal(frame)
			if err != nil {
				t.Fatal(err)
			}
			encodedFileBytes += len(encoded)
		}
	}
	if batchCount < 2 || encodedFileBytes <= 4<<20 {
		t.Fatalf("fixture did not exercise the old single-line boundary: batches=%d bytes=%d", batchCount, encodedFileBytes)
	}
	legacy, err := s.DirData(httptest.NewRequest(http.MethodPost, "/api/files", nil), "")
	if err != nil {
		t.Fatal(err)
	}
	for name, expected := range legacy["files"].(map[string]any) {
		actual := files[name].(map[string]any)
		if actual["url"] != remote || actual["url_path"] != remote || actual["ext"] != "mp4" {
			t.Fatalf("long URL was shortened or reclassified for %q", name)
		}
		want, _ := json.Marshal(expected)
		got, _ := json.Marshal(actual)
		if !bytes.Equal(want, got) {
			t.Fatalf("legacy fields changed for %q", name)
		}
	}
}

func TestDirectoryEventBatchBoundsPreviewsAndSingleRecord(t *testing.T) {
	t.Run("preview events", func(t *testing.T) {
		const budget = 300
		var events [][]byte
		batch := directoryEventBatch{
			prefix: `{"type":"previews","previews":{`, suffix: "}}\n", maxBytes: budget,
			send: func(data []byte) error { events = append(events, bytes.Clone(data)); return nil },
		}
		want := map[string]any{}
		for i := range 6 {
			name := fmt.Sprintf("file-%d", i)
			url := "/folder/" + strings.Repeat("x", 100) + name + ".png"
			want[name] = url
			encoded, _ := json.Marshal(map[string]string{name: url})
			if err := batch.add(encoded[1 : len(encoded)-1]); err != nil {
				t.Fatal(err)
			}
		}
		if err := batch.flush(); err != nil {
			t.Fatal(err)
		}
		if len(events) < 2 {
			t.Fatal("preview mappings were not split by their encoded byte size")
		}
		got := map[string]any{}
		for _, data := range events {
			if len(data) > budget {
				t.Fatalf("preview event exceeded budget: %d", len(data))
			}
			frames := decodeBrowseFrames(t, data)
			if len(frames) != 1 || frames[0]["type"] != "previews" {
				t.Fatalf("invalid preview event: %s", data)
			}
			for key, value := range frames[0]["previews"].(map[string]any) {
				got[key] = value
			}
		}
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("preview mapping changed after splitting: %v", got)
		}
	})
	t.Run("single oversized record", func(t *testing.T) {
		var events [][]byte
		batch := directoryEventBatch{
			prefix: `{"type":"files","files":[`, suffix: "]}\n", maxBytes: 256,
			send: func(data []byte) error { events = append(events, bytes.Clone(data)); return nil },
		}
		if err := batch.add([]byte(`{"basename":"keep.txt"}`)); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(map[string]string{"basename": strings.Repeat("x", 256)})
		if err := batch.add(encoded); !errors.Is(err, errDirectoryEventTooLarge) {
			t.Fatalf("oversized record not rejected: %v", err)
		}
		if len(events) != 1 || len(events[0]) > 256 {
			t.Fatal("oversized record was emitted or preceding records were lost")
		}
		files := streamFiles(t, decodeBrowseFrames(t, events[0]))
		if len(files) != 1 || files["keep.txt"] == nil {
			t.Fatalf("valid preceding record changed: %v", files)
		}
	})
}

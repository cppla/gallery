package gallery

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCustomPreviewsKeepOrdinaryPrefixedEntriesVisible(t *testing.T) {
	s := mediaTestServer(t)
	root := s.root.Name()
	s.cfg.Options["files_exclude"] = `^(secret[.]txt|preview-filtered-cover[.]txt[.]png)$`
	for _, name := range []string{"normal.txt", "preview-report.txt", "filtered-cover.txt", "secret.txt"} {
		coreWrite(t, root, name, name)
	}
	for _, name := range []string{"preview-documents", "preview-album.png"} {
		if err := os.Mkdir(filepath.Join(root, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"preview-normal.txt.png", "preview-preview-report.txt.png", "preview-preview-album.png.png", "preview-secret.txt.png", "preview-filtered-cover.txt.png", "preview-missing.png"} {
		makeTestPNG(t, filepath.Join(root, name), 2, 1)
	}
	w := browseRequest(t, s, "files_stream", Params{"dir": ""}, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("stream: %d %s", w.Code, w.Body.String())
	}
	frames := decodeBrowseFrames(t, w.Body.Bytes())
	stream := streamFiles(t, frames)
	previews := map[string]any{}
	for _, frame := range frames {
		if frame["type"] == "previews" {
			for name, preview := range frame["previews"].(map[string]any) {
				previews[name] = preview
			}
		}
	}
	wantPreviews := map[string]any{"normal.txt": "/preview-normal.txt.png", "preview-report.txt": "/preview-preview-report.txt.png", "preview-album.png": "/preview-preview-album.png.png"}
	if !reflect.DeepEqual(previews, wantPreviews) {
		t.Errorf("stream custom previews: got %v, want %v", previews, wantPreviews)
	}
	w = browseRequest(t, s, "files", Params{"dir": ""}, "", "")
	var legacy map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &legacy) != nil {
		t.Fatalf("legacy: %d %s", w.Code, w.Body.String())
	}
	files := legacy["files"].(map[string]any)
	for _, name := range []string{"normal.txt", "preview-report.txt", "filtered-cover.txt", "preview-documents", "preview-album.png"} {
		if files[name] == nil || stream[name] == nil {
			t.Errorf("ordinary entry %q missing: legacy=%v stream=%v", name, files[name], stream[name])
		}
	}
	if len(files) != 5 || len(stream) != 5 {
		t.Fatalf("unexpected visible entries: legacy=%v stream=%v", files, stream)
	}
	for name, item := range files {
		metadata := item.(map[string]any)
		if metadata["custom_preview"] != wantPreviews[name] {
			t.Errorf("legacy custom preview %q: %v", name, metadata["custom_preview"])
		}
		delete(metadata, "custom_preview")
	}
	if !reflect.DeepEqual(files, stream) {
		t.Errorf("legacy and streamed entries differ: legacy=%v stream=%v", files, stream)
	}
	done := frames[len(frames)-1]
	for _, key := range []string{"files_count", "images_count", "dirsize"} {
		if done[key] != legacy[key] {
			t.Errorf("counter %s differs: %v != %v", key, done[key], legacy[key])
		}
	}
}

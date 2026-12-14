package gallery

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mediaTestServer(t *testing.T) *Server {
	t.Helper()
	c := DefaultConfig()
	c.Root = t.TempDir()
	c.StateDir = t.TempDir()
	c.Options["allow_symlinks"] = true
	c.Options["image_resize_dimensions"] = 64
	c.Options["image_resize_dimensions_retina"] = 96
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func makeTestPNG(t *testing.T, filename string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 100, 255})
		}
	}
	f, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestBrowseContractAndUnicode(t *testing.T) {
	s := mediaTestServer(t)
	root := s.root.Name()
	os.Mkdir(filepath.Join(root, "相册"), 0755)
	os.WriteFile(filepath.Join(root, "说明.txt"), []byte("你好"), 0644)
	os.WriteFile(filepath.Join(root, "index.php"), []byte("private"), 0644)
	os.Mkdir(filepath.Join(root, "_files"), 0755)
	makeTestPNG(t, filepath.Join(root, "照片.png"), 160, 80)
	r := httptest.NewRequest("POST", "/api/files", strings.NewReader(`{"dir":""}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%d: %s", w.Code, w.Body.String())
	}
	var d map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	files, ok := d["files"].(map[string]any)
	if !ok {
		t.Fatalf("files is not an object: %#v", d["files"])
	}
	if len(files) != 3 {
		t.Fatalf("unexpected entries: %#v", files)
	}
	if d["files_count"] != float64(2) || d["images_count"] != float64(1) {
		t.Fatalf("wrong counters: %#v", d)
	}
	img := files["照片.png"].(map[string]any)["image"].(map[string]any)
	if img["width"] != float64(160) || img["height"] != float64(80) {
		t.Fatalf("bad image metadata: %#v", img)
	}
	url := files["说明.txt"].(map[string]any)["url_path"].(string)
	w = httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
	if w.Code != 200 || w.Body.String() != "你好" {
		t.Fatalf("unicode direct URL: %d %s", w.Code, w.Body.String())
	}
}

func TestDirectoryMenuDepthAndSymlinkLoop(t *testing.T) {
	s := mediaTestServer(t)
	root := s.root.Name()
	os.MkdirAll(filepath.Join(root, "a", "sub", "deep"), 0755)
	os.Mkdir(filepath.Join(root, "b"), 0755)
	if err := os.Symlink("..", filepath.Join(root, "a", "loop")); err != nil {
		t.Fatal(err)
	}
	s.cfg.Options["menu_max_depth"] = 2
	d, err := s.DirsData(httptest.NewRequest("GET", "/", nil))
	if err != nil {
		t.Fatal(err)
	}
	arr := d.([]any)
	if len(arr) != 3 {
		t.Fatalf("expected a,a/sub,b, got %#v", arr)
	}
	for _, item := range arr {
		if strings.Contains(item.(map[string]any)["path"].(string), "loop") {
			t.Fatal("symlink loop included")
		}
	}
}

func TestFileRangeAndActiveContent(t *testing.T) {
	s := mediaTestServer(t)
	root := s.root.Name()
	os.WriteFile(filepath.Join(root, "video.mp4"), []byte("0123456789"), 0644)
	os.WriteFile(filepath.Join(root, "upload.html"), []byte("<script>alert(1)</script>"), 0644)
	r := httptest.NewRequest("GET", "/video.mp4", nil)
	r.Header.Set("Range", "bytes=2-5")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "2345" {
		t.Fatalf("range: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/upload.html", nil))
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("active content not isolated: %#v", w.Header())
	}
}

func TestFileSymlinkOutsideAndProtected(t *testing.T) {
	s := mediaTestServer(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0644)
	os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(s.root.Name(), "escape.txt"))
	os.Mkdir(filepath.Join(s.root.Name(), "_files"), 0755)
	os.WriteFile(filepath.Join(s.root.Name(), "_files", "secret.txt"), []byte("secret"), 0644)
	for _, target := range []string{"/api/file?file=../secret.txt", "/escape.txt", "/api/file?file=_files/secret.txt"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
		if w.Code < 400 || bytes.Contains(w.Body.Bytes(), []byte("\"secret\"")) {
			t.Fatalf("allowed protected path %s: %d", target, w.Code)
		}
	}
}

func TestLoadTextLimit(t *testing.T) {
	s := mediaTestServer(t)
	s.cfg.Options["max_text_bytes"] = 3
	os.WriteFile(filepath.Join(s.root.Name(), "note.txt"), []byte("hello"), 0644)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/load_text_file", strings.NewReader(`{"file":"note.txt"}`))
	r.Header.Set("Content-Type", "application/json")
	s.ServeHTTP(w, r)
	if w.Code != 413 {
		t.Fatalf("expected text size rejection, got %d %s", w.Code, w.Body.String())
	}
}

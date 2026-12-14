package gallery

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func orientationJPEG(t *testing.T, filename string, orientation uint16) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 160; x++ {
			img.Set(x, y, color.RGBA{200, uint8(x), uint8(y), 255})
		}
	}
	var raw bytes.Buffer
	jpeg.Encode(&raw, img, &jpeg.Options{Quality: 95})
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(tiff[18:20], orientation)
	app := append([]byte("Exif\x00\x00"), tiff...)
	var b bytes.Buffer
	b.Write(raw.Bytes()[:2])
	b.Write([]byte{0xff, 0xe1})
	binary.Write(&b, binary.BigEndian, uint16(len(app)+2))
	b.Write(app)
	b.Write(raw.Bytes()[2:])
	if err := os.WriteFile(filename, b.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestThumbnailOrientationCacheAndInvalidation(t *testing.T) {
	s := mediaTestServer(t)
	file := filepath.Join(s.root.Name(), "portrait.jpg")
	orientationJPEG(t, file, 6)
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/api/file?file=portrait.jpg&resize=64", nil))
		return w
	}
	w := get()
	if w.Code != 200 {
		t.Fatalf("thumbnail %d %s", w.Code, w.Body.String())
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 32 || cfg.Height != 64 {
		t.Fatalf("orientation not applied: %dx%d", cfg.Width, cfg.Height)
	}
	before := w.Header().Get("ETag")
	w2 := get()
	if w2.Code != 200 || !bytes.Equal(w.Body.Bytes(), w2.Body.Bytes()) {
		t.Fatal("cached thumbnail differs")
	}
	r := httptest.NewRequest("GET", "/api/file?file=portrait.jpg&resize=64", nil)
	r.Header.Set("If-None-Match", before)
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 304 {
		t.Fatalf("conditional request %d", w.Code)
	}
	orientationJPEG(t, file, 1)
	now := time.Now().Add(time.Second)
	os.Chtimes(file, now, now)
	w = get()
	if w.Header().Get("ETag") == before {
		t.Fatal("changed original did not invalidate cache")
	}
	cfg, _, _ = image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if cfg.Width != 64 || cfg.Height != 32 {
		t.Fatalf("stale orientation: %+v", cfg)
	}
}

func TestJPEGFilenameAliasesKeepPortraitOrientation(t *testing.T) {
	for _, name := range []string{"portrait.JFIF", "portrait.jpe"} {
		t.Run(name, func(t *testing.T) {
			s := mediaTestServer(t)
			file := filepath.Join(s.root.Name(), name)
			orientationJPEG(t, file, 6)
			st, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			oldETag := mediaETag(s.root.Name(), name, st, "resize/64/85/0/false/true")
			for _, url := range []string{"/api/file?file=" + name + "&resize=64", "/api/preview"} {
				w := httptest.NewRecorder()
				req := httptest.NewRequest("GET", url, nil)
				req.Header.Set("If-None-Match", oldETag)
				s.ServeHTTP(w, req)
				if w.Code != 200 {
					t.Fatalf("%s: expected a fresh thumbnail, got HTTP %d", url, w.Code)
				}
				width, height := previewDimensions(t, w.Body.Bytes())
				if width != 32 || height != 64 {
					t.Errorf("%s dimensions %dx%d, want 32x64", url, width, height)
				}
			}
			w := browseRequest(t, s, "file_metadata", Params{"file": name}, "", "")
			var metadata struct {
				Image struct{ Width, Height int }
				MIME  string
			}
			if err := json.Unmarshal(w.Body.Bytes(), &metadata); err != nil {
				t.Fatal(err)
			}
			if metadata.MIME != "image/jpeg" || metadata.Image.Width != 80 || metadata.Image.Height != 160 {
				t.Errorf("original JPEG metadata: %+v", metadata)
			}
		})
	}
}

func TestThumbnailRejectsUnlistedDimensionsAndPixelBomb(t *testing.T) {
	s := mediaTestServer(t)
	makeTestPNG(t, filepath.Join(s.root.Name(), "image.png"), 100, 100)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/api/file?file=image.png&resize=8192", nil))
	if w.Code != 400 {
		t.Fatalf("unlisted dimension: %d", w.Code)
	}
	s.cfg.Options["image_resize_max_pixels"] = 5000
	w = httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/api/file?file=image.png&resize=64", nil))
	if w.Code != 422 {
		t.Fatalf("pixel limit: %d %s", w.Code, w.Body.String())
	}
}

func TestViewerSizeHonorsResizeSettingsAndMemoryBudget(t *testing.T) {
	s := mediaTestServer(t)
	s.cfg.Options["image_resize_memory_limit"] = 12
	makeTestPNG(t, filepath.Join(s.root.Name(), "photo.png"), 900, 600)
	get := func(size string) int {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/api/file?file=photo.png&convert=1&resize="+size, nil))
		return w.Code
	}
	if status := get("2048"); status != 422 {
		t.Fatalf("large preview over the decoder budget returned %d", status)
	}
	if status := get("96"); status != 200 {
		t.Fatalf("smaller configured preview returned %d", status)
	}
	s.cfg.Options["image_resize_dimensions_viewer"] = 256
	if status := get("256"); status != 200 {
		t.Fatalf("custom viewer size returned %d", status)
	}
	if status := get("2048"); status != 400 {
		t.Fatalf("unlisted viewer size returned %d", status)
	}
}

func TestFolderPreviewAndEmptyFolder(t *testing.T) {
	s := mediaTestServer(t)
	os.Mkdir(filepath.Join(s.root.Name(), "album"), 0755)
	os.Mkdir(filepath.Join(s.root.Name(), "empty"), 0755)
	makeTestPNG(t, filepath.Join(s.root.Name(), "album", "cover.jpg"), 128, 64)
	for _, dir := range []string{"album", "empty"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/api/preview?dir="+dir, nil))
		if w.Code != 200 {
			t.Fatalf("folder preview %s: %d %s", dir, w.Code, w.Body.String())
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if dir == "empty" && (cfg.Width != 1 || cfg.Height != 1) {
			t.Fatalf("empty placeholder %+v", cfg)
		}
	}
}

func TestOrientedImageAllOrientations(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 2; x++ {
			src.SetRGBA(x, y, color.RGBA{uint8(y*2 + x), 0, 0, 255})
		}
	}
	want := map[int][]uint8{1: {0, 1, 2, 3, 4, 5}, 2: {1, 0, 3, 2, 5, 4}, 3: {5, 4, 3, 2, 1, 0}, 4: {4, 5, 2, 3, 0, 1}, 5: {0, 2, 4, 1, 3, 5}, 6: {4, 2, 0, 5, 3, 1}, 7: {5, 3, 1, 4, 2, 0}, 8: {1, 3, 5, 0, 2, 4}}
	for orientation, expected := range want {
		o := orientedImage{src, orientation}
		actual := []uint8{}
		for y := 0; y < o.Bounds().Dy(); y++ {
			for x := 0; x < o.Bounds().Dx(); x++ {
				v, _, _, _ := o.At(x, y).RGBA()
				actual = append(actual, uint8(v>>8))
			}
		}
		if !bytes.Equal(actual, expected) {
			t.Fatalf("orientation %d: %v != %v", orientation, actual, expected)
		}
	}
}

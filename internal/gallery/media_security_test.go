package gallery

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSecurityPNG16(t *testing.T, filename string, w, h int) []byte {
	t.Helper()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA64(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, encoded.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func securityThumbnail(s *Server, name, width string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/api/file?file="+name+"&resize="+width, nil))
	return w
}

func TestImageMemoryEnvironmentRejects16BitAndAllowsLargerBudget(t *testing.T) {
	cleanGalleryEnv(t)
	c := coreConfig(t)
	t.Setenv("GALLERY_ROOT", c.Root)
	t.Setenv("GALLERY_STATE_DIR", c.StateDir)
	t.Setenv("GALLERY_IMAGE_RESIZE_DIMENSIONS", "64")
	t.Setenv("GALLERY_IMAGE_RESIZE_DIMENSIONS_RETINA", "64")
	t.Setenv("GALLERY_IMAGE_RESIZE_CACHE", "false")
	// Any fallback tool invocation would be a bypass of the rejected budget.
	tool := filepath.Join(t.TempDir(), "unexpected-convert")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nprintf called > \"$0.called\"\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GALLERY_IMAGEMAGICK_PATH", tool)
	encoded := writeSecurityPNG16(t, filepath.Join(c.Root, "sixteen.png"), 1024, 256)
	decoded, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if rgba, ok := decoded.(*image.NRGBA64); !ok || len(rgba.Pix) != 2<<20 {
		t.Fatalf("fixture did not decode to a 2 MiB 16-bit buffer: %T", decoded)
	}
	for _, tc := range []struct {
		budget string
		status int
	}{{"1", 422}, {"4", 200}} {
		t.Run(tc.budget+"MiB", func(t *testing.T) {
			t.Setenv("GALLERY_IMAGE_RESIZE_MEMORY_LIMIT", tc.budget)
			cfg, err := LoadConfig("")
			if err != nil {
				t.Fatal(err)
			}
			s, err := NewServer(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			w := securityThumbnail(s, "sixteen.png", "64")
			if w.Code != tc.status {
				t.Fatalf("budget %s: status %d, body %q", tc.budget, w.Code, w.Body.Bytes())
			}
			if tc.status == 422 && !strings.Contains(w.Body.String(), "memory limit") {
				t.Fatalf("wrong failure: %s", w.Body.String())
			}
		})
	}
	if _, err := os.Stat(tool + ".called"); !os.IsNotExist(err) {
		t.Fatal("native memory rejection invoked the external decoder")
	}
	if files, _ := filepath.Glob(filepath.Join(c.StateDir, ".image-*")); len(files) != 0 {
		t.Fatalf("native image snapshots were not cleaned up: %v", files)
	}
}

func TestImageMemoryIncludesScalerAndSharpenBuffers(t *testing.T) {
	for _, tc := range []struct {
		name    string
		w, h    int
		sharpen bool
		status  int
	}{
		// Eight-byte decoded pixels fit in 1 MiB; CatmullRom scratch does not.
		{"scaler", 512, 128, false, 422},
		// This fixture fits without the extra RGBA sharpening destination.
		{"without-sharpen", 256, 133, false, 200},
		{"with-sharpen", 256, 133, true, 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mediaTestServer(t)
			s.cfg.Options["image_resize_memory_limit"] = 1
			s.cfg.Options["image_resize_dimensions"] = 128
			s.cfg.Options["image_resize_dimensions_retina"] = 128
			s.cfg.Options["image_resize_sharpen"] = tc.sharpen
			s.cfg.Options["image_resize_cache"] = false
			writeSecurityPNG16(t, filepath.Join(s.root.Name(), "sixteen.png"), tc.w, tc.h)
			w := securityThumbnail(s, "sixteen.png", "128")
			if w.Code != tc.status {
				t.Fatalf("status %d, expected %d: %s", w.Code, tc.status, w.Body.String())
			}
		})
	}
}

func TestImageMemoryKeepsEXIFOrientationWithinSmallBudget(t *testing.T) {
	for orientation := 1; orientation <= 8; orientation++ {
		s := mediaTestServer(t)
		s.cfg.Options["image_resize_memory_limit"] = 1
		s.cfg.Options["image_resize_cache"] = false
		orientationJPEG(t, filepath.Join(s.root.Name(), "rotated.jpg"), uint16(orientation))
		w := securityThumbnail(s, "rotated.jpg", "64")
		if w.Code != 200 {
			t.Fatalf("orientation %d: %d %s", orientation, w.Code, w.Body.String())
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
		wantW, wantH := 64, 32
		if orientation >= 5 {
			wantW, wantH = wantH, wantW
		}
		if err != nil || cfg.Width != wantW || cfg.Height != wantH {
			t.Fatalf("orientation %d: dimensions %+v, error %v", orientation, cfg, err)
		}
	}
}

func TestImageMemoryOverflowAndSnapshotBounds(t *testing.T) {
	s := mediaTestServer(t)
	r := httptest.NewRequest("GET", "/", nil)
	for _, budget := range []int64{-1, math.MaxInt64} {
		s.cfg.Options["image_resize_memory_limit"] = budget
		if err := s.validateNativeImageMemory(r, 2, 2, 1, 1); err == nil {
			t.Fatalf("invalid budget accepted: %d", budget)
		}
	}
	s.cfg.Options["image_resize_memory_limit"] = 256
	s.cfg.Options["image_resize_max_pixels"] = int64(math.MaxInt64)
	if err := s.validateNativeImageMemory(r, math.MaxInt, math.MaxInt, 64, 64); err == nil {
		t.Fatal("overflowing dimensions accepted")
	}
	s.cfg.Options["media_max_filesize"] = 4
	name := filepath.Join(s.root.Name(), "source.bin")
	if err := os.WriteFile(name, []byte("12345"), 0644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if snapshot, err := s.snapshotImage(r, f); err == nil {
		snapshot.Close()
		os.Remove(snapshot.Name())
		t.Fatal("snapshot exceeded configured media input limit")
	}
	if files, _ := filepath.Glob(filepath.Join(s.stateDir, ".image-*")); len(files) != 0 {
		t.Fatal("failed snapshot leaked a temporary file")
	}
}

func TestExternalRasterRejectsBudgetBeforeConversion(t *testing.T) {
	s := mediaTestServer(t)
	s.cfg.Options["image_resize_memory_limit"] = 1
	s.cfg.Options["image_resize_use_imagemagick"] = true
	s.cfg.Options["image_resize_cache"] = false
	tool := filepath.Join(t.TempDir(), "probe-convert")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$0.args\"\ncase \" $* \" in *' -ping '*) printf '1024 256';; *) printf conversion > \"$0.converted\"; exit 1;; esac\n"
	if err := os.WriteFile(tool, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	s.cfg.Options["imagemagick_path"] = tool
	writeSecurityPNG16(t, filepath.Join(s.root.Name(), "sixteen.png"), 1024, 256)
	w := securityThumbnail(s, "sixteen.png", "64")
	if w.Code != 422 || !strings.Contains(w.Body.String(), "memory limit") {
		t.Fatalf("external budget rejection: %d %s", w.Code, w.Body.String())
	}
	args, err := os.ReadFile(tool + ".args")
	if err != nil || !strings.Contains(string(args), "-limit\nmap\n0\n") {
		t.Fatalf("external mmap cache received another memory allowance: %s, %v", args, err)
	}
	if _, err := os.Stat(tool + ".converted"); !os.IsNotExist(err) {
		t.Fatal("conversion started after memory rejection")
	}
}

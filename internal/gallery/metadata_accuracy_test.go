package gallery

import (
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMetadataReportsActualPNGDepthAndChannels(t *testing.T) {
	for _, tc := range []struct {
		name           string
		image          image.Image
		bits, channels int
	}{
		{"gray16", image.NewGray16(image.Rect(0, 0, 2, 3)), 16, 1},
		{"gray8", image.NewGray(image.Rect(0, 0, 2, 3)), 8, 1},
		{"rgba16", image.NewNRGBA64(image.Rect(0, 0, 2, 3)), 16, 4},
		{"rgba8", image.NewNRGBA(image.Rect(0, 0, 2, 3)), 8, 4},
		{"indexed1", image.NewPaletted(image.Rect(0, 0, 2, 3), color.Palette{color.Black, color.White}), 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mediaTestServer(t)
			f, err := os.Create(filepath.Join(s.root.Name(), tc.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tc.image)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			for attempt := 0; attempt < 2; attempt++ {
				w := browseRequest(t, s, "file_metadata", Params{"file": tc.name + ".png"}, "", "")
				var result map[string]any
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
					t.Fatalf("metadata request: %d %s", w.Code, w.Body.String())
				}
				md, ok := result["image"].(map[string]any)
				if !ok {
					t.Fatalf("missing metadata: %s", w.Body.String())
				}
				if md["bits"] != float64(tc.bits) || md["width"] != float64(2) || md["height"] != float64(3) {
					t.Fatalf("incorrect sample depth or dimensions: %+v", md)
				}
				if tc.channels == 0 {
					if _, exists := md["channels"]; exists {
						t.Fatalf("indexed color must not invent a channel count: %+v", md)
					}
				} else if md["channels"] != float64(tc.channels) {
					t.Fatalf("incorrect channel count: %+v", md)
				}
			}
		})
	}
}

func TestMetadataReportsJPEGGrayChannels(t *testing.T) {
	s := mediaTestServer(t)
	f, err := os.Create(filepath.Join(s.root.Name(), "gray.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	err = jpeg.Encode(f, image.NewGray(image.Rect(0, 0, 2, 3)), nil)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	w := browseRequest(t, s, "file_metadata", Params{"file": "gray.jpg"}, "", "")
	var result map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatalf("metadata request: %d %s", w.Code, w.Body.String())
	}
	md, _ := result["image"].(map[string]any)
	if md["bits"] != float64(8) || md["channels"] != float64(1) {
		t.Fatalf("incorrect grayscale JPEG metadata: %+v", md)
	}
}

func TestMetadataOmitsUnestablishedCharacteristicsAndOldCache(t *testing.T) {
	s := mediaTestServer(t)
	name := "indexed.gif"
	f, err := os.Create(filepath.Join(s.root.Name(), name))
	if err != nil {
		t.Fatal(err)
	}
	err = gif.Encode(f, image.NewPaletted(image.Rect(0, 0, 2, 3), color.Palette{color.Black, color.White}), nil)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.root.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	oldKey := strings.Trim(mediaETag(s.root.Name(), name, st, "metadata-v1"), `"`)
	if oldKey == "" {
		t.Skip("platform does not cache media without a stable file version")
	}
	if err := s.cacheStore.write(filepath.Join(s.cacheDir, "metadata", oldKey+".json"), []byte(`{"width":2,"height":3,"bits":8,"channels":3}`)); err != nil {
		t.Fatal(err)
	}
	w := browseRequest(t, s, "file_metadata", Params{"file": name}, "", "")
	var result map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatalf("metadata request: %d %s", w.Code, w.Body.String())
	}
	md, _ := result["image"].(map[string]any)
	if md["width"] != float64(2) || md["height"] != float64(3) {
		t.Fatalf("lost supported dimensions: %+v", md)
	}
	for _, key := range []string{"bits", "channels"} {
		if _, exists := md[key]; exists {
			t.Fatalf("unestablished field %s was fabricated or reused from old cache: %+v", key, md)
		}
	}
}

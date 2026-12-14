package gallery

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func versionPNG(t *testing.T, width, height int, colour color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, colour)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return append(b.Bytes(), make([]byte, 4096-b.Len())...)
}

func TestMediaCacheTracksPreservedTimestampReplacements(t *testing.T) {
	for _, method := range []string{"rename", "in-place", "unzip"} {
		t.Run(method, func(t *testing.T) {
			s := mediaTestServer(t)
			name := "same.png"
			full := filepath.Join(s.root.Name(), name)
			old := versionPNG(t, 16, 8, color.RGBA{255, 0, 0, 255})
			current := versionPNG(t, 8, 16, color.RGBA{0, 0, 255, 255})
			stamp := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
			if err := os.WriteFile(full, old, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(full, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(full)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := mediaFileVersion(before); !ok {
				t.Skip("platform has no reusable file version metadata")
			}
			oldFile, err := os.Open(full)
			if err != nil {
				t.Fatal(err)
			}
			defer oldFile.Close()
			rawTarget := "/api/file?file=" + name
			thumbTarget := rawTarget + "&resize=64"
			original := cachedPermissionRequest(s, http.MethodGet, rawTarget, nil)
			preview := cachedPermissionRequest(s, http.MethodGet, thumbTarget, nil)
			if original.Code != 200 || preview.Code != 200 {
				t.Fatalf("warm: %d %d", original.Code, preview.Code)
			}
			imageBefore := cachedPermissionMetadata(t, s, name)["image"].(map[string]any)
			if imageBefore["width"] != float64(16) || imageBefore["height"] != float64(8) {
				t.Fatal(imageBefore)
			}
			imageCache := snapshotPermissionCache(t, s, "images")
			metadataCache := snapshotPermissionCache(t, s, "metadata")
			if w := cachedPermissionRequest(s, http.MethodGet, thumbTarget, map[string]string{"If-None-Match": preview.Header().Get("ETag")}); w.Code != 304 {
				t.Fatal(w.Code)
			}
			cachedPermissionMetadata(t, s, name)
			imageCache.unchanged(t)
			metadataCache.unchanged(t)
			switch method {
			case "rename":
				tmp := filepath.Join(s.root.Name(), "replacement.png")
				if err := os.WriteFile(tmp, current, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(tmp, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(tmp, full); err != nil {
					t.Fatal(err)
				}
			case "in-place":
				// Linux filesystems can stamp multiple writes within one clock
				// tick with the same ctime. This case specifically tests a
				// changed source ctime while size/mtime/inode stay unchanged.
				time.Sleep(20 * time.Millisecond)
				if err := os.WriteFile(full, current, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(full, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			case "unzip":
				var b bytes.Buffer
				z := zip.NewWriter(&b)
				h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: stamp}
				w, err := z.CreateHeader(h)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = w.Write(current); err != nil {
					t.Fatal(err)
				}
				if err = z.Close(); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(s.root.Name(), "replacement.zip"), b.Bytes(), 0600); err != nil {
					t.Fatal(err)
				}
				if err = s.extractArchive(httptest.NewRequest(http.MethodPost, "/api/unzip", nil), "replacement.zip", "."); err != nil {
					t.Fatal(err)
				}
			}
			after, err := os.Stat(full)
			if err != nil {
				t.Fatal(err)
			}
			if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
				t.Fatal("fixture did not preserve size and mtime")
			}
			if (method == "in-place") != os.SameFile(before, after) {
				t.Fatal("fixture identity did not match update method")
			}
			if sameMediaVersion(before, after) {
				t.Fatal("source version did not notice replacement/write")
			}
			for _, target := range []string{rawTarget, thumbTarget} {
				oldResponse := original
				if target == thumbTarget {
					oldResponse = preview
				}
				oldETag := oldResponse.Header().Get("ETag")
				w := cachedPermissionRequest(s, http.MethodGet, target, map[string]string{"If-None-Match": oldETag})
				if w.Code != 200 || w.Header().Get("ETag") == oldETag || w.Header().Get("ETag") == "" || bytes.Equal(w.Body.Bytes(), oldResponse.Body.Bytes()) {
					t.Fatalf("stale response %s: %d %s", target, w.Code, w.Header().Get("ETag"))
				}
				if target == rawTarget && !bytes.Equal(w.Body.Bytes(), current) {
					t.Fatal("original differs")
				}
				if target == thumbTarget {
					cfg, _, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
					if err != nil || cfg.Width != 8 || cfg.Height != 16 {
						t.Fatalf("stale thumbnail dimensions: %v %v", cfg, err)
					}
				}
				etag := w.Header().Get("ETag")
				if head := cachedPermissionRequest(s, http.MethodHead, target, map[string]string{"If-None-Match": oldETag}); head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("ETag") != etag {
					t.Fatal("HEAD did not expose new representation")
				}
				if next := cachedPermissionRequest(s, http.MethodGet, target, map[string]string{"If-None-Match": etag}); next.Code != 304 {
					t.Fatal("new ETag did not revalidate")
				}
				for _, date := range []string{stamp.Format(http.TimeFormat), time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)} {
					if dated := cachedPermissionRequest(s, http.MethodGet, target, map[string]string{"If-Modified-Since": date}); dated.Code != 200 || dated.Header().Get("Last-Modified") != "" || !bytes.Equal(dated.Body.Bytes(), w.Body.Bytes()) {
						t.Fatal("date-only validator reused stale data")
					}
				}
				if ranged := cachedPermissionRequest(s, http.MethodGet, target, map[string]string{"Range": "bytes=0-15", "If-Range": oldETag}); ranged.Code != 200 || !bytes.Equal(ranged.Body.Bytes(), w.Body.Bytes()) {
					t.Fatal("old If-Range did not return full new representation")
				}
				if ranged := cachedPermissionRequest(s, http.MethodGet, target, map[string]string{"Range": "bytes=0-15", "If-Range": etag}); ranged.Code != 206 || !bytes.Equal(ranged.Body.Bytes(), w.Body.Bytes()[:16]) {
					t.Fatal("current If-Range lost range support")
				}
			}
			imageAfter := cachedPermissionMetadata(t, s, name)["image"].(map[string]any)
			if imageAfter["width"] != float64(8) || imageAfter["height"] != float64(16) {
				t.Fatalf("stale metadata: %v", imageAfter)
			}
			if st, err := s.root.Stat(name); err != nil || mediaETag(s.root.Name(), name, st, "test") != mediaETag(s.root.Name(), name, after, "test") {
				t.Fatal("unchanged source has unstable version")
			}
		})
	}
}

type noVersionFileInfo struct {
	fs.FileInfo
	system any
}

func (info noVersionFileInfo) Sys() any { return info.system }

func TestMediaVersionUnsupportedDoesNotEmitReusableValidator(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(filename, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	unknown := noVersionFileInfo{FileInfo: info}
	if native := info.Sys(); native != nil {
		zero := noVersionFileInfo{FileInfo: info, system: reflect.New(reflect.TypeOf(native).Elem()).Interface()}
		if version, ok := mediaFileVersion(zero); ok || version != "" {
			t.Fatal("empty file identity accepted as reusable version")
		}
	}
	if version, ok := mediaFileVersion(unknown); ok || version != "" {
		t.Fatal("unknown platform metadata accepted")
	}
	etag := mediaETag("root", "source", unknown, "metadata-v1")
	if etag != "" {
		t.Fatal("unknown version got a reusable cache key")
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("If-None-Match", `"old-cache"`)
	r.Header.Set("If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
	w := httptest.NewRecorder()
	serveJPEG(w, r, bytes.NewReader([]byte("fresh generated fixture")), etag)
	if w.Code != 200 || w.Header().Get("ETag") != "" || w.Header().Get("Last-Modified") != "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unversioned response can be reused: %d %v", w.Code, w.Header())
	}
}

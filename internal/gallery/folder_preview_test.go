package gallery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type previewEntry struct {
	name      string
	directory bool
}

func (e previewEntry) Name() string { return e.name }
func (e previewEntry) IsDir() bool  { return e.directory }
func (e previewEntry) Type() fs.FileMode {
	if e.directory {
		return fs.ModeDir
	}
	return 0
}
func (e previewEntry) Info() (fs.FileInfo, error) {
	return nil, errors.New("Info should not be needed when selecting names")
}

type previewEntries struct {
	entries     []fs.DirEntry
	calls, read int
	limit       int
	err         error
}

func (d *previewEntries) ReadDir(n int) ([]fs.DirEntry, error) {
	d.calls++
	if d.limit > 0 && (n <= 0 || n > d.limit) {
		return nil, fmt.Errorf("unbounded directory read: %d", n)
	}
	if d.err != nil {
		return nil, d.err
	}
	if d.read == len(d.entries) {
		return nil, io.EOF
	}
	count := len(d.entries) - d.read
	if n > 0 && count > n {
		count = n
	}
	out := append([]fs.DirEntry(nil), d.entries[d.read:d.read+count]...)
	d.read += count
	return out, nil
}

func TestFolderPreviewSelectionStopsBeforeUnneededDirectoryReads(t *testing.T) {
	entries := make([]fs.DirEntry, 3*folderPreviewBatchSize)
	for i := range entries {
		entries[i] = previewEntry{name: fmt.Sprintf("entry-%d.txt", i)}
	}
	for _, preferred := range []bool{true, false} {
		t.Run(fmt.Sprint(preferred), func(t *testing.T) {
			directory := &previewEntries{entries: entries, limit: folderPreviewBatchSize}
			want := "cover.jpg"
			if !preferred {
				want = entries[folderPreviewBatchSize+5].Name()
			}
			selected, err := selectFolderPreview(context.Background(), directory, "cover.jpg", func(name string) *folderPreviewSource {
				if name == want {
					return &folderPreviewSource{name: name}
				}
				return nil
			})
			if err != nil || selected == nil || selected.name != want {
				t.Fatalf("selection: %+v %v", selected, err)
			}
			if preferred {
				if directory.calls != 0 {
					t.Fatal("preferred cover enumerated fallback entries")
				}
			} else if directory.calls != 2 || directory.read != 2*folderPreviewBatchSize {
				t.Fatalf("fallback did not stop after its batch: calls=%d read=%d", directory.calls, directory.read)
			}
		})
	}
}

func TestFolderPreviewSelectionPreservesOrderAndSkipsNonCandidates(t *testing.T) {
	directory := &previewEntries{entries: []fs.DirEntry{
		previewEntry{name: "cover.jpg"}, previewEntry{name: "directory.jpg", directory: true},
		previewEntry{name: "_files-hidden.jpg"}, previewEntry{name: "z-first.png"}, previewEntry{name: "a-second.png"},
	}, limit: folderPreviewBatchSize}
	var tried []string
	source, err := selectFolderPreview(context.Background(), directory, "cover.jpg", func(name string) *folderPreviewSource {
		tried = append(tried, name)
		if name == "z-first.png" {
			return &folderPreviewSource{name: name}
		}
		return nil
	})
	if err != nil || source == nil || source.name != "z-first.png" || !reflect.DeepEqual(tried, []string{"cover.jpg", "z-first.png"}) {
		t.Fatalf("selection changed directory order or retried excluded names: %+v %v %v", source, err, tried)
	}
}

func TestFolderPreviewSelectionEmptyErrorsAndCancellation(t *testing.T) {
	reject := func(string) *folderPreviewSource { return nil }
	t.Run("no candidates", func(t *testing.T) {
		directory := &previewEntries{entries: []fs.DirEntry{previewEntry{name: "notes.txt"}}, limit: folderPreviewBatchSize}
		source, err := selectFolderPreview(context.Background(), directory, "../outside.jpg", reject)
		if err != nil || source != nil || directory.calls != 2 {
			t.Fatalf("empty selection %+v %v calls=%d", source, err, directory.calls)
		}
	})
	t.Run("directory failure", func(t *testing.T) {
		directory := &previewEntries{err: fs.ErrPermission}
		if _, err := selectFolderPreview(context.Background(), directory, "", reject); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("lost directory error: %v", err)
		}
	})
	t.Run("already cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		directory := &previewEntries{}
		called := false
		source, err := selectFolderPreview(ctx, directory, "cover.jpg", func(string) *folderPreviewSource { called = true; return nil })
		if !errors.Is(err, context.Canceled) || source != nil || called || directory.calls != 0 {
			t.Fatalf("cancelled scan performed work: %+v %v %v %d", source, err, called, directory.calls)
		}
	})
	t.Run("cancel while checking candidate", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		directory := &previewEntries{entries: []fs.DirEntry{previewEntry{name: "cover.jpg"}}}
		source, err := selectFolderPreview(ctx, directory, "", func(name string) *folderPreviewSource { cancel(); return &folderPreviewSource{name: name} })
		if !errors.Is(err, context.Canceled) || source != nil || directory.calls != 1 {
			t.Fatalf("served candidate after cancellation: %+v %v", source, err)
		}
	})
}

func previewDimensions(t *testing.T, body []byte) (int, int) {
	t.Helper()
	info, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return info.Width, info.Height
}

func TestFolderPreviewPreferredAndFilters(t *testing.T) {
	for _, tc := range []struct {
		name, preferred, excluded string
		wantWidth, wantHeight     int
	}{
		{"preferred", "cover.jpg", "", 64, 32},
		{"excluded preferred", "cover.jpg", "^cover[.]jpg$", 32, 64},
		{"no eligible images", "cover.jpg", ".*", 1, 1},
		{"protected preferred", ".hidden.jpg", "^cover[.]jpg$", 32, 64},
		{"parent traversal preferred", "../outside.jpg", "^cover[.]jpg$", 32, 64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mediaTestServer(t)
			s.cfg.Options["folder_preview_default"] = tc.preferred
			s.cfg.Options["files_exclude"] = tc.excluded
			album := filepath.Join(s.root.Name(), "album")
			if err := os.Mkdir(album, 0755); err != nil {
				t.Fatal(err)
			}
			makeTestPNG(t, filepath.Join(album, "cover.jpg"), 128, 64)
			makeTestPNG(t, filepath.Join(album, "fallback.png"), 64, 128)
			makeTestPNG(t, filepath.Join(album, ".hidden.jpg"), 128, 64)
			makeTestPNG(t, filepath.Join(album, "_files-extra.jpg"), 128, 64)
			makeTestPNG(t, filepath.Join(s.root.Name(), "outside.jpg"), 128, 64)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/preview?dir=album", nil))
			if w.Code != 200 {
				t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
			}
			width, height := previewDimensions(t, w.Body.Bytes())
			if width != tc.wantWidth || height != tc.wantHeight {
				t.Fatalf("wrong candidate: %dx%d", width, height)
			}
		})
	}
}

func TestFolderPreviewSkipsEmptyAndOversizedSources(t *testing.T) {
	const limit = 32 << 10
	for _, tc := range []struct {
		name string
		size int64
	}{
		{"empty", 0},
		{"over limit", limit + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mediaTestServer(t)
			s.cfg.Options["media_max_filesize"] = limit
			cover := filepath.Join(s.root.Name(), "cover.jpg")
			makeTestPNG(t, cover, 128, 64)
			if err := os.Truncate(cover, tc.size); err != nil {
				t.Fatal(err)
			}
			makeTestPNG(t, filepath.Join(s.root.Name(), "portrait.png"), 64, 128)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/preview", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("expected the remaining photo as the cover, got HTTP %d: %s", w.Code, w.Body.String())
			}
			if width, height := previewDimensions(t, w.Body.Bytes()); width != 32 || height != 64 {
				t.Fatalf("expected portrait cover, got %dx%d", width, height)
			}
		})
	}
}

func TestFolderPreviewKeepsScopeAndDecoderErrors(t *testing.T) {
	t.Run("user root", func(t *testing.T) {
		c := coreConfig(t)
		c.Options["username"], c.Options["password"] = "admin", "preview-admin-password"
		c.Options["image_resize_dimensions"] = 64
		c.Users["viewer"] = map[string]any{"password": "preview-viewer-password", "root": "scope"}
		if err := os.Mkdir(filepath.Join(c.Root, "scope"), 0755); err != nil {
			t.Fatal(err)
		}
		makeTestPNG(t, filepath.Join(c.Root, "cover.jpg"), 128, 64)
		makeTestPNG(t, filepath.Join(c.Root, "scope", "cover.jpg"), 64, 128)
		f := newCoreFixture(t, c)
		f.login("viewer", "preview-viewer-password")
		status, body, _ := f.request(http.MethodGet, "/api/preview", nil, nil)
		if status != 200 {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		width, height := previewDimensions(t, body)
		if width != 32 || height != 64 {
			t.Fatalf("preview crossed user root: %dx%d", width, height)
		}
	})
	t.Run("corrupt preferred is still an error", func(t *testing.T) {
		s := mediaTestServer(t)
		if err := os.WriteFile(filepath.Join(s.root.Name(), "cover.jpg"), []byte("invalid image fixture"), 0644); err != nil {
			t.Fatal(err)
		}
		makeTestPNG(t, filepath.Join(s.root.Name(), "fallback.png"), 64, 128)
		direct := securityThumbnail(s, "cover.jpg", "64")
		if direct.Code != http.StatusUnprocessableEntity && direct.Code != http.StatusServiceUnavailable {
			t.Fatalf("corrupt fixture unexpectedly decoded: HTTP %d %s", direct.Code, direct.Body.String())
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/preview", nil))
		if w.Code != direct.Code || !bytes.Equal(w.Body.Bytes(), direct.Body.Bytes()) {
			t.Fatalf("decoder error was hidden by fallback: HTTP %d %s, direct HTTP %d %s", w.Code, w.Body.String(), direct.Code, direct.Body.String())
		}
	})
	t.Run("non-directory remains rejected", func(t *testing.T) {
		s := mediaTestServer(t)
		makeTestPNG(t, filepath.Join(s.root.Name(), "cover.jpg"), 128, 64)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/preview?dir=cover.jpg", nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("file treated as directory: HTTP %d", w.Code)
		}
	})
}

// This benchmark isolates candidate enumeration; filesystem authorization and
// thumbnail generation are deliberately excluded, so it is not an HTTP speedup
// claim. The baseline models the previous ReadDir(-1) plus names copy.
func BenchmarkFolderPreviewPreferredSelection(b *testing.B) {
	for _, count := range []int{10000, 100000} {
		entries := make([]fs.DirEntry, count)
		for i := range entries {
			entries[i] = previewEntry{name: fmt.Sprintf("entry-%d.txt", i)}
		}
		source := &folderPreviewSource{name: "cover.jpg"}
		match := func(name string) *folderPreviewSource {
			if name == "cover.jpg" {
				return source
			}
			return nil
		}
		for _, baseline := range []bool{true, false} {
			label := "batched"
			if baseline {
				label = "previous_full_read"
			}
			b.Run(fmt.Sprintf("%d/%s", count, label), func(b *testing.B) {
				b.ReportAllocs()
				read := 0
				for range b.N {
					directory := &previewEntries{entries: entries}
					var selected *folderPreviewSource
					if baseline {
						all, err := directory.ReadDir(-1)
						if err != nil {
							b.Fatal(err)
						}
						names := []string{"cover.jpg"}
						for _, entry := range all {
							if !entry.IsDir() {
								names = append(names, entry.Name())
							}
						}
						for _, name := range names {
							if selected = match(name); selected != nil {
								break
							}
						}
					} else {
						var err error
						selected, err = selectFolderPreview(context.Background(), directory, "cover.jpg", match)
						if err != nil {
							b.Fatal(err)
						}
					}
					if selected != source {
						b.Fatal("preferred cover not selected")
					}
					read += directory.read
				}
				b.ReportMetric(float64(read)/float64(b.N), "entries/op")
			})
		}
	}
}

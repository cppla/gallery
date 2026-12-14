package gallery

import (
	"bytes"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMediaCacheUnlimitedConfiguration(t *testing.T) {
	cleanGalleryEnv(t)
	if got := intValue(DefaultConfig().Options["cache_max_bytes"]); got != 0 {
		t.Fatalf("default cache capacity = %d, want unlimited", got)
	}
	for _, value := range []string{"0", "1073741824", "9223372036854775807"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("GALLERY_CACHE_MAX_BYTES", value)
			cfg, err := LoadConfig("")
			if err != nil || intValue(cfg.Options["cache_max_bytes"]) != intValue(value) {
				t.Fatalf("environment capacity: %v, %v", cfg.Options["cache_max_bytes"], err)
			}
		})
	}
	t.Setenv("GALLERY_CACHE_MAX_BYTES", "-1")
	if _, err := LoadConfig(""); err == nil {
		t.Fatal("negative environment capacity accepted")
	}
	cfg := coreConfig(t)
	cfg.Options["cache_max_bytes"] = int64(-1)
	if s, err := NewServer(cfg); err == nil {
		s.Close()
		t.Fatal("negative startup capacity became unlimited")
	}
}

func TestMediaCacheUnlimitedSparseCacheSurvivesNewState(t *testing.T) {
	cfg := coreConfig(t)
	var err error
	cfg.Root, err = filepath.EvalSymlinks(cfg.Root)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(cfg.Root, filepath.FromSlash(mediaCacheDirectory))
	if err := os.MkdirAll(filepath.Join(cacheDir, "images"), 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(cacheDir, "images", strings.Repeat("a", 64)+".jpg")
	file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	const size int64 = 2<<30 + 17
	marker := []byte("sparse-cache-marker")
	// Only two short markers consume storage; the large logical size tests the
	// former 1 GiB eviction boundary without allocating a multi-GiB fixture.
	if err = file.Truncate(size); err == nil {
		_, err = file.WriteAt(marker, 0)
	}
	if err == nil {
		_, err = file.WriteAt(marker, size-int64(len(marker)))
	}
	before, statErr := file.Stat()
	closeErr := file.Close()
	if err != nil || statErr != nil || closeErr != nil {
		t.Fatalf("sparse cache fixture: %v %v %v", err, statErr, closeErr)
	}
	legacy := filepath.Join(cfg.StateDir, "cache", "images", strings.Repeat("b", 64)+".jpg")
	coreWrite(t, cfg.StateDir, "cache/images/"+filepath.Base(legacy), "legacy cache is untouched")
	for attempt := range 2 {
		s, err := NewServer(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		if s.cacheDir != cacheDir {
			t.Fatalf("cache did not use the data mount: %s", s.cacheDir)
		}
		stats := s.cacheStore.stats()
		if !stats.Enabled || stats.MaxBytes != 0 || stats.Bytes != size+int64(attempt) || stats.Files != 1+attempt {
			t.Fatalf("unlimited cache after start %d: %+v", attempt, stats)
		}
		f, release, err := s.cacheStore.open(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, offset := range []int64{0, size - int64(len(marker))} {
			got := make([]byte, len(marker))
			if _, err := f.ReadAt(got, offset); err != nil || !bytes.Equal(got, marker) {
				t.Fatalf("cache marker at %d: %q %v", offset, got, err)
			}
		}
		release()
		if err := s.cacheStore.write(lifecycleName(s.cacheStore, 1, true), []byte("x")); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(name)
		if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || after.Size() != size {
			t.Fatalf("unlimited capacity evicted or replaced the large entry: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		cfg.StateDir = t.TempDir()
	}
	if b, err := os.ReadFile(legacy); err != nil || string(b) != "legacy cache is untouched" {
		t.Fatalf("startup changed legacy state cache: %q %v", b, err)
	}
}

func TestMediaCacheHTTPReuseSurvivesNewState(t *testing.T) {
	s := mediaTestServer(t)
	orientationJPEG(t, filepath.Join(s.root.Name(), "photo.jpg"), 6)
	target := "/api/file?file=photo.jpg&resize=64"
	warm := cachedPermissionRequest(s, http.MethodGet, target, nil)
	if warm.Code != http.StatusOK {
		t.Fatalf("thumbnail HTTP %d: %s", warm.Code, warm.Body.String())
	}
	cachedPermissionMetadata(t, s, "photo.jpg")
	thumbnail := snapshotPermissionCache(t, s, "images")
	metadata := snapshotPermissionCache(t, s, "metadata")
	cfg := s.cfg
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.StateDir = t.TempDir()
	next, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	got := cachedPermissionRequest(next, http.MethodGet, target, nil)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), warm.Body.Bytes()) || got.Header().Get("ETag") != warm.Header().Get("ETag") {
		t.Fatal("new state did not reuse the existing thumbnail response")
	}
	cachedPermissionMetadata(t, next, "photo.jpg")
	thumbnail.unchanged(t)
	metadata.unchanged(t)
	if files, err := os.ReadDir(cfg.StateDir); err != nil || len(files) != 0 {
		t.Fatalf("persistent cache leaked into the new state directory: %v %v", files, err)
	}
}

func TestMediaCachePersistentBoundariesAndUnrelatedFiles(t *testing.T) {
	for _, boundary := range []string{".cache", ".cache/gallery", ".cache/gallery/images", ".cache/gallery/metadata"} {
		for _, link := range []bool{false, true} {
			kind := "file"
			if link {
				kind = "symlink"
			}
			t.Run(boundary+"/"+kind, func(t *testing.T) {
				cfg := coreConfig(t)
				outside := t.TempDir()
				coreWrite(t, outside, "sentinel", "unchanged")
				target := filepath.Join(cfg.Root, filepath.FromSlash(boundary))
				if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
					t.Fatal(err)
				}
				var err error
				if link {
					err = os.Symlink(outside, target)
				} else {
					err = os.WriteFile(target, []byte("not a directory"), 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				if s, err := NewServer(cfg); err == nil {
					s.Close()
					t.Fatal("unsafe cache boundary accepted")
				}
				if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 || entries[0].Name() != "sentinel" {
					t.Fatalf("startup wrote outside its cache boundary: %v %v", entries, err)
				}
			})
		}
	}
	cfg := coreConfig(t)
	coreWrite(t, cfg.Root, ".cache/unrelated", "other application")
	coreWrite(t, cfg.Root, ".cache/gallery/images/original.jpg", "unrecognized file")
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.cacheStore.clear(false); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{".cache/unrelated": "other application", ".cache/gallery/images/original.jpg": "unrecognized file"} {
		if b, err := os.ReadFile(filepath.Join(cfg.Root, name)); err != nil || string(b) != want {
			t.Fatalf("unmanaged file changed: %s %q %v", name, b, err)
		}
	}
}

func TestMediaCacheUnlimitedStillBoundsAccounting(t *testing.T) {
	m := lifecycleCache(t, 0, time.Hour)
	name := lifecycleName(m, 1, true)
	m.mu.Lock()
	m.used = math.MaxInt64 - 1
	m.mu.Unlock()
	if err := m.write(name, []byte("too large")); !errors.Is(err, errMediaCacheUnavailable) {
		t.Fatalf("overflowing write accepted: %v", err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("overflowing write left a file: %v", err)
	}
	m.mu.Lock()
	m.used = 0
	m.maxFiles = 1
	m.mu.Unlock()
	if err := m.write(name, []byte("one")); err != nil {
		t.Fatal(err)
	}
	_, release, err := m.open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := m.write(lifecycleName(m, 2, true), []byte("two")); !errors.Is(err, errMediaCacheUnavailable) {
		t.Fatalf("unlimited bytes bypassed the bounded entry count: %v", err)
	}
}

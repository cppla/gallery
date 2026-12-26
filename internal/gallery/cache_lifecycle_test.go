package gallery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func lifecycleCache(t *testing.T, limit int64, age time.Duration) *mediaCacheStore {
	t.Helper()
	m, err := newMediaCacheStore(t.TempDir(), limit, age)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	return m
}

func lifecycleName(m *mediaCacheStore, n int, metadata bool) string {
	dir, suffix := "images", ".jpg"
	if metadata {
		dir, suffix = "metadata", ".json"
	}
	return filepath.Join(m.cacheDir, dir, fmt.Sprintf("%064x", n)+suffix)
}

func lifecycleDiskUsage(t *testing.T, m *mediaCacheStore) (int64, int) {
	t.Helper()
	var total int64
	count := 0
	for _, dir := range []string{"images", "metadata"} {
		entries, err := os.ReadDir(filepath.Join(m.cacheDir, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			info, err := e.Info()
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().IsRegular() {
				total += info.Size()
				count++
			}
		}
	}
	return total, count
}

func TestMediaCacheLifecycleReservesBytesAcrossReaders(t *testing.T) {
	m := lifecycleCache(t, 10, time.Hour)
	one, two := lifecycleName(m, 1, false), lifecycleName(m, 2, true)
	if err := m.write(one, []byte("123456")); err != nil {
		t.Fatal(err)
	}
	f, release, err := m.open(one)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := m.write(two, []byte("abcdef")); !errors.Is(err, errMediaCacheUnavailable) {
		t.Fatalf("pinned entry did not retain reservation: %v", err)
	}
	if err := m.write(two, []byte("01234567890")); !errors.Is(err, errMediaCacheUnavailable) {
		t.Fatalf("oversized cache entry accepted: %v", err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "123456" {
		t.Fatalf("active cache reader: %q %v", data, err)
	}
	if stats := m.stats(); stats.Bytes != 6 || stats.Files != 1 {
		t.Fatalf("reservation changed after rejected writes: %+v", stats)
	}
	release()
	release() // The response/error paths may both release their lease.
	if err := m.write(two, []byte("abcdef")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(one); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("oldest unpinned file retained: %v", err)
	}
	if got, err := m.read(two); err != nil || string(got) != "abcdef" {
		t.Fatalf("new cache: %q %v", got, err)
	}
	if bytes, files := lifecycleDiskUsage(t, m); bytes != 6 || files != 1 {
		t.Fatalf("unexpected disk usage: %d bytes, %d files", bytes, files)
	}
}

func TestMediaCacheLifecycleVideoPreviewsShareBudget(t *testing.T) {
	m := lifecycleCache(t, 10, time.Hour)
	still := lifecycleName(m, 1, false)
	clip := strings.TrimSuffix(still, ".jpg") + ".mp4"
	if err := m.write(still, []byte("jpeg")); err != nil {
		t.Fatal(err)
	}
	if err := m.write(clip, []byte("motion")); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	cache, err := newMediaCacheStore(m.cacheDir, 10, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	if stats := cache.stats(); !stats.ScanComplete || stats.Files != 2 || stats.Bytes != 10 {
		t.Fatalf("restart did not account for both previews: %+v", stats)
	}
	f, release, err := cache.open(clip)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := cache.write(lifecycleName(cache, 2, false), []byte("large")); !errors.Is(err, errMediaCacheUnavailable) {
		t.Fatalf("active clip lost its reservation: %v", err)
	}
	if data, err := os.ReadFile(still); err != nil || string(data) != "jpeg" {
		t.Fatalf("failed write evicted the still: %q %v", data, err)
	}
	if n, err := cache.clear(false); err != nil || n != 1 {
		t.Fatalf("clear while streaming: removed=%d err=%v", n, err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "motion" {
		t.Fatalf("active clip: %q %v", data, err)
	}
	release()
	if n, err := cache.clear(false); err != nil || n != 1 {
		t.Fatalf("clear after playback: removed=%d err=%v", n, err)
	}
	if stats := cache.stats(); stats.Bytes != 0 || stats.Files != 0 {
		t.Fatalf("cleanup accounting: %+v", stats)
	}
}

func TestMediaCacheLifecycleStartupExpirationAndScope(t *testing.T) {
	state := t.TempDir()
	write := func(name string) string {
		t.Helper()
		full := filepath.Join(state, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		return full
	}
	old := write("images/" + strings.Repeat("a", 64) + ".jpg")
	oldClip := write("images/" + strings.Repeat("a", 64) + ".mp4")
	stamp := time.Now().Add(-2 * time.Hour)
	for _, name := range []string{old, oldClip} {
		if err := os.Chtimes(name, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	temp := write("images/.preview-" + strings.Repeat("b", 64))
	legacyTemp := write("metadata/.preview-1234567890")
	fresh := write("metadata/" + strings.Repeat("c", 64) + ".json")
	keep := []string{
		write("runtime.json"), write("cache/zip/task.zip"), write("images/photo.jpg"),
		write("images/clip.mp4"), write("metadata/" + strings.Repeat("f", 64) + ".mp4"),
		write("images/" + strings.Repeat("z", 64) + ".mp4"), write("images/" + strings.Repeat("a", 64) + ".mov"),
		write("images/nested/" + strings.Repeat("d", 64) + ".jpg"), write("originals/photo.jpg"),
	}
	link := filepath.Join(state, "images", strings.Repeat("e", 64)+".jpg")
	if err := os.Symlink(keep[len(keep)-1], link); err != nil {
		t.Fatal(err)
	}
	m, err := newMediaCacheStore(state, 1024, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, name := range []string{old, oldClip, temp, legacyTemp} {
		if _, err := os.Stat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("stale managed file survived: %s %v", name, err)
		}
	}
	if stats := m.stats(); stats.Files != 1 || !stats.Enabled || !stats.ScanComplete || stats.LastCleanup.IsZero() {
		t.Fatalf("startup accounting: %+v", stats)
	}
	if removed, err := m.clear(true); err != nil || removed != 1 {
		t.Fatalf("dry cleanup: removed=%d err=%v", removed, err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("dry run removed cache: %v", err)
	}
	if removed, err := m.clear(false); err != nil || removed != 1 {
		t.Fatalf("cleanup: removed=%d err=%v", removed, err)
	}
	for _, name := range append(keep, link) {
		if _, err := os.Lstat(name); err != nil {
			t.Fatalf("cleanup touched non-cache file %s: %v", name, err)
		}
	}
	if stats := m.stats(); stats.Bytes != 0 || stats.Files != 0 {
		t.Fatalf("cleanup accounting: %+v", stats)
	}
}

func TestMediaCacheLifecycleZeroAgeDisablesAndRemovesInheritedCache(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int64
		age   time.Duration
	}{{"limited", 1024, 0}, {"unlimited", 0, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			first, err := newMediaCacheStore(state, 1024, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			name := lifecycleName(first, 1, false)
			if err := first.write(name, []byte("preview")); err != nil {
				t.Fatal(err)
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}
			m, err := newMediaCacheStore(state, tc.limit, tc.age)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			if m.enabled() || m.stats().Enabled {
				t.Fatal("zero age enabled persistent cache")
			}
			if err := m.write(name, []byte("preview")); !errors.Is(err, errMediaCacheUnavailable) {
				t.Fatalf("disabled cache accepted write: %v", err)
			}
			if bytes, files := lifecycleDiskUsage(t, m); bytes != 0 || files != 0 {
				t.Fatalf("inherited cache retained: %d bytes %d files", bytes, files)
			}
		})
	}
}

func TestMediaCacheLifecycleEvictsOldestAndLimitsFileCount(t *testing.T) {
	m := lifecycleCache(t, 1024, time.Hour)
	m.mu.Lock()
	m.maxFiles = 2
	m.mu.Unlock()
	one, two, three := lifecycleName(m, 1, false), lifecycleName(m, 2, false), lifecycleName(m, 3, false)
	for _, name := range []string{one, two} {
		if err := m.write(name, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	m.mu.Lock()
	m.entries["images/"+filepath.Base(one)].modified = time.Now().Add(-time.Minute)
	m.mu.Unlock()
	if err := m.write(three, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(one); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("oldest file not evicted: %v", err)
	}
	if stats := m.stats(); stats.Files != 2 || stats.Bytes != 2 {
		t.Fatalf("file cap: %+v", stats)
	}
}

func TestMediaCacheLifecycleExpiresAfterActiveResponseEnds(t *testing.T) {
	m := lifecycleCache(t, 128, time.Hour)
	name := lifecycleName(m, 1, false)
	if err := m.write(name, []byte("preview")); err != nil {
		t.Fatal(err)
	}
	_, release, err := m.open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	m.mu.Lock()
	m.maintainLocked(time.Now().Add(2 * time.Hour))
	m.mu.Unlock()
	if stats := m.stats(); stats.Files != 1 || stats.Bytes != 7 {
		t.Fatalf("expiration refunded an active cache response: %+v", stats)
	}
	release()
	m.mu.Lock()
	m.maintainLocked(time.Now().Add(2 * time.Hour))
	m.mu.Unlock()
	if stats := m.stats(); stats.Files != 0 || stats.Bytes != 0 {
		t.Fatalf("expired cache survived release: %+v", stats)
	}
}

func TestMediaCacheLifecycleManualClearSkipsActiveReaders(t *testing.T) {
	m := lifecycleCache(t, 128, time.Hour)
	name := lifecycleName(m, 1, false)
	if err := m.write(name, []byte("preview")); err != nil {
		t.Fatal(err)
	}
	f, release, err := m.open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if n, err := m.clear(false); n != 0 || err != nil {
		t.Fatalf("clear removed active reader: count=%d err=%v", n, err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "preview" {
		t.Fatalf("active cache: %q %v", data, err)
	}
	release()
	if n, err := m.clear(false); n != 1 || err != nil {
		t.Fatalf("clear after release: count=%d err=%v", n, err)
	}
}

func TestMediaCacheLifecycleConcurrentWritersRemainWithinBudget(t *testing.T) {
	m := lifecycleCache(t, 128, time.Hour)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := lifecycleName(m, i, i%2 == 0)
			data := bytes.Repeat([]byte{byte(i)}, 16)
			if err := m.write(name, data); err != nil {
				t.Error(err)
				return
			}
			if stats := m.stats(); stats.Bytes > 128 || stats.Files > 8 {
				t.Errorf("over budget: %+v", stats)
			}
		}()
	}
	wg.Wait()
	bytes, files := lifecycleDiskUsage(t, m)
	if stats := m.stats(); stats.Bytes != bytes || stats.Files != files || bytes > 128 {
		t.Fatalf("disk/accounting diverged: %+v disk=%d/%d", stats, bytes, files)
	}
}

func TestMediaCacheLifecycleBoundedScanFailsClosedAndCanClear(t *testing.T) {
	m := lifecycleCache(t, 1024, time.Hour)
	for i := range 4 {
		if err := os.WriteFile(lifecycleName(m, i, false), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m.mu.Lock()
	m.maxFiles = 2
	err := m.scanLocked()
	m.mu.Unlock()
	if err == nil || m.enabled() || m.stats().ScanComplete || m.stats().Files > 2 {
		t.Fatalf("unbounded scan or failed-open result: %+v %v", m.stats(), err)
	}
	if err := m.write(lifecycleName(m, 9, false), []byte("x")); !errors.Is(err, errMediaCacheUnavailable) {
		t.Fatalf("incomplete accounting allowed write: %v", err)
	}
	if n, err := m.clear(false); n != 2 || err == nil {
		t.Fatalf("partial cleanup should report incomplete scan: n=%d err=%v", n, err)
	}
	if n, err := m.clear(false); n != 2 || err != nil {
		t.Fatalf("remaining bounded cleanup: n=%d err=%v", n, err)
	}
	if stats := m.stats(); !stats.ScanComplete || stats.Bytes != 0 || stats.Files != 0 {
		t.Fatalf("cleanup recovery: %+v", stats)
	}
}

func TestMediaCacheLifecycleRejectsOutsidePathsAndSymlinkDirectories(t *testing.T) {
	m := lifecycleCache(t, 128, time.Hour)
	for _, name := range []string{filepath.Join(m.cacheDir, "runtime.json"), filepath.Join(m.cacheDir, "cache/zip/archive.zip"), filepath.Join(m.cacheDir, "../escape.jpg")} {
		if err := m.write(name, []byte("x")); !errors.Is(err, errMediaCacheUnavailable) {
			t.Fatalf("unmanaged path accepted: %s %v", name, err)
		}
	}
	state := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(state, "images")); err != nil {
		t.Fatal(err)
	}
	if other, err := newMediaCacheStore(state, 1024, time.Hour); err == nil {
		other.Close()
		t.Fatal("symlinked cache directory accepted")
	}
}

func TestMediaCacheLifecycleHitDoesNotRescanAndReusesAfterRestart(t *testing.T) {
	m := lifecycleCache(t, 128, time.Hour)
	name := lifecycleName(m, 1, true)
	if err := m.write(name, []byte("preview")); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	// Newly injected private files are intentionally not enumerated on a hit.
	if err := os.WriteFile(lifecycleName(m, 2, true), []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := m.read(name); err != nil || string(data) != "preview" {
		t.Fatalf("cache hit failed: %q %v", data, err)
	}
	if stats := m.stats(); stats.Files != 1 || stats.Bytes != 7 {
		t.Fatalf("cache hit rescanned private directory: %+v", stats)
	}
	if err := m.write(name, []byte("replacement")); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(name)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() {
		t.Fatal("repeated cache write replaced existing entry")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := newMediaCacheStore(m.cacheDir, 128, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if data, err := reopened.read(name); err != nil || string(data) != "preview" {
		t.Fatalf("restart did not reuse cache: %q %v", data, err)
	}
	if stats := reopened.stats(); stats.Bytes != 15 || stats.Files != 2 {
		t.Fatalf("restart did not rebuild accounting: %+v", stats)
	}
}

func TestMediaCacheLifecycleStatsRequiresDeploymentAdministrator(t *testing.T) {
	c := coreConfig(t)
	c.Options["username"] = "admin"
	c.Options["password"] = "test-admin-password"
	c.Options["allow_settings"] = false
	c.Options["cache_max_bytes"] = int64(128)
	c.Options["cache_max_age_hours"] = int64(48)
	c.Users["member"] = map[string]any{"password": "test-member-password", "allow_all": true, "allow_settings": true, "cache_max_bytes": 1 << 30}
	f := newCoreFixture(t, c)
	if status, _, _ := f.request("GET", "/api/cache_stats", nil, nil); status != 401 && status != 403 {
		t.Fatalf("anonymous cache stats returned %d", status)
	}
	f.login("member", "test-member-password")
	if status, _, _ := f.request("GET", "/api/cache_stats", nil, nil); status != 403 {
		t.Fatalf("member cache stats returned %d", status)
	}
	f.login("admin", "test-admin-password")
	if err := f.app.cacheStore.write(lifecycleName(f.app.cacheStore, 1, false), []byte("preview")); err != nil {
		t.Fatal(err)
	}
	status, body, _ := f.request("GET", "/api/cache_stats", nil, nil)
	var stats mediaCacheStats
	if status != 200 || json.Unmarshal(body, &stats) != nil || stats.Bytes != 7 || stats.Files != 1 || stats.MaxBytes != 128 || stats.MaxAgeHours != 48 || !stats.Enabled {
		t.Fatalf("deployment cache stats: %d %s", status, body)
	}
}

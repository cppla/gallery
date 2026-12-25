package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func cachedPermissionRequest(s *Server, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	for key, value := range headers {
		r.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func cachedPermissionMetadata(t *testing.T, s *Server, name string) map[string]any {
	t.Helper()
	body, err := json.Marshal(Params{"file": name})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/file_metadata", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var result map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatalf("metadata HTTP %d: %s", w.Code, w.Body.String())
	}
	return result
}

func revokeSourceRead(t *testing.T, name string) {
	t.Helper()
	t.Cleanup(func() { _ = os.Chmod(name, 0600) })
	if err := os.Chmod(name, 0000); err != nil {
		t.Skipf("filesystem cannot simulate source read revocation: %v", err)
	}
	f, err := os.Open(name)
	if err == nil {
		f.Close()
		t.Skip("chmod cannot deny this test process source reads (for example, root or an overriding ACL)")
	}
	if !os.IsPermission(err) {
		t.Fatalf("source must fail specifically for read permission: %v", err)
	}
}

func restoreSourceRead(t *testing.T, name string) {
	t.Helper()
	// Linux can give both chmod calls the same ctime as file creation.
	// Cross a clock tick before expecting a new source version.
	time.Sleep(20 * time.Millisecond)
	if err := os.Chmod(name, 0600); err != nil {
		t.Fatal(err)
	}
}

type permissionCacheSnapshot struct {
	name string
	info os.FileInfo
	data []byte
}

func snapshotPermissionCache(t *testing.T, s *Server, kind string) permissionCacheSnapshot {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(s.cacheDir, kind, "*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected exactly one %s cache file: %v %v", kind, files, err)
	}
	name := files[0]
	// A stable old timestamp within the cache lifetime makes regeneration
	// distinguishable from reuse, even with coarse filesystem timestamps.
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}
	// This fixture changes the private cache behind the manager's back; rebuild
	// its accounting just as a process restart would before checking reuse.
	s.cacheStore.mu.Lock()
	err = s.cacheStore.scanLocked()
	s.cacheStore.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return permissionCacheSnapshot{name, info, data}
}

func (snapshot permissionCacheSnapshot) unchanged(t *testing.T) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(filepath.Dir(snapshot.name), "*"))
	if err != nil || len(files) != 1 || files[0] != snapshot.name {
		t.Fatalf("denied read created another cache entry: %v %v", files, err)
	}
	info, err := os.Stat(snapshot.name)
	if err != nil || !os.SameFile(snapshot.info, info) || !snapshot.info.ModTime().Equal(info.ModTime()) {
		t.Fatalf("cache entry was rewritten: %v %v", info, err)
	}
	data, err := os.ReadFile(snapshot.name)
	if err != nil || !bytes.Equal(snapshot.data, data) {
		t.Fatalf("cache content changed: %v", err)
	}
}

func TestCachedThumbnailRequiresCurrentSourceReadPermission(t *testing.T) {
	s := mediaTestServer(t)
	name := filepath.Join(s.root.Name(), "private.jpg")
	orientationJPEG(t, name, 6)
	target := "/api/file?file=private.jpg&resize=64"
	warm := cachedPermissionRequest(s, http.MethodGet, target, nil)
	if warm.Code != http.StatusOK {
		t.Fatalf("initial thumbnail HTTP %d: %s", warm.Code, warm.Body.String())
	}
	cache := snapshotPermissionCache(t, s, "images")
	normal := cachedPermissionRequest(s, http.MethodGet, target, nil)
	if normal.Code != http.StatusOK || !bytes.Equal(warm.Body.Bytes(), normal.Body.Bytes()) {
		t.Fatal("normal cache hit did not preserve the thumbnail")
	}
	etag := normal.Header().Get("ETag")
	modified := time.Now().UTC().Format(http.TimeFormat)
	if etag == "" || normal.Header().Get("Last-Modified") != "" {
		t.Fatal("expected only an ETag validator")
	}
	if w := cachedPermissionRequest(s, http.MethodGet, target, map[string]string{"If-None-Match": etag}); w.Code != http.StatusNotModified {
		t.Fatalf("readable conditional thumbnail HTTP %d", w.Code)
	}
	revokeSourceRead(t, name)
	if w := cachedPermissionRequest(s, http.MethodGet, "/api/file?file=private.jpg", nil); w.Code != http.StatusForbidden {
		t.Fatalf("source permission fixture HTTP %d", w.Code)
	}
	for _, tc := range []struct {
		name, method string
		headers      map[string]string
	}{
		{"body", http.MethodGet, nil},
		{"etag", http.MethodGet, map[string]string{"If-None-Match": etag}},
		{"modified", http.MethodGet, map[string]string{"If-Modified-Since": modified}},
		{"head", http.MethodHead, map[string]string{"If-None-Match": etag}},
		{"range", http.MethodGet, map[string]string{"Range": "bytes=0-15", "If-Range": etag}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := cachedPermissionRequest(s, tc.method, target, tc.headers)
			if w.Code != http.StatusForbidden || w.Header().Get("ETag") != "" {
				t.Fatalf("revoked source served cached response: HTTP %d, ETag %q", w.Code, w.Header().Get("ETag"))
			}
		})
	}
	if w := cachedPermissionRequest(s, http.MethodGet, "/api/file?file=private.jpg&resize=96", nil); w.Code != http.StatusForbidden {
		t.Fatalf("revoked source generated another preview: HTTP %d", w.Code)
	}
	cache.unchanged(t)
	restoreSourceRead(t, name)
	if w := cachedPermissionRequest(s, http.MethodGet, target, map[string]string{"If-None-Match": etag}); w.Code != http.StatusOK || w.Header().Get("ETag") == etag {
		t.Fatalf("restored permissions must refresh the source version: HTTP %d", w.Code)
	}
	w := cachedPermissionRequest(s, http.MethodGet, target, nil)
	if w.Code != http.StatusOK || !bytes.Equal(warm.Body.Bytes(), w.Body.Bytes()) {
		t.Fatal("restored source thumbnail content differs")
	}
	if cached := cachedPermissionRequest(s, http.MethodGet, target, map[string]string{"If-None-Match": w.Header().Get("ETag")}); cached.Code != http.StatusNotModified {
		t.Fatalf("unchanged restored source did not reuse cache: HTTP %d", cached.Code)
	}
}

func TestCachedMetadataRequiresCurrentSourceReadPermission(t *testing.T) {
	s := mediaTestServer(t)
	name := filepath.Join(s.root.Name(), "private.jpg")
	orientationJPEG(t, name, 6)
	warm := cachedPermissionMetadata(t, s, "private.jpg")
	image, ok := warm["image"].(map[string]any)
	if !ok || image["exif"] == nil {
		t.Fatal("fixture did not produce cached EXIF")
	}
	cache := snapshotPermissionCache(t, s, "metadata")
	warmJSON, _ := json.Marshal(warm)
	if data, _ := json.Marshal(cachedPermissionMetadata(t, s, "private.jpg")); !bytes.Equal(data, warmJSON) {
		t.Fatal("normal metadata cache hit differs")
	}
	revokeSourceRead(t, name)
	if metadata := cachedPermissionMetadata(t, s, "private.jpg"); metadata["image"] != nil || metadata["panorama_resized"] != nil {
		t.Fatalf("revoked source exposed cached metadata: %v", metadata)
	}
	uncached := filepath.Join(s.root.Name(), "uncached.jpg")
	orientationJPEG(t, uncached, 6)
	revokeSourceRead(t, uncached)
	if metadata := cachedPermissionMetadata(t, s, "uncached.jpg"); metadata["image"] != nil {
		t.Fatalf("revoked source produced fresh image metadata: %v", metadata)
	}
	cache.unchanged(t)
	restoreSourceRead(t, name)
	restored := cachedPermissionMetadata(t, s, "private.jpg")
	initialVersion, _ := warm["image_version"].(string)
	restoredVersion, _ := restored["image_version"].(string)
	if initialVersion == "" || restoredVersion == "" || initialVersion == restoredVersion {
		t.Fatal("restoring permissions must change the photo version")
	}
	delete(warm, "image_version")
	delete(restored, "image_version")
	if !reflect.DeepEqual(restored, warm) {
		t.Fatal("restoring permissions changed the photo details")
	}
	refreshed, _ := filepath.Glob(filepath.Join(s.cacheDir, "metadata", "*"))
	if len(refreshed) != 2 {
		t.Fatalf("restored source should have a fresh versioned metadata cache: %v", refreshed)
	}
}

func TestCachedMediaRejectsSourceReplacedAfterStat(t *testing.T) {
	s := mediaTestServer(t)
	name := filepath.Join(s.root.Name(), "private.jpg")
	orientationJPEG(t, name, 6)
	warm := cachedPermissionRequest(s, http.MethodGet, "/api/file?file=private.jpg&resize=64", nil)
	if warm.Code != http.StatusOK {
		t.Fatalf("initial thumbnail HTTP %d", warm.Code)
	}
	_ = cachedPermissionMetadata(t, s, "private.jpg")
	before, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(s.root.Name(), "replacement.jpg")
	if err := os.WriteFile(replacement, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, name); err != nil {
		t.Fatal(err)
	}
	// Pass the caller's pre-replacement stat result. Size and mtime match;
	// the source descriptor must still detect that its file identity changed.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	s.serveThumbnail(w, r, "private.jpg", before, "resize", Params{"resize": "64"})
	if w.Code != http.StatusConflict {
		t.Fatalf("cache accepted stale caller identity: HTTP %d", w.Code)
	}
	if metadata := s.imageMetadata(r, "private.jpg", before); metadata != nil {
		t.Fatalf("metadata cache accepted stale caller identity: %v", metadata)
	}
}

func TestCachedThumbnailReleasesSourceBeforeResponse(t *testing.T) {
	s := mediaTestServer(t)
	name := filepath.Join(s.root.Name(), "private.jpg")
	orientationJPEG(t, name, 6)
	target := "/api/file?file=private.jpg&resize=64"
	if w := cachedPermissionRequest(s, http.MethodGet, target, nil); w.Code != http.StatusOK {
		t.Fatalf("initial thumbnail HTTP %d", w.Code)
	}
	source, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	s.media = newMediaScheduler(1, 1, 100*time.Millisecond)
	release, err := s.acquireMedia(context.Background(), "occupied")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	w := &blockedMediaResponse{ResponseRecorder: httptest.NewRecorder(), started: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		close(done)
	}()
	defer func() { close(w.resume); <-done }()
	select {
	case <-w.started:
	case <-time.After(3 * time.Second):
		t.Fatal("cached response did not start while decoder was occupied")
	}
	if w.Code != http.StatusOK {
		t.Fatalf("cache hit waited for a decoder lease: HTTP %d", w.Code)
	}
	// Linux and macOS expose open descriptors here. Inspect the descriptor's
	// file identity while the response writer is deliberately blocked.
	fdDir := "/dev/fd"
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		t.Skipf("descriptor inspection unavailable: %v", err)
	}
	for _, entry := range entries {
		info, err := os.Stat(filepath.Join(fdDir, entry.Name()))
		if err == nil && os.SameFile(source, info) {
			t.Fatal("slow cached response retained the source descriptor")
		}
	}
}

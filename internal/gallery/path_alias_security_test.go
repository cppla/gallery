package gallery

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func aliasFixture(t *testing.T, options map[string]any) *coreFixture {
	t.Helper()
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "alias-admin-password"
	user := map[string]any{"password": "alias-reader-password"}
	for name, value := range options {
		user[name] = value
	}
	cfg.Users["reader"] = user
	return newCoreFixture(t, cfg)
}

func aliasRead(t *testing.T, f *coreFixture, name string) (int, string) {
	t.Helper()
	r, _ := http.NewRequest("GET", f.server.URL+"/api/file?file="+url.QueryEscape(name), nil)
	r.SetBasicAuth("reader", "alias-reader-password")
	response, err := f.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func TestFilesystemAliasesRespectFiltersAndProtectedNames(t *testing.T) {
	f := aliasFixture(t, map[string]any{
		"files_exclude": `^(secret[.]txt|secret-link|café[.]txt)$`,
		"dirs_exclude":  `^(private|private-link)(?:/|$)`,
	})
	for _, name := range []string{"secret.txt", "private/value.txt", "public/value.txt", "café.txt", "_files/value.txt", "_filesconfig.php"} {
		coreWrite(t, f.cfg.Root, name, "protected-fixture")
	}
	if err := os.Symlink("public/value.txt", filepath.Join(f.cfg.Root, "secret-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("public", filepath.Join(f.cfg.Root, "private-link")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"secret.txt", "SECRET.TXT", "private/value.txt", "PRIVATE/value.txt", "café.txt", "cafe\u0301.txt", "secret-link", "SECRET-LINK", "private-link/value.txt", "PRIVATE-LINK/value.txt", "_files/value.txt", "_fileſ/value.txt", "_filesconfig.php", "_fileſconfig.php"} {
		t.Run(name, func(t *testing.T) {
			if status, body := aliasRead(t, f, name); status < 400 || strings.Contains(body, "protected-fixture") {
				t.Fatalf("filtered alias readable: %d %s", status, body)
			}
		})
	}
	if status, body := aliasRead(t, f, "public/value.txt"); status != 200 || body != "protected-fixture" {
		t.Fatalf("allowed file changed: %d %s", status, body)
	}
}

func aliasUpload(t *testing.T, f *coreFixture, filename, relative string) int {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if relative != "" {
		if err := writer.WriteField("relativePath", relative); err != nil {
			t.Fatal(err)
		}
	}
	file, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(file, "uploaded-fixture")
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	r, _ := http.NewRequest("POST", f.server.URL+"/api/upload", &body)
	r.SetBasicAuth("reader", "alias-reader-password")
	r.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := f.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	return response.StatusCode
}

func TestFilesystemAliasesRejectFutureTargetsUnderDeniedAncestor(t *testing.T) {
	f := aliasFixture(t, map[string]any{"allow_all": true, "dirs_exclude": `^private(?:/|$)`})
	coreWrite(t, f.cfg.Root, "private/original.txt", "original")
	if _, err := os.Stat(filepath.Join(f.cfg.Root, "PRIVATE")); err != nil {
		t.Skip("case-sensitive filesystem: different-case paths are separate, covered below")
	}
	coreWrite(t, f.cfg.Root, "source.txt", "source")
	f.login("reader", "alias-reader-password")
	for _, action := range []string{"copy", "move"} {
		if status, body := f.post(action, map[string]any{"items": operationItems("source.txt", false), "dir": "PRIVATE"}); status < 400 {
			t.Fatalf("%s into denied ancestor: %d %s", action, status, body)
		}
	}
	if status, body := f.post("new_file", map[string]any{"items": operationItems("PRIVATE", true), "name": "created.txt"}); status < 400 {
		t.Fatalf("created file in denied ancestor: %d %s", status, body)
	}
	if status := aliasUpload(t, f, "new.txt", "PRIVATE/missing/new.txt"); status < 400 {
		t.Fatalf("folder upload into denied ancestor: %d", status)
	}
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	member, _ := archive.Create("PRIVATE/missing/new.txt")
	io.WriteString(member, "archive-fixture")
	archive.Close()
	if err := os.WriteFile(filepath.Join(f.cfg.Root, "input.zip"), data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if status, body := f.post("unzip", map[string]any{"items": operationItems("input.zip", false)}); status < 400 {
		t.Fatalf("extracted into denied ancestor: %d %s", status, body)
	}
	if _, err := os.Stat(filepath.Join(f.cfg.Root, "private/missing")); !os.IsNotExist(err) {
		t.Fatalf("rejected writes created destination: %v", err)
	}
}

func TestReservedNamesRejectUnicodeAliasesBeforeCreation(t *testing.T) {
	f := aliasFixture(t, map[string]any{"allow_all": true})
	f.login("reader", "alias-reader-password")
	expectUnchangedRootEntries(t, f.cfg.Root)
	for _, tc := range []struct{ action, name string }{{"new_file", "_fileſconfig.php"}, {"new_folder", "_fileſ"}, {"new_file", "runtime.jſon"}} {
		if status, body := f.post(tc.action, map[string]any{"items": operationItems("", true), "name": tc.name}); status < 400 {
			t.Fatalf("created protected Unicode alias %q: %d %s", tc.name, status, body)
		}
	}
	if status := aliasUpload(t, f, "_fileſconfig.php", ""); status < 400 {
		t.Fatalf("uploaded protected Unicode name: %d", status)
	}
	if status := aliasUpload(t, f, "new.txt", "_fileſ/missing/new.txt"); status < 400 {
		t.Fatalf("uploaded into protected Unicode directory: %d", status)
	}
}

func TestCaseSensitiveFilesystemKeepsDistinctNames(t *testing.T) {
	f := aliasFixture(t, map[string]any{"files_exclude": `^secret[.]txt$`, "dirs_exclude": `^private(?:/|$)`})
	coreWrite(t, f.cfg.Root, "secret.txt", "denied-file")
	if _, err := os.Stat(filepath.Join(f.cfg.Root, "SECRET.TXT")); err == nil {
		t.Skip("case-insensitive filesystem cannot hold these separate entries")
	}
	coreWrite(t, f.cfg.Root, "SECRET.TXT", "allowed-file")
	coreWrite(t, f.cfg.Root, "private/value.txt", "denied-dir")
	coreWrite(t, f.cfg.Root, "PRIVATE/value.txt", "allowed-dir")
	for name, contents := range map[string]string{"SECRET.TXT": "allowed-file", "PRIVATE/value.txt": "allowed-dir"} {
		if status, body := aliasRead(t, f, name); status != 200 || body != contents {
			t.Fatalf("distinct allowed path %s rejected: %d %s", name, status, body)
		}
	}
	for _, name := range []string{"secret.txt", "private/value.txt"} {
		if status, _ := aliasRead(t, f, name); status < 400 {
			t.Fatalf("distinct denied path %s allowed: %d", name, status)
		}
	}
}

func TestPathSpellingMetadataDoesNotFollowSymlinksOrReadFIFOs(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native metadata helpers target Darwin and Linux")
	}
	dir := t.TempDir()
	coreWrite(t, dir, "target.txt", "contents")
	if err := os.Symlink("target.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx := withPathPolicyCache(httptest.NewRequest("GET", "/", nil)).Context()
	for _, name := range []string{"target.txt", "link", "pipe"} {
		info, err := root.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() {
			actual, err := actualPathComponent(ctx, root, ".", name, info)
			if err == nil && actual != name {
				err = errPathSpelling
			}
			result <- err
		}()
		select {
		case err := <-result:
			if err != nil {
				t.Fatalf("metadata %s: %v", name, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("metadata lookup blocked reading %s", name)
		}
	}
}

func TestPathSpellingFallbackRejectsAmbiguousAliasesAndCancellation(t *testing.T) {
	dir := t.TempDir()
	coreWrite(t, dir, "allowed.txt", "contents")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Lstat("allowed.txt")
	if err != nil {
		t.Fatal(err)
	}
	if name, err := enumeratedEntryName(context.Background(), root, ".", "ALLOWED.TXT", info); err != nil || name != "allowed.txt" {
		t.Fatalf("unique alias fallback: %q, %v", name, err)
	}
	if err := os.Link(filepath.Join(dir, "allowed.txt"), filepath.Join(dir, "denied.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := enumeratedEntryName(context.Background(), root, ".", "ALLOWED.TXT", info); err == nil {
		t.Fatal("ambiguous hardlink alias guessed a path")
	}
	if name, err := enumeratedEntryName(context.Background(), root, ".", "allowed.txt", info); err != nil || name != "allowed.txt" {
		t.Fatalf("exact hardlink entry rejected: %q, %v", name, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := enumeratedEntryName(ctx, root, ".", "allowed.txt", info); err == nil {
		t.Fatal("canceled directory fallback continued")
	}
}

func TestPathSpellingRequestIndexInvalidatesOnCaseOnlyRename(t *testing.T) {
	dir := t.TempDir()
	coreWrite(t, dir, "SECRET.TXT", "contents")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx := withPathPolicyCache(httptest.NewRequest("GET", "/", nil)).Context()
	info, _ := root.Lstat("SECRET.TXT")
	if name, err := indexedEntryName(ctx, root, ".", "SECRET.TXT", info); err != nil || name != "SECRET.TXT" {
		t.Fatalf("initial index: %q, %v", name, err)
	}
	previous, _ := root.Stat(".")
	// Some Linux filesystems use the kernel's coarser current_time value.
	// This checks invalidation when ctime changed, not an atomic host snapshot.
	time.Sleep(20 * time.Millisecond)
	// Some virtual mounts treat a direct case-only rename as the same dentry
	// and leave its stored spelling unchanged. An intermediate distinct name
	// ensures that this fixture actually changes the directory entry.
	if err := root.Rename("SECRET.TXT", "rename-in-progress"); err != nil {
		t.Fatal(err)
	}
	if err := root.Rename("rename-in-progress", "secret.txt"); err != nil {
		t.Fatal(err)
	}
	// Restoring the old mtime still changes ctime. The index must not rely
	// on mtime alone when a case-only rename preserves size and identity.
	if err := os.Chtimes(dir, previous.ModTime(), previous.ModTime()); err != nil {
		t.Fatal(err)
	}
	info, _ = root.Lstat("secret.txt")
	if name, err := indexedEntryName(ctx, root, ".", "SECRET.TXT", info); err != nil || name != "secret.txt" {
		t.Fatalf("rename reused stale name: %q, %v", name, err)
	}
}

func TestPathSpellingRequestIndexBudgetsEvictAndReuse(t *testing.T) {
	dir := t.TempDir()
	coreWrite(t, dir, "a/first", "one")
	coreWrite(t, dir, "b/second", "two")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cache := &pathPolicyCache{indexes: make(map[pathDirectoryKey]*pathDirectoryIndex), maxEntries: 1, maxBytes: 16, maxDirectories: 2}
	ctx := context.WithValue(context.Background(), pathPolicyCacheKey{}, cache)
	for _, item := range []struct{ parent, name string }{{"a", "first"}, {"b", "second"}, {"a", "first"}} {
		info, _ := root.Lstat(item.parent + "/" + item.name)
		if name, err := indexedEntryName(ctx, root, item.parent, item.name, info); err != nil || name != item.name {
			t.Fatalf("resident budget blocked later directory: %q, %v", name, err)
		}
		if cache.entries != 1 || cache.textBytes != len(item.name) {
			t.Fatalf("resident counters accumulated old names: %d, %d", cache.entries, cache.textBytes)
		}
	}
	info, _ := root.Lstat("a/first")
	coreWrite(t, dir, "a/extra", "new")
	// This is a resident-budget test, not a filesystem timestamp-resolution
	// test. Explicitly expire the old snapshot before building the larger one.
	cache.remove(pathDirectoryKey{root, "a"})
	if name, err := indexedEntryName(ctx, root, "a", "first", info); err != nil || name != "first" {
		t.Fatalf("cache budget made an existing file inaccessible: %q %v", name, err)
	}
	if cache.entries != 0 || cache.textBytes != 0 || !cache.indexes[pathDirectoryKey{root, "a"}].tooLarge {
		t.Fatal("oversized directory retained partial or stale names")
	}
}

func TestPathSpellingRequestIndexRefreshesMissingEntry(t *testing.T) {
	dir := t.TempDir()
	coreWrite(t, dir, "first", "one")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx := withPathPolicyCache(httptest.NewRequest("GET", "/", nil)).Context()
	first, _ := root.Lstat("first")
	if _, err := indexedEntryName(ctx, root, ".", "first", first); err != nil {
		t.Fatal(err)
	}
	coreWrite(t, dir, "extra", "two")
	// Model the reproduced Linux case where a new directory entry leaves
	// size/mtime/ctime unchanged within one filesystem clock tick. Using the
	// current stamp makes this regression deterministic on finer-grained FSes.
	cache := ctx.Value(pathPolicyCacheKey{}).(*pathPolicyCache)
	index := cache.indexes[pathDirectoryKey{root, "."}]
	index.info, _ = root.Stat(".")
	index.changed = pathDirectoryChangeTime(index.info)
	extra, _ := root.Lstat("extra")
	if name, err := indexedEntryName(ctx, root, ".", "extra", extra); err != nil || name != "extra" {
		t.Fatalf("existing new entry rejected by a stale snapshot: %q, %v", name, err)
	}
	if cache.entries != 2 || len(cache.indexes[pathDirectoryKey{root, "."}].names) != 2 {
		t.Fatal("missing entry was not resolved from a rebuilt directory index")
	}
}

func TestPathSpellingRequestIndexBoundsEmptyDirectoriesAndMarkers(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cache := &pathPolicyCache{indexes: make(map[pathDirectoryKey]*pathDirectoryIndex), maxEntries: 1, maxBytes: 16, maxDirectories: 2}
	ctx := context.WithValue(context.Background(), pathPolicyCacheKey{}, cache)
	for _, parent := range []string{"empty1", "empty2", "empty1", "empty3"} {
		if err := root.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
		info, _ := root.Lstat(parent)
		if _, err := indexedEntryName(ctx, root, parent, "missing", info); err == nil {
			t.Fatal("empty directory supplied a nonexistent name")
		}
		if len(cache.indexes) > 2 || cache.entries != 0 || cache.textBytes != 0 {
			t.Fatal("empty directory indexes escaped the resident budget")
		}
	}
	if cache.indexes[pathDirectoryKey{root, "empty2"}] != nil {
		t.Fatal("least recently used empty directory was not evicted")
	}
	for _, parent := range []string{"large1", "large2", "large3"} {
		coreWrite(t, dir, parent+"/first", "one")
		coreWrite(t, dir, parent+"/second", "two")
		info, _ := root.Lstat(parent + "/first")
		if name, err := indexedEntryName(ctx, root, parent, "first", info); err != nil || name != "first" {
			t.Fatalf("oversize marker prevented streaming fallback: %q, %v", name, err)
		}
		if len(cache.indexes) > 2 || cache.entries != 0 || cache.textBytes != 0 {
			t.Fatal("oversize markers escaped the resident budget")
		}
	}
	if cache.indexes[pathDirectoryKey{root, "large1"}] != nil || !cache.indexes[pathDirectoryKey{root, "large3"}].tooLarge {
		t.Fatal("oversize markers were not counted and evicted")
	}
}

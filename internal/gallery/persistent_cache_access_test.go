package gallery

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPersistentCacheIsPrivateAcrossFileOperations(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "cache-access-test-password"
	cfg.Options["allow_all"] = true
	cfg.Options["download_dir"] = "zip"
	f := newCoreFixture(t, cfg)
	f.login("admin", "cache-access-test-password")
	coreWrite(t, cfg.Root, "visible.txt", "original")
	cacheFile := lifecycleName(f.app.cacheStore, 1, false)
	if err := f.app.cacheStore.write(cacheFile, []byte("private-cache-sentinel")); err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(f.app.root.Name(), cacheFile)
	if err != nil || !strings.HasPrefix(filepath.ToSlash(relative), ".cache/gallery/images/") {
		t.Fatalf("cache outside its persistent namespace: %s %v", relative, err)
	}
	relative = filepath.ToSlash(relative)
	if err = os.Symlink(".cache/gallery", filepath.Join(cfg.Root, "cache-alias")); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"files", "dirs", "get_downloadables"} {
		status, body := f.post(action, map[string]any{"dir": "", "items": operationItems("", true)})
		if status != 200 || bytes.Contains(body, []byte(".cache")) || bytes.Contains(body, []byte("cache-alias")) {
			t.Fatalf("%s exposes private cache: %d %s", action, status, body)
		}
	}
	for _, name := range []string{relative, "cache-alias/images/" + filepath.Base(cacheFile)} {
		for _, target := range []string{"/api/file?file=" + url.QueryEscape(name), "/api/download?file=" + url.QueryEscape(name), "/" + name} {
			status, body, _ := f.request(http.MethodGet, target, nil, nil)
			if status < 400 || bytes.Contains(body, []byte("private-cache-sentinel")) {
				t.Fatalf("cache readable via %s: %d %s", target, status, body)
			}
		}
		for _, action := range []string{"delete", "rename", "copy", "move", "text_edit"} {
			status, body := f.post(action, map[string]any{"items": operationItems(name, false), "name": "changed.jpg", "dir": "", "file": name, "text": "changed"})
			if status < 400 {
				t.Fatalf("cache mutation %s accepted: %d %s", action, status, body)
			}
		}
	}
	status, body := f.post("new_file", map[string]any{"items": operationItems(".cache/gallery", true), "name": "injected.txt"})
	if status < 400 {
		t.Fatalf("cache write accepted: %d %s", status, body)
	}
	// Downloading the full root must skip its private persistent cache.
	status, body, _ = f.request(http.MethodGet, "/api/download_dir_zip?dir=", nil, nil)
	if status != 200 {
		t.Fatalf("root ZIP: %d %s", status, body)
	}
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	visible := false
	for _, entry := range archive.File {
		if strings.Contains(entry.Name, ".cache") || strings.Contains(entry.Name, "cache-alias") {
			t.Fatalf("ZIP exposes cache: %s", entry.Name)
		}
		visible = visible || strings.HasSuffix(entry.Name, "visible.txt")
	}
	if !visible {
		t.Fatal("root ZIP omitted normal file")
	}
	if data, err := os.ReadFile(cacheFile); err != nil || string(data) != "private-cache-sentinel" {
		t.Fatalf("rejected operation changed cache: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(cfg.Root, "visible.txt")); err != nil || string(data) != "original" {
		t.Fatalf("normal file changed: %q %v", data, err)
	}
}

func TestPersistentCacheCleanupPreservesUnrelatedHiddenFiles(t *testing.T) {
	cfg := coreConfig(t)
	f := newCoreFixture(t, cfg)
	cacheFile := lifecycleName(f.app.cacheStore, 2, false)
	if err := f.app.cacheStore.write(cacheFile, []byte("derived")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".cache/another-tool/file.txt", ".cache/gallery/images/unrelated.txt", "visible.txt"} {
		coreWrite(t, cfg.Root, name, "retain")
	}
	removed, err := f.app.cleanCache(false)
	if err != nil || removed != 1 {
		t.Fatalf("cleanup: %d %v", removed, err)
	}
	if _, err = os.Stat(cacheFile); !os.IsNotExist(err) {
		t.Fatalf("derived cache remains: %v", err)
	}
	for _, name := range []string{".cache/another-tool/file.txt", ".cache/gallery/images/unrelated.txt", "visible.txt"} {
		if data, err := os.ReadFile(filepath.Join(cfg.Root, name)); err != nil || string(data) != "retain" {
			t.Fatalf("cleanup changed unrelated file %s: %q %v", name, data, err)
		}
	}
	status, body := f.post("files", map[string]any{"dir": ""})
	var listing struct {
		Files map[string]any `json:"files"`
	}
	if status != 200 || json.Unmarshal(body, &listing) != nil || len(listing.Files) != 1 || listing.Files["visible.txt"] == nil {
		t.Fatalf("unexpected public listing after cleanup: %d %s", status, body)
	}
}

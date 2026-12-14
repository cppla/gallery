package gallery

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestMagnetImportKeepsAlbumsIntact(t *testing.T) {
	cfg := resumeTestConfig(t)
	cfg.Options["allow_upload"] = true
	cfg.Options["upload_exists"] = "overwrite"
	f := newCoreFixture(t, cfg)
	r := resumeDirectRequest(f, nil)
	stage := t.TempDir()
	album := filepath.Join(cfg.Root, "旅行")
	for _, dir := range []string{filepath.Join(album, "周末"), filepath.Join(stage, "周末", "日落")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		filepath.Join(album, "周末", "路线.txt"):            "原件",
		filepath.Join(stage, "周末", "日落", "载荷 #1.aria2"): "新下载",
		filepath.Join(stage, "磁力.torrent"):              "payload",
	} {
		if err := os.WriteFile(name, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if saved, err := f.app.importMagnet(r.Context(), r, "旅行", stage); err != nil || saved != nil {
		t.Fatalf("multi-root import should open the containing album: result %v, err %v", saved, err)
	}
	for name, want := range map[string]string{"周末/路线.txt": "原件", "周末-2/日落/载荷 #1.aria2": "新下载", "磁力.torrent": "payload"} {
		got, err := os.ReadFile(filepath.Join(album, name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
}

func TestMagnetImportRejectsIncompleteBatch(t *testing.T) {
	cfg := resumeTestConfig(t)
	cfg.Options["allow_upload"] = true
	cfg.Options["upload_allowed_file_types"] = ".txt"
	cfg.Options["upload_max_filesize"] = 12
	cfg.Options["files_exclude"] = "^z-2"
	f := newCoreFixture(t, cfg)
	r := resumeDirectRequest(f, nil)
	testFile := func(name string, content string) func(string) error {
		return func(dir string) error { return os.WriteFile(filepath.Join(dir, name), []byte(content), 0644) }
	}
	for _, tc := range []struct {
		label     string
		makeEntry func(string) error
	}{
		{"protected path", testFile("gallery.json", "a")},
		{"type", testFile("z.bin", "b")},
		{"size", testFile("z.txt", "longer than limit")},
		{"filter on collision suffix", testFile("z.txt", "latest")},
		{"symlink", func(dir string) error { return os.Symlink("a.txt", filepath.Join(dir, "z.txt")) }},
		{"hard link", func(dir string) error { return os.Link(filepath.Join(dir, "a.txt"), filepath.Join(dir, "z.txt")) }},
	} {
		t.Run(tc.label, func(t *testing.T) {
			stage := t.TempDir()
			album := filepath.Join(cfg.Root, tc.label)
			if err := os.Mkdir(album, 0755); err != nil {
				t.Fatal(err)
			}
			if err := testFile("z.txt", "original")(album); err != nil {
				t.Fatal(err)
			}
			if err := testFile("a.txt", "new")(stage); err != nil {
				t.Fatal(err)
			}
			if err := tc.makeEntry(stage); err != nil {
				t.Fatal(err)
			}
			if _, err := f.app.importMagnet(r.Context(), r, tc.label, stage); err == nil {
				t.Fatal("invalid batch was accepted")
			}
			entries, err := os.ReadDir(album)
			if err != nil || len(entries) != 1 || entries[0].Name() != "z.txt" {
				t.Fatalf("partial import: %v, %v", entries, err)
			}
			content, err := os.ReadFile(filepath.Join(album, "z.txt"))
			if err != nil || string(content) != "original" {
				t.Fatalf("original changed: %q, %v", content, err)
			}
		})
	}
	stage := t.TempDir()
	if err := testFile("test.txt", "new")(stage); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	if _, err := f.app.importMagnet(ctx, r, "", stage); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Root, "test.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cancelled file: %v", err)
	}
	state(r).Options["allow_upload"] = false
	if _, err := f.app.importMagnet(r.Context(), r, "", stage); err == nil {
		t.Fatal("upload permission required")
	}
}

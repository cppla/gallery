package gallery

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestInvalidUTF8DataNamesDoNotCreateUnaddressableFiles(t *testing.T) {
	for _, name := range []string{"legacy-\xff.txt", "legacy-\xc0\xaf.txt", "\xed\xa0\x80.txt"} {
		t.Run(name, func(t *testing.T) {
			f := newOperationFixture(t, nil)
			expectUnchangedRootEntries(t, f.root)
			status, body := f.upload(name, []byte("fixture"), nil)
			if status == 200 {
				t.Errorf("accepted filename that JSON cannot preserve: %q: %s", name, body)
				out := resumeJSON(t, status, body, 200)
				req, err := http.NewRequest(http.MethodGet, f.server.URL+"/api/download?file="+url.QueryEscape(out["path"].(string)), nil)
				if err != nil {
					t.Fatal(err)
				}
				code, _ := f.do(req)
				t.Logf("using the returned JSON path to download produces HTTP %d", code)
			}
		})
	}
	t.Run("archive preflight", func(t *testing.T) {
		f := newOperationFixture(t, nil)
		coreWrite(t, f.root, "restore/existing.txt", "keep existing")
		data := operationTestArchive(t, []struct {
			name, contents string
			mode           os.FileMode
		}{{"existing.txt", "must not replace", 0644}, {"legacy-\xff.txt", "unaddressable", 0644}})
		if err := os.WriteFile(filepath.Join(f.root, "input.zip"), data, 0644); err != nil {
			t.Fatal(err)
		}
		status, body := f.post("unzip", map[string]any{"items": operationItems("input.zip", false), "dir": "restore"})
		if status == 200 {
			t.Errorf("accepted archive filename that JSON cannot preserve: %s", body)
		}
		if got, err := os.ReadFile(filepath.Join(f.root, "restore/existing.txt")); err != nil || string(got) != "keep existing" {
			t.Errorf("invalid archive modified original file: %q %v", got, err)
		}
		entries, err := os.ReadDir(filepath.Join(f.root, "restore"))
		if err != nil || len(entries) != 1 {
			t.Errorf("invalid archive created entries: %v %v", entries, err)
		}
	})
}

func TestUploadFolderComponentsUseDataFilenameRules(t *testing.T) {
	for _, relative := range []string{"line\nfolder/file.txt", "line\rfolder/file.txt", "legacy-\xff/file.txt"} {
		t.Run(relative, func(t *testing.T) {
			f := newOperationFixture(t, nil)
			expectUnchangedRootEntries(t, f.root)
			status, body := f.upload("file.txt", []byte("fixture"), map[string]string{"relativePath": relative})
			if status == 200 {
				t.Errorf("accepted folder path that cannot round-trip through archives: %q: %s", relative, body)
			}
		})
	}
	f := resumeTestFixture(t, resumeTestConfig(t))
	expectUnchangedRootEntries(t, f.cfg.Root)
	for _, relative := range []string{"line\nfolder/file.txt", "line\rfolder/file.txt"} {
		status, body := f.post("upload_init", map[string]any{"relativePath": relative, "filename": "file.txt", "size": 0, "fingerprint": fingerprintBytes(nil), "fingerprint_algorithm": resumeFingerprintAlgorithm})
		if status == 200 {
			t.Errorf("resumable upload accepted invalid directory component %q: %s", relative, body)
		}
	}
}

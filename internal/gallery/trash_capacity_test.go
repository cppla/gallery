package gallery

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrashUnlimitedCapacityConfiguration(t *testing.T) {
	cleanGalleryEnv(t)
	if got := intValue(DefaultConfig().Options["trash_max_bytes"]); got != 0 {
		t.Fatalf("default trash capacity = %d, want unlimited", got)
	}
	for _, value := range []string{"0", "10737418240", "9223372036854775807"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("GALLERY_TRASH_MAX_BYTES", value)
			cfg, err := LoadConfig("")
			if err != nil || intValue(cfg.Options["trash_max_bytes"]) != intValue(value) {
				t.Fatalf("environment capacity: %v, %v", cfg.Options["trash_max_bytes"], err)
			}
		})
	}
	t.Setenv("GALLERY_TRASH_MAX_BYTES", "-1")
	if _, err := LoadConfig(""); err == nil {
		t.Fatal("negative environment capacity accepted")
	}
	cfg := coreConfig(t)
	cfg.Options["trash_max_bytes"] = int64(-1)
	if _, err := NewServer(cfg); err == nil {
		t.Fatal("negative startup capacity became unlimited")
	}
	s, r := trashFixture(t)
	delete(state(r).Options, "trash_max_bytes")
	if got := s.trashLimits(r).bytes; got != 0 {
		t.Fatalf("missing option fallback = %d, want unlimited", got)
	}
}

func TestTrashUnlimitedLargeSparseFileRoundTrip(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "default"
		if explicit {
			name = "explicit-zero"
		}
		t.Run(name, func(t *testing.T) {
			cfg := resumeTestConfig(t)
			if explicit {
				cfg.Options["trash_max_bytes"] = int64(0)
			}
			f := resumeTestFixture(t, cfg)
			const size int64 = 11<<30 + 17
			filename := filepath.Join(cfg.Root, "large-sparse.bin")
			file, err := os.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
			if err != nil {
				t.Fatal(err)
			}
			marker := []byte("sparse-file-marker")
			// Truncate creates a sparse file; only the two markers are written.
			if err = file.Truncate(size); err == nil {
				_, err = file.WriteAt(marker, 0)
			}
			if err == nil {
				_, err = file.WriteAt(marker, size-int64(len(marker)))
			}
			before, statErr := file.Stat()
			closeErr := file.Close()
			if err != nil || statErr != nil || closeErr != nil {
				t.Fatalf("sparse fixture: %v, %v, %v", err, statErr, closeErr)
			}
			resumeCall(f, "delete", map[string]any{"items": []Item{{Path: "large-sparse.bin"}}}, 200)
			if _, err := os.Stat(filename); !os.IsNotExist(err) {
				t.Fatalf("source after recycle: %v", err)
			}
			out := resumeCall(f, "trash_list", nil, 200)
			if intValue(out["bytes"]) != size || intValue(out["max_bytes"]) != 0 || intValue(out["max_items"]) != 10000 || intValue(out["retention_hours"]) != 720 {
				t.Fatalf("incorrect unlimited stats: %v", out)
			}
			items := out["items"].([]any)
			if len(items) != 1 {
				t.Fatalf("items = %v", items)
			}
			id := items[0].(map[string]any)["id"].(string)
			payload, err := os.Stat(filepath.Join(cfg.Root, trashDirectory, id, "payload"))
			if err != nil || !os.SameFile(before, payload) || payload.Size() != size {
				t.Fatalf("source was not atomically preserved in trash: %v", err)
			}
			f.server.Close()
			if err := f.app.Close(); err != nil {
				t.Fatal(err)
			}
			f = resumeTestFixture(t, cfg)
			resumeCall(f, "trash_restore", map[string]any{"id": id}, 200)
			restored, err := os.Stat(filename)
			if err != nil || !os.SameFile(before, restored) || restored.Size() != size {
				t.Fatalf("restored sparse file changed: %v", err)
			}
			file, err = os.Open(filename)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			for _, offset := range []int64{0, size - int64(len(marker))} {
				got := make([]byte, len(marker))
				if _, err := file.ReadAt(got, offset); err != nil || !bytes.Equal(got, marker) {
					t.Fatalf("restored marker at %d: %q, %v", offset, got, err)
				}
			}
			out = resumeCall(f, "trash_list", nil, 200)
			if len(out["items"].([]any)) != 0 || intValue(out["bytes"]) != 0 {
				t.Fatalf("restored record remains: %v", out)
			}
		})
	}
}

func TestTrashUnlimitedRetainsItemQuotaAndOverflowChecks(t *testing.T) {
	s, r := trashFixture(t)
	tryTrash := func(name string) error {
		s.opMu.Lock()
		defer s.opMu.Unlock()
		return s.trashItem(r, name)
	}
	coreWrite(t, s.root.Name(), "first.txt", "first")
	coreWrite(t, s.root.Name(), "second.txt", "second")
	trashPut(t, s, r, "first.txt")
	id := trashID(t, s, r)
	state(r).Options["trash_max_items"] = 1
	if err := tryTrash("second.txt"); err == nil {
		t.Fatal("unlimited bytes bypassed the item quota")
	}
	state(r).Options["trash_max_items"] = 10000
	state(r).Options["trash_retention_hours"] = 0
	if err := tryTrash("second.txt"); err == nil {
		t.Fatal("unlimited bytes bypassed disabled retention")
	}
	state(r).Options["trash_retention_hours"] = 720
	metadata := filepath.Join(s.root.Name(), trashDirectory, id, "metadata.json")
	b, err := os.ReadFile(metadata)
	if err != nil {
		t.Fatal(err)
	}
	var rec trashRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	// A synthetic private record exercises checked arithmetic without filling disk.
	rec.Size = math.MaxInt64 - 1
	b, err = json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metadata, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := tryTrash("second.txt"); err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("expected checked total-byte overflow: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(s.root.Name(), "second.txt")); err != nil || string(b) != "second" {
		t.Fatalf("rejected recycle changed source: %q, %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(s.root.Name(), trashDirectory, id, "payload")); err != nil || string(b) != "first" {
		t.Fatalf("rejected recycle removed old payload: %q, %v", b, err)
	}
}

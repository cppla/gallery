package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"
)

func trashEscapedPath(t *testing.T, root *os.Root, depth int) string {
	t.Helper()
	directory := ""
	for i := 0; i < depth; i++ {
		directory = path.Join(directory, strings.Repeat("&", 100))
		if err := root.Mkdir(directory, 0750); err != nil {
			t.Fatal(err)
		}
	}
	return path.Join(directory, "document.txt")
}

func TestTrashLongEscapedPathRoundTrip(t *testing.T) {
	s, r := trashFixture(t)
	name := trashEscapedPath(t, s.root, 28)
	for filename, content := range map[string]string{name: "long-path original", "normal.txt": "unrelated original"} {
		if err := s.root.WriteFile(filename, []byte(content), 0640); err != nil {
			t.Fatal(err)
		}
	}
	trashPut(t, s, r, "normal.txt")
	normalID := trashID(t, s, r)
	trashPut(t, s, r, name)
	items := trashItems(t, s, r)
	if len(items) != 2 {
		t.Fatalf("expected both records: %v", items)
	}
	var longID string
	for _, item := range items {
		rec := item.(map[string]any)
		if rec["path"] == name {
			longID = rec["id"].(string)
		}
	}
	if longID == "" {
		t.Fatal("long path missing from recycle bin")
	}
	info, err := s.root.Stat(path.Join(trashDirectory, longID, "metadata.json"))
	if err != nil || info.Size() <= 16<<10 || info.Size() > privateRecordMaxBytes {
		t.Fatalf("fixture must exceed the old reader limit: %v %v", info, err)
	}
	for _, id := range []string{normalID, longID} {
		if code, out := trashCall(t, s, r, "trash_restore", Params{"id": id}); code != 200 {
			t.Fatalf("restore %d: %v", code, out)
		}
	}
	for filename, content := range map[string]string{name: "long-path original", "normal.txt": "unrelated original"} {
		got, err := s.root.ReadFile(filename)
		if err != nil || string(got) != content {
			t.Fatalf("restored content differs: %q %v", got, err)
		}
	}
	if len(trashItems(t, s, r)) != 0 {
		t.Fatal("restored records remain")
	}
}

func TestTrashLegacyLargeRecordSurvivesRestart(t *testing.T) {
	s, r := trashFixture(t)
	name := trashEscapedPath(t, s.root, 28)
	store, err := openTrash(s.root, true)
	if err != nil {
		t.Fatal(err)
	}
	id := randomID()
	if err := store.Mkdir(id, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	rec := trashRecord{Version: trashRecordVersion, ID: id, Path: name, Owner: "admin", Size: 6, DeletedAt: now, ExpiresAt: now.Add(time.Hour)}
	// Preserve the old writer's Encoder output, including its trailing newline.
	var legacy bytes.Buffer
	if err := json.NewEncoder(&legacy).Encode(rec); err != nil {
		t.Fatal(err)
	}
	if legacy.Len() <= 16<<10 {
		t.Fatal("legacy fixture does not exercise the old reader limit")
	}
	if err := store.WriteFile(id+"/metadata.json", legacy.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteFile(id+"/payload", []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	store.Close()
	cfg := s.cfg
	s.Close()
	next, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	rs := *state(r)
	rs.FS = next.root
	r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &rs))
	if len(trashItems(t, next, r)) != 1 {
		t.Fatal("legacy record not listed after restart")
	}
	if code, out := trashCall(t, next, r, "trash_restore", Params{"id": id}); code != 200 {
		t.Fatalf("legacy restore %d: %v", code, out)
	}
	got, err := next.root.ReadFile(name)
	if err != nil || string(got) != "legacy" {
		t.Fatalf("legacy payload not restored: %q %v", got, err)
	}
}

func TestTrashOversizedEncodingPreservesSource(t *testing.T) {
	s, r := trashFixture(t)
	// os.Root traverses individual components, as production operations do.
	// The escaped record exceeds the budget despite each name being valid.
	name := trashEscapedPath(t, s.root, 220)
	if err := s.root.WriteFile(name, []byte("must remain"), 0640); err != nil {
		t.Fatal(err)
	}
	s.opMu.Lock()
	err := s.trashItem(r, name)
	s.opMu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected encoded-size rejection, got %v", err)
	}
	got, err := s.root.ReadFile(name)
	if err != nil || string(got) != "must remain" {
		t.Fatalf("rejected deletion changed source: %q %v", got, err)
	}
	store, err := openTrash(s.root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	records, err := scanTrash(r.Context(), store, 100)
	if err != nil || len(records) != 0 {
		t.Fatalf("rejection left a private record: %v %v", records, err)
	}
	if err := s.root.WriteFile("ordinary.txt", []byte("ordinary"), 0640); err != nil {
		t.Fatal(err)
	}
	trashPut(t, s, r, "ordinary.txt")
	if len(trashItems(t, s, r)) != 1 {
		t.Fatal("rejection prevented a later ordinary deletion")
	}
}

func TestTrashRecordReaderRejectsOversizeAndTrailingData(t *testing.T) {
	for _, kind := range []string{"oversize", "trailing"} {
		t.Run(kind, func(t *testing.T) {
			s, r := trashFixture(t)
			if err := s.root.WriteFile("original.txt", []byte("original"), 0640); err != nil {
				t.Fatal(err)
			}
			trashPut(t, s, r, "original.txt")
			id := trashID(t, s, r)
			store, err := openTrash(s.root, false)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			data, err := store.ReadFile(id + "/metadata.json")
			if err != nil {
				t.Fatal(err)
			}
			if kind == "oversize" {
				data = append(data, bytes.Repeat([]byte(" "), privateRecordMaxBytes+1-len(data))...)
			} else {
				data = append(data, []byte(" {}")...)
			}
			if err := store.WriteFile(id+"/metadata.json", data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := readTrashRecord(store, id); err == nil {
				t.Fatal("accepted invalid private metadata")
			}
			got, err := store.ReadFile(id + "/payload")
			if err != nil || string(got) != "original" {
				t.Fatalf("invalid metadata changed payload: %q %v", got, err)
			}
		})
	}
}

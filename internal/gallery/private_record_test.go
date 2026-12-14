package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrivateRecordEncodedBudget(t *testing.T) {
	for _, n := range []int{privateRecordMaxBytes - 3, privateRecordMaxBytes - 2} {
		data, err := marshalPrivateRecord(strings.Repeat("a", n))
		if err != nil || len(data) != n+2 {
			t.Fatalf("boundary %d: len=%d error=%v", n, len(data), err)
		}
	}
	if _, err := marshalPrivateRecord(strings.Repeat("a", privateRecordMaxBytes-1)); err == nil {
		t.Fatal("accepted oversized encoded output")
	}
	if _, err := marshalPrivateRecord(strings.Repeat("&", privateRecordMaxBytes/6+1)); err == nil {
		t.Fatal("checked raw string rather than expanded JSON")
	}
}

func TestResumeLongEscapedPathSurvivesRestart(t *testing.T) {
	c := resumeTestConfig(t)
	f := resumeTestFixture(t, c)
	relative := strings.Repeat(strings.Repeat("&", 100)+"/", 28) + "file.txt"
	out := resumeCall(f, "upload_init", map[string]any{"filename": "file.txt", "size": 0, "fingerprint": fingerprintBytes(nil), "fingerprint_algorithm": resumeFingerprintAlgorithm, "relativePath": relative}, 200)
	id := out["id"].(string)
	st, err := os.Stat(filepath.Join(c.Root, resumeDirectory, id, "record.json"))
	if err != nil || st.Size() <= 16<<10 {
		t.Fatalf("fixture must exercise old boundary: %v %v", st, err)
	}
	resumeCall(f, "upload_status", map[string]any{"id": id}, 200)
	// The encoding and schema match oversized records older versions wrote.
	f.server.Close()
	f.app.Close()
	f = resumeTestFixture(t, c)
	resumeCall(f, "upload_status", map[string]any{"id": id}, 200)
	ordinary := resumeInitTest(f, "ordinary.txt", nil)
	resumeCall(f, "upload_complete", map[string]any{"id": ordinary}, 200)
	resumeCall(f, "upload_cancel", map[string]any{"id": id}, 200)
	if _, err := os.Stat(filepath.Join(c.Root, resumeDirectory, id)); !os.IsNotExist(err) {
		t.Fatalf("cancel failed to remove private record: %v", err)
	}
}

func TestResumeRecordBudgetCoversCompletionGrowth(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	long := strings.Repeat("&", 4096)
	filename := strings.Repeat("&", 255)
	rec := resumeRecord{Format: 1, ID: strings.Repeat("a", 64), Owner: strings.Repeat("&", 100), Root: long, Directory: long, RelativePath: strings.Repeat("&", 3840) + "/" + filename, Filename: filename, Size: 1, Offset: 1, Fingerprint: fingerprintBytes([]byte("x")), Algorithm: resumeFingerprintAlgorithm, Expires: time.Now().Add(time.Hour).Unix(), State: "active"}
	for _, phase := range []string{"active", "prepared", "complete"} {
		rec.State = phase
		if phase != "active" {
			rec.Destination = path.Join(rec.Directory, rec.RelativePath) + "-1000000"
			rec.Temporary = ".gallery-resume-" + rec.ID
		}
		if phase == "complete" {
			rec.Acknowledged = true
			rec.AcknowledgedAt = time.Now().UnixNano()
		}
		if err := writeResumeRecord(root, &rec); err != nil {
			t.Fatalf("write %s: %v", phase, err)
		}
		got, err := readResumeRecord(root, rec.ID)
		if err != nil || got.State != phase || got.Destination != rec.Destination {
			t.Fatalf("read %s: %+v %v", phase, got, err)
		}
	}
	before, err := root.ReadFile("record.json")
	if err != nil {
		t.Fatal(err)
	}
	// An invalid in-memory record must not replace durable valid metadata.
	rec.RelativePath = strings.Repeat("&", privateRecordMaxBytes)
	if err := writeResumeRecord(root, &rec); err == nil {
		t.Fatal("oversized record replaced valid one")
	}
	after, err := root.ReadFile("record.json")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("failed update changed old record")
	}
	entries, err := os.ReadDir(root.Name())
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files leaked: %v %v", entries, err)
	}
}

func TestResumeRecordReaderRejectsOversizeAndTrailingJSON(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	rec := resumeRecord{Format: 1, ID: strings.Repeat("a", 64), Owner: "writer", Root: ".", Filename: "file.txt", Fingerprint: fingerprintBytes(nil), Algorithm: resumeFingerprintAlgorithm, Expires: time.Now().Add(time.Hour).Unix(), State: "active"}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range [][]byte{append(append([]byte{}, data...), []byte(` {"extra":true}`)...), append(append([]byte{}, data...), bytes.Repeat([]byte(" "), privateRecordMaxBytes)...)} {
		if err := root.WriteFile("record.json", payload, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readResumeRecord(root, rec.ID); err == nil {
			t.Fatal("accepted an invalid private record")
		}
	}
}

func TestResumeRejectsOverlongRootBeforeWritingRecord(t *testing.T) {
	s, r := trashFixture(t)
	directory := path.Dir(trashEscapedPath(t, s.root, 42))
	sub, err := s.root.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	rs := *state(r)
	rs.FS = sub
	scoped := r.WithContext(context.WithValue(r.Context(), ctxKey{}, &rs))
	params := Params{"filename": "ordinary.txt", "size": 0, "fingerprint": fingerprintBytes(nil), "fingerprint_algorithm": resumeFingerprintAlgorithm}
	_, err = s.resumeInit(scoped, params)
	var rejected *resumeError
	if !errors.As(err, &rejected) || rejected.status != 400 {
		t.Fatalf("overlong root should be rejected: %v", err)
	}
	if _, err := s.root.Lstat(resumeDirectory); !os.IsNotExist(err) {
		t.Fatalf("rejection created private storage: %v", err)
	}
	if _, err := s.resumeInit(r, params); err != nil {
		t.Fatalf("ordinary upload failed after rejection: %v", err)
	}
}

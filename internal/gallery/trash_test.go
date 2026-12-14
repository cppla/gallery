package gallery

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func trashFixture(t *testing.T) (*Server, *http.Request) {
	t.Helper()
	c := coreConfig(t)
	c.Options["trash_enabled"] = true
	c.Options["trash_max_items"] = 10000
	c.Options["trash_retention_hours"] = int64(720)
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	r := httptest.NewRequest(http.MethodPost, "/api/trash_list", nil)
	return s, r.WithContext(context.WithValue(r.Context(), ctxKey{}, &requestState{FS: s.root, Username: "admin", Authenticated: true, Options: cloneMap(s.cfg.Options)}))
}
func trashCall(t *testing.T, s *Server, r *http.Request, action string, p Params) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleTrash(w, r, action, p)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return w.Code, out
}
func trashPut(t *testing.T, s *Server, r *http.Request, name string) {
	t.Helper()
	s.opMu.Lock()
	err := s.trashItem(r, name)
	s.opMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}
func trashItems(t *testing.T, s *Server, r *http.Request) []any {
	t.Helper()
	code, out := trashCall(t, s, r, "trash_list", nil)
	if code != 200 {
		t.Fatalf("list %d: %v", code, out)
	}
	return out["items"].([]any)
}
func trashID(t *testing.T, s *Server, r *http.Request) string {
	t.Helper()
	items := trashItems(t, s, r)
	if len(items) != 1 {
		t.Fatalf("items: %v", items)
	}
	return items[0].(map[string]any)["id"].(string)
}

func TestTrashRoundTripSurvivesRestartAndRefusesOverwrite(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "albums/照片.txt", "original")
	trashPut(t, s, r, "albums/照片.txt")
	id := trashID(t, s, r)
	if _, err := os.Stat(filepath.Join(s.root.Name(), "albums/照片.txt")); !os.IsNotExist(err) {
		t.Fatal("source still present")
	}
	info, err := os.Stat(filepath.Join(s.root.Name(), trashDirectory, id, "metadata.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("metadata must be private")
	}
	for _, name := range []string{trashDirectory, trashDirectory + "/" + id} {
		info, err := os.Stat(filepath.Join(s.root.Name(), name))
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatal("private directory mode")
		}
	}
	next, err := NewServer(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	rs := *state(r)
	rs.FS = next.root
	r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &rs))
	s = next
	coreWrite(t, s.root.Name(), "albums/照片.txt", "replacement")
	if code, out := trashCall(t, s, r, "trash_restore", Params{"id": id}); code != 409 || out["code"] != "name_conflict" {
		t.Fatalf("overwrite status %d: %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(s.root.Name(), "albums/照片.txt")); string(b) != "replacement" {
		t.Fatal("overwrite altered replacement")
	}
	if len(trashItems(t, s, r)) != 1 {
		t.Fatal("failed restore discarded original")
	}
	if err := os.Remove(filepath.Join(s.root.Name(), "albums/照片.txt")); err != nil {
		t.Fatal(err)
	}
	if code, out := trashCall(t, s, r, "trash_restore", Params{"id": id}); code != 200 {
		t.Fatalf("restore %d: %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(s.root.Name(), "albums/照片.txt")); string(b) != "original" {
		t.Fatal("restored content differs")
	}
	if len(trashItems(t, s, r)) != 0 {
		t.Fatal("restored record remains")
	}
}

func TestTrashBatchValidatesBeforeChangingAnything(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "keep.txt", "untouched")
	trashPut(t, s, r, "keep.txt")
	id := trashID(t, s, r)
	for _, p := range []Params{
		{"ids": []any{}}, {"ids": id}, {"ids": []any{id, nil}}, {"ids": []any{id, "invalid"}},
		{"ids": []any{id, id}}, {"id": id, "ids": []any{id}}, {"ids": make([]any, trashBatchLimit+1)},
		{"ids": []any{id}, "conflict": "replace"},
	} {
		if code, out := trashCall(t, s, r, "trash_delete", p); code != 400 || out["success"] != false {
			t.Fatalf("invalid batch accepted: %d %v", code, out)
		}
	}
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	r, audit := beginRequestAudit(r.WithContext(ctx))
	code, out := trashCall(t, s, r, "trash_delete", Params{"ids": []any{id}})
	if code != 200 || out["interrupted"] != true || len(out["results"].(map[string]any)) != 0 || audit.unattempted != 1 {
		t.Fatalf("canceled batch: %d %v, audit: %+v", code, out, audit)
	}
	if b, err := s.root.ReadFile(trashDirectory + "/" + id + "/payload"); err != nil || string(b) != "untouched" {
		t.Fatalf("invalid batch changed a payload: %q %v", b, err)
	}
}

func TestTrashRejectsStaleWorkspaceScope(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "photo.txt", "original photo")
	trashPut(t, s, r, "photo.txt")
	id := trashID(t, s, r)
	r.Header.Set("X-Gallery-Scope", "previous account or root")
	for _, action := range []string{"trash_list", "trash_restore", "trash_delete", "trash_empty"} {
		status, out := trashCall(t, s, r, action, Params{"ids": []any{id}})
		if status != http.StatusConflict || out["code"] != "scope_changed" || out["items"] != nil {
			t.Fatalf("%s on stale scope: %d %v", action, status, out)
		}
	}
	r.Header.Set("X-Gallery-Scope", s.uploadScope(r))
	if got := trashID(t, s, r); got != id {
		t.Fatalf("record changed: %s", got)
	}
}

func TestTrashRecoversEmptyRecordDirectory(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "album/photo.txt", "original")
	trashPut(t, s, r, "album/photo.txt")
	id := trashID(t, s, r)
	// An interrupted admission or final cleanup can leave the ID directory by itself.
	orphan := trashDirectory + "/" + randomID()
	if err := s.root.Mkdir(orphan, 0700); err != nil {
		t.Fatal(err)
	}
	if got := trashID(t, s, r); got != id {
		t.Fatalf("live record changed: %q", got)
	}
	if _, err := s.root.Lstat(orphan); !os.IsNotExist(err) {
		t.Fatalf("empty record directory was not reaped: %v", err)
	}
	if status, out := trashCall(t, s, r, "trash_restore", Params{"id": id}); status != http.StatusOK {
		t.Fatalf("restore after interrupted cleanup: %d %v", status, out)
	}
	if b, err := s.root.ReadFile("album/photo.txt"); err != nil || string(b) != "original" {
		t.Fatalf("restored file: %q %v", b, err)
	}
	// Missing metadata alone does not identify an empty record.
	coreWrite(t, s.root.Name(), orphan+"/payload", "unrecognized data")
	if status, _ := trashCall(t, s, r, "trash_list", nil); status == http.StatusOK {
		t.Fatal("accepted a payload without metadata")
	}
	if b, err := s.root.ReadFile(orphan + "/payload"); err != nil || string(b) != "unrecognized data" {
		t.Fatalf("unrecognized payload changed: %q %v", b, err)
	}
}

func TestTrashBatchActsOnSelectedRecordsInOrder(t *testing.T) {
	s, r := trashFixture(t)
	for _, name := range []string{"album/photo.txt", "album", "conflict.txt", "other.txt", "expired.txt", "blocked.txt", "unrelated.txt"} {
		if name != "album" {
			coreWrite(t, s.root.Name(), name, name)
		}
		trashPut(t, s, r, name)
	}
	byPath := map[string]string{}
	for _, item := range trashItems(t, s, r) {
		rec := item.(map[string]any)
		byPath[rec["path"].(string)] = rec["id"].(string)
	}
	for _, name := range []string{"expired.txt", "other.txt"} {
		metadata := trashDirectory + "/" + byPath[name] + "/metadata.json"
		b, err := s.root.ReadFile(metadata)
		if err != nil {
			t.Fatal(err)
		}
		var rec trashRecord
		if err = json.Unmarshal(b, &rec); err != nil {
			t.Fatal(err)
		}
		if name == "expired.txt" {
			rec.DeletedAt = time.Now().Add(-2 * time.Hour)
			rec.ExpiresAt = time.Now().Add(-time.Hour)
		} else {
			rec.Owner = "another-member"
		}
		b, err = json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		coreWrite(t, s.root.Name(), metadata, string(b))
	}
	// Simulate an unrelated restore awaiting cleanup. A full scan would remove its metadata.
	orphan := trashDirectory + "/" + byPath["unrelated.txt"]
	if err := s.root.Rename(orphan+"/payload", "unrelated.txt"); err != nil {
		t.Fatal(err)
	}
	state(r).Options["files_exclude"] = "^blocked[.]txt$"
	coreWrite(t, s.root.Name(), "conflict.txt", "live")
	missing := strings.Repeat("0", 64)
	ids := []any{byPath["album"], byPath["conflict.txt"], byPath["expired.txt"], byPath["other.txt"], byPath["blocked.txt"], missing, byPath["album/photo.txt"]}
	r, audit := beginRequestAudit(r)
	code, out := trashCall(t, s, r, "trash_restore", Params{"ids": ids})
	if code != 200 || out["success"] != true {
		t.Fatalf("batch restore: %d %v", code, out)
	}
	results := out["results"].(map[string]any)
	for _, raw := range ids {
		id := raw.(string)
		want := id == byPath["album"] || id == byPath["album/photo.txt"]
		if result := results[id].(map[string]any); result["success"] != want ||
			(id == byPath["conflict.txt"] && result["code"] != "name_conflict") {
			t.Fatalf("unexpected result for %s: %v", id, result)
		}
	}
	if audit.succeeded != 2 || audit.failed != 5 || audit.unattempted != 0 {
		t.Fatalf("partial batch audit: %+v", audit)
	}
	for name, want := range map[string]string{"album/photo.txt": "album/photo.txt", "conflict.txt": "live"} {
		if b, err := s.root.ReadFile(name); err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", name, b, err)
		}
	}
	code, out = trashCall(t, s, r, "trash_delete", Params{"ids": []any{byPath["conflict.txt"], byPath["other.txt"]}})
	if code != 200 || out["results"].(map[string]any)[byPath["conflict.txt"]].(map[string]any)["success"] != true {
		t.Fatalf("batch delete: %d %v", code, out)
	}
	if _, err := s.root.Stat(trashDirectory + "/" + byPath["conflict.txt"]); !os.IsNotExist(err) {
		t.Fatalf("deleted record still present: %v", err)
	}
	for _, name := range []string{"other.txt", "blocked.txt", "expired.txt"} {
		if _, err := s.root.Stat(trashDirectory + "/" + byPath[name] + "/payload"); err != nil {
			t.Fatalf("ineligible record changed: %s: %v", name, err)
		}
	}
	if _, err := s.root.Stat(orphan + "/metadata.json"); err != nil {
		t.Fatalf("batch scanned an unrelated record: %v", err)
	}
}

func TestTrashRestoreKeepBoth(t *testing.T) {
	s, r := trashFixture(t)
	root := s.root.Name()
	original := "相册/照片.jpg"
	coreWrite(t, root, original, "recycled")
	trashPut(t, s, r, original)
	id := trashID(t, s, r)
	coreWrite(t, root, original, "current")
	coreWrite(t, root, "相册/照片-2.jpg", "previous copy")
	if code, _ := trashCall(t, s, r, "trash_restore", Params{"id": id, "conflict": "replace"}); code != 400 {
		t.Fatalf("unexpected status for unknown conflict policy: %d", code)
	}
	req := Params{"id": id, "conflict": "keep_both"}
	state(r).Options["files_exclude"] = "^照片\\.jpg$"
	if code, out := trashCall(t, s, r, "trash_restore", req); code != 403 {
		t.Fatalf("blocked original path: %d %v", code, out)
	}
	state(r).Options["files_exclude"] = "^照片-3\\.jpg$"
	if code, out := trashCall(t, s, r, "trash_restore", req); code != 409 || out["code"] != nil {
		t.Fatalf("blocked numbered path: %d %v", code, out)
	}
	state(r).Options["files_exclude"] = ""
	if trashID(t, s, r) != id {
		t.Fatal("failed restore lost the recycled photo")
	}
	if code, out := trashCall(t, s, r, "trash_restore", req); code != 200 || out["path"] != "相册/照片-3.jpg" {
		t.Fatalf("numbered restore: %d %v", code, out)
	}
	for file, want := range map[string]string{original: "current", "相册/照片-2.jpg": "previous copy", "相册/照片-3.jpg": "recycled"} {
		if data, err := s.root.ReadFile(file); err != nil || string(data) != want {
			t.Fatalf("unexpected content for %q: %q %v", file, data, err)
		}
	}
	if code, _ := trashCall(t, s, r, "trash_restore", req); code != 404 {
		t.Fatalf("duplicate restore: %d", code)
	}
}

func TestTrashRestoreKeepBothAlbum(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "旅行.2026/封面.jpg", "recycled")
	if err := s.root.Symlink("封面.jpg", "旅行.2026/链接"); err != nil {
		t.Fatal(err)
	}
	trashPut(t, s, r, "旅行.2026")
	req := Params{"id": trashID(t, s, r), "conflict": "keep_both"}
	coreWrite(t, s.root.Name(), "旅行.2026/封面.jpg", "current")
	if code, out := trashCall(t, s, r, "trash_restore", req); code != 200 || out["path"] != "旅行.2026-2" {
		t.Fatalf("numbered album restore: %d %v", code, out)
	}
	for file, want := range map[string]string{"旅行.2026/封面.jpg": "current", "旅行.2026-2/封面.jpg": "recycled", "旅行.2026-2/链接": "recycled"} {
		if data, err := s.root.ReadFile(file); err != nil || string(data) != want {
			t.Fatalf("unexpected content for %q: %q %v", file, data, err)
		}
	}
}

func TestTrashRestoreWithoutExclusiveRename(t *testing.T) {
	s, _ := trashFixture(t)
	coreWrite(t, s.root.Name(), "pending/photo.jpg", "recycled")
	if err := fallbackTrashRename(s.root, "pending", "album-2", true); err == nil {
		t.Fatal("published a numbered album without exclusive rename")
	}
	if _, err := s.root.Lstat("album-2"); !os.IsNotExist(err) {
		t.Fatalf("unexpected numbered destination: %v", err)
	}
	coreWrite(t, s.root.Name(), "album/other.jpg", "current")
	if err := fallbackTrashRename(s.root, "pending", "album", false); err != errDestinationExists {
		t.Fatalf("ordinary restore did not recheck its destination: %v", err)
	}
	if b, err := s.root.ReadFile("album/other.jpg"); err != nil || string(b) != "current" {
		t.Fatal("ordinary restore changed the conflicting album")
	}
	if err := s.root.Rename("album", "archived"); err != nil {
		t.Fatal(err)
	}
	if err := fallbackTrashRename(s.root, "pending", "album", false); err != nil {
		t.Fatalf("ordinary album restore: %v", err)
	}
	if b, err := s.root.ReadFile("album/photo.jpg"); err != nil || string(b) != "recycled" {
		t.Fatal("ordinary album restore lost the payload")
	}
}

func TestTrashOwnerIsolationTraversalAndCapacity(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "private.txt", "private")
	trashPut(t, s, r, "private.txt")
	id := trashID(t, s, r)
	other := *state(r)
	other.Username = "reader"
	q := r.WithContext(context.WithValue(r.Context(), ctxKey{}, &other))
	if len(trashItems(t, s, q)) != 0 {
		t.Fatal("another owner listed item")
	}
	for _, action := range []string{"trash_restore", "trash_delete"} {
		if code, _ := trashCall(t, s, q, action, Params{"id": id}); code != 404 {
			t.Fatal("another owner accessed item")
		}
	}
	for _, bad := range []string{"..", "../../private", id + "/payload", strings.Repeat("A", 64)} {
		if code, _ := trashCall(t, s, r, "trash_delete", Params{"id": bad}); code != 400 {
			t.Fatalf("invalid id %q: %d", bad, code)
		}
	}
	state(r).Options["trash_max_items"] = 1
	coreWrite(t, s.root.Name(), "another.txt", "another")
	s.opMu.Lock()
	err := s.trashItem(r, "another.txt")
	s.opMu.Unlock()
	if err == nil {
		t.Fatal("quota accepted another item")
	}
	if b, _ := os.ReadFile(filepath.Join(s.root.Name(), "another.txt")); string(b) != "another" {
		t.Fatal("quota deleted source")
	}
	if len(trashItems(t, s, r)) != 1 {
		t.Fatal("quota evicted an old item")
	}
	if code, out := trashCall(t, s, r, "trash_delete", Params{"id": id}); code != 200 {
		t.Fatalf("permanent deletion %d: %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(s.root.Name(), trashDirectory, id)); !os.IsNotExist(err) {
		t.Fatal("purged record remains")
	}
	state(r).Options["trash_max_bytes"] = int64(1)
	s.opMu.Lock()
	err = s.trashItem(r, "another.txt")
	s.opMu.Unlock()
	if err == nil {
		t.Fatal("byte quota accepted item")
	}
	state(r).Authenticated = false
	s.opMu.Lock()
	err = s.trashItem(r, "another.txt")
	s.opMu.Unlock()
	if err == nil {
		t.Fatal("anonymous accepted")
	}
}

func TestTrashDirectoryLinksUseDestinationTypeForFilters(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "album/real/photo.txt", "photo")
	if err := os.Symlink("real", filepath.Join(s.root.Name(), "album/alias")); err != nil {
		t.Fatal(err)
	}
	state(r).Options["files_include"] = "\\.txt$"
	trashPut(t, s, r, "album")
	id := trashID(t, s, r)
	if code, out := trashCall(t, s, r, "trash_restore", Params{"id": id}); code != 200 {
		t.Fatalf("directory link restore %d: %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(s.root.Name(), "album/alias/photo.txt")); string(b) != "photo" {
		t.Fatal("directory alias no longer resolves")
	}
	trashPut(t, s, r, "album/alias")
	id = trashID(t, s, r)
	if code, out := trashCall(t, s, r, "trash_restore", Params{"id": id}); code != 200 {
		t.Fatalf("top-level directory link restore %d: %v", code, out)
	}
}

func TestTrashMetadataSubstitutionAndScopedRootAreRefused(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "private.txt", "private")
	trashPut(t, s, r, "private.txt")
	id := trashID(t, s, r)
	coreWrite(t, s.root.Name(), "personal/visible.txt", "scoped")
	scope, err := s.root.OpenRoot("personal")
	if err != nil {
		t.Fatal(err)
	}
	defer scope.Close()
	other := *state(r)
	other.FS = scope
	q := r.WithContext(context.WithValue(r.Context(), ctxKey{}, &other))
	if len(trashItems(t, s, q)) != 0 {
		t.Fatal("same owner saw a different root's records")
	}
	if code, _ := trashCall(t, s, q, "trash_restore", Params{"id": id}); code == 200 {
		t.Fatal("same owner restored outside current root")
	}
	metadata := filepath.Join(s.root.Name(), trashDirectory, id, "metadata.json")
	b, err := os.ReadFile(metadata)
	if err != nil {
		t.Fatal(err)
	}
	coreWrite(t, s.root.Name(), "metadata-copy.json", string(b))
	if err = os.Remove(metadata); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("../../metadata-copy.json", metadata); err != nil {
		t.Fatal(err)
	}
	if err = s.cleanupTrashRoot(r); err == nil {
		t.Fatal("accepted symlink metadata")
	}
	if b, _ := os.ReadFile(filepath.Join(s.root.Name(), trashDirectory, id, "payload")); string(b) != "private" {
		t.Fatal("substitution lost payload")
	}
}

func TestTrashExpirationCleanupIsBatched(t *testing.T) {
	s, r := trashFixture(t)
	for i := 0; i < 18; i++ {
		coreWrite(t, s.root.Name(), "item.txt", "x")
		trashPut(t, s, r, "item.txt")
	}
	items := trashItems(t, s, r)
	for _, item := range items {
		id := item.(map[string]any)["id"].(string)
		filename := filepath.Join(s.root.Name(), trashDirectory, id, "metadata.json")
		b, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		var rec trashRecord
		if err = json.Unmarshal(b, &rec); err != nil {
			t.Fatal(err)
		}
		rec.DeletedAt = time.Now().Add(-2 * time.Hour)
		rec.ExpiresAt = time.Now().Add(-time.Hour)
		b, err = json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filename, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.cleanupTrashRoot(r); err != nil {
		t.Fatal(err)
	}
	remaining, err := os.ReadDir(filepath.Join(s.root.Name(), trashDirectory))
	if err != nil || len(remaining) != 2 {
		t.Fatalf("expected 16 removals per maintenance pass: %v %v", remaining, err)
	}
	if err := s.cleanupTrashRoot(r); err != nil {
		t.Fatal(err)
	}
	remaining, err = os.ReadDir(filepath.Join(s.root.Name(), trashDirectory))
	if err != nil || len(remaining) != 0 {
		t.Fatalf("second pass failed to drain expired items: %v %v", remaining, err)
	}
}

func TestTrashRestoreRechecksFiltersAndRelativeLinks(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "album/photo.txt", "photo")
	coreWrite(t, s.root.Name(), "shared.txt", "shared")
	if err := os.Symlink("photo.txt", filepath.Join(s.root.Name(), "album/link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared.txt", filepath.Join(s.root.Name(), "album/shared")); err != nil {
		t.Fatal(err)
	}
	trashPut(t, s, r, "album")
	id := trashID(t, s, r)
	state(r).Options["files_exclude"] = "^photo\\.txt$"
	if code, _ := trashCall(t, s, r, "trash_restore", Params{"id": id}); code != 409 {
		t.Fatal("restored filtered descendant")
	}
	state(r).Options["files_exclude"] = ""
	if code, out := trashCall(t, s, r, "trash_restore", Params{"id": id}); code != 200 {
		t.Fatalf("valid linked restore %d: %v", code, out)
	}
	for _, name := range []string{"album/link", "album/shared"} {
		if _, err := os.ReadFile(filepath.Join(s.root.Name(), name)); err != nil {
			t.Fatal(err)
		}
	}
	trashPut(t, s, r, "album")
	id = trashID(t, s, r)
	// Simulate a damaged payload link; restoration must not expose it outside root.
	link := filepath.Join(s.root.Name(), trashDirectory, id, "payload/link")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside", link); err != nil {
		t.Fatal(err)
	}
	if code, _ := trashCall(t, s, r, "trash_restore", Params{"id": id}); code != 409 {
		t.Fatal("restored escaping link")
	}
	if _, err := os.Stat(filepath.Join(s.root.Name(), "album")); !os.IsNotExist(err) {
		t.Fatal("invalid tree partially restored")
	}
}

func TestTrashExpiryOrphansAndInvalidRecords(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "expired.txt", "old")
	trashPut(t, s, r, "expired.txt")
	id := trashID(t, s, r)
	filename := filepath.Join(s.root.Name(), trashDirectory, id, "metadata.json")
	var rec trashRecord
	b, _ := os.ReadFile(filename)
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	rec.DeletedAt = time.Now().Add(-2 * time.Hour)
	rec.ExpiresAt = time.Now().Add(-time.Hour)
	b, _ = json.Marshal(rec)
	if err := os.WriteFile(filename, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.cleanupTrashRoot(r); err != nil {
		t.Fatal(err)
	}
	if len(trashItems(t, s, r)) != 0 {
		t.Fatal("expired item remains")
	}
	coreWrite(t, s.root.Name(), "orphan.txt", "retain source")
	trashPut(t, s, r, "orphan.txt")
	id = trashID(t, s, r)
	if err := os.Rename(filepath.Join(s.root.Name(), trashDirectory, id, "payload"), filepath.Join(s.root.Name(), "orphan.txt")); err != nil {
		t.Fatal(err)
	}
	if len(trashItems(t, s, r)) != 0 {
		t.Fatal("completed restore orphan not reaped")
	}
	if b, _ := os.ReadFile(filepath.Join(s.root.Name(), "orphan.txt")); string(b) != "retain source" {
		t.Fatal("orphan recovery touched restored source")
	}
	unknown := filepath.Join(s.root.Name(), trashDirectory, "operator-file")
	if err := os.WriteFile(unknown, []byte("do not delete"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.cleanupTrashRoot(r); err == nil {
		t.Fatal("unknown item not flagged")
	}
	if b, _ := os.ReadFile(unknown); string(b) != "do not delete" {
		t.Fatal("unknown content deleted")
	}
}

func TestTrashHiddenFromArchivesAndProtectedSubtrees(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "discard.txt", "discard")
	trashPut(t, s, r, "discard.txt")
	coreWrite(t, s.root.Name(), "visible.txt", "visible")
	entries, err := s.operationTreePolicy(r, ".", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.name, trashDirectory) {
			t.Fatal("trash exposed by archive traversal")
		}
	}
	if _, err = s.path(r, trashDirectory); err == nil {
		t.Fatal("trash publicly accessible")
	}
	state(r).Options["download_dir"] = "zip"
	w := httptest.NewRecorder()
	s.downloadDirectory(w, r, Params{"dir": "."})
	if w.Code != 200 {
		t.Fatalf("root download %d: %s", w.Code, w.Body.String())
	}
	archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	visible := false
	for _, member := range archive.File {
		if strings.Contains(member.Name, trashDirectory) || strings.Contains(member.Name, "discard.txt") {
			t.Fatal("private trash content included in download")
		}
		visible = visible || strings.HasSuffix(member.Name, "visible.txt")
	}
	if !visible {
		t.Fatal("root archive omitted normal content")
	}
	coreWrite(t, s.root.Name(), "child/.gallery-trash/nested", "protected")
	coreWrite(t, s.root.Name(), "child/public.txt", "copy me")
	s.opMu.Lock()
	err = s.copyTree(r, "child", "copy", false)
	s.opMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(s.root.Name(), "copy/public.txt")); string(b) != "copy me" {
		t.Fatal("normal content not copied")
	}
	if _, err = os.Stat(filepath.Join(s.root.Name(), "copy/.gallery-trash")); !os.IsNotExist(err) {
		t.Fatal("copy exposed protected trash")
	}
	s.opMu.Lock()
	err = s.trashItem(r, "child")
	s.opMu.Unlock()
	if err == nil {
		t.Fatal("parent deletion moved another root private trash")
	}
	if _, err = os.Stat(filepath.Join(s.root.Name(), "child/.gallery-trash/nested")); err != nil {
		t.Fatal("protected child changed")
	}
}

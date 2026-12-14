package gallery

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTrashEmptyBatchAndIdempotence(t *testing.T) {
	s, r := trashFixture(t)
	if code, out := trashCall(t, s, r, "trash_empty", nil); code != 200 || out["deleted"] != float64(0) || out["success"] != true {
		t.Fatalf("empty nonexistent bin: %d %v", code, out)
	}
	coreWrite(t, s.root.Name(), "first.txt", "original")
	coreWrite(t, s.root.Name(), "album/nested/photo.txt", "photo")
	coreWrite(t, s.root.Name(), "keep.txt", "keep")
	trashPut(t, s, r, "first.txt")
	trashPut(t, s, r, "album")
	coreWrite(t, s.root.Name(), "first.txt", "replacement")
	outside := filepath.Join(t.TempDir(), "sentinel.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, item := range trashItems(t, s, r) {
		rec := item.(map[string]any)
		if rec["path"] == "album" {
			if err := os.Symlink(outside, filepath.Join(s.root.Name(), trashDirectory, rec["id"].(string), "payload/link")); err != nil {
				t.Fatal(err)
			}
		}
	}
	r, audit := beginRequestAudit(r)
	if code, out := trashCall(t, s, r, "trash_empty", nil); code != 200 || out["deleted"] != float64(2) || out["success"] != true {
		t.Fatalf("empty batch: %d %v", code, out)
	}
	if audit.succeeded != 2 || audit.failed != 0 || len(audit.operations) != 2 {
		t.Fatalf("missing per-item audit: %+v", audit)
	}
	entries, err := os.ReadDir(filepath.Join(s.root.Name(), trashDirectory))
	if err != nil || len(entries) != 0 {
		t.Fatalf("recycle records remain: %v %v", entries, err)
	}
	for name, want := range map[string]string{"first.txt": "replacement", "keep.txt": "keep"} {
		if b, err := os.ReadFile(filepath.Join(s.root.Name(), name)); err != nil || string(b) != want {
			t.Fatalf("live file changed: %s %q %v", name, b, err)
		}
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "outside" {
		t.Fatalf("payload link target changed: %q %v", b, err)
	}
	if code, out := trashCall(t, s, r, "trash_empty", nil); code != 200 || out["deleted"] != float64(0) {
		t.Fatalf("repeat empty: %d %v", code, out)
	}
}

func TestTrashEmptyRequiresTheConfirmedRecords(t *testing.T) {
	s, r := trashFixture(t)
	coreWrite(t, s.root.Name(), "photo.txt", "first version")
	trashPut(t, s, r, "photo.txt")
	_, first := trashCall(t, s, r, "trash_list", nil)
	if code, out := trashCall(t, s, r, "trash_restore", Params{"id": trashID(t, s, r)}); code != http.StatusOK {
		t.Fatalf("restore: %d %v", code, out)
	}
	trashPut(t, s, r, "photo.txt") // Same name and count, but a different deletion.
	if code, out := trashCall(t, s, r, "trash_empty", Params{"snapshot": first["snapshot"]}); code != http.StatusConflict || out["deleted"] != float64(0) {
		t.Fatalf("stale confirmation: %d %v", code, out)
	}
	if got := len(trashItems(t, s, r)); got != 1 {
		t.Fatalf("remaining records: %d", got)
	}
	_, current := trashCall(t, s, r, "trash_list", nil)
	if code, out := trashCall(t, s, r, "trash_empty", Params{"snapshot": current["snapshot"]}); code != http.StatusOK || out["deleted"] != float64(1) {
		t.Fatalf("current confirmation: %d %v", code, out)
	}
	_, empty := trashCall(t, s, r, "trash_list", nil)
	dir := filepath.Join(s.root.Name(), trashDirectory)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if code, out := trashCall(t, s, r, "trash_empty", Params{"snapshot": current["snapshot"]}); code != http.StatusConflict || out["code"] != "trash_changed" || out["deleted"] != float64(0) {
		t.Fatalf("stale confirmation with missing store: %d %v", code, out)
	}
	if code, out := trashCall(t, s, r, "trash_empty", Params{"snapshot": empty["snapshot"]}); code != http.StatusOK || out["deleted"] != float64(0) {
		t.Fatalf("empty confirmation with missing store: %d %v", code, out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("empty operation created storage: %v", err)
	}
}

func TestTrashEmptyOwnerAndPathIsolation(t *testing.T) {
	s, r := trashFixture(t)
	for _, name := range []string{"visible.txt", "blocked.txt", "other.txt", "expired-other.txt"} {
		coreWrite(t, s.root.Name(), name, name)
		trashPut(t, s, r, name)
	}
	paths := map[string]string{}
	for _, item := range trashItems(t, s, r) {
		entry := item.(map[string]any)
		name, id := entry["path"].(string), entry["id"].(string)
		paths[name] = filepath.Join(s.root.Name(), trashDirectory, id, "payload")
		if name != "other.txt" && name != "expired-other.txt" {
			continue
		}
		metadata := filepath.Join(s.root.Name(), trashDirectory, id, "metadata.json")
		b, err := os.ReadFile(metadata)
		if err != nil {
			t.Fatal(err)
		}
		var rec trashRecord
		if err = json.Unmarshal(b, &rec); err != nil {
			t.Fatal(err)
		}
		rec.Owner = "another-user"
		if name == "expired-other.txt" {
			rec.DeletedAt = time.Now().Add(-2 * time.Hour)
			rec.ExpiresAt = time.Now().Add(-time.Hour)
		}
		b, err = json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(metadata, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	state(r).Options["files_exclude"] = `^blocked\.txt$`
	if code, out := trashCall(t, s, r, "trash_empty", nil); code != 200 || out["deleted"] != float64(1) {
		t.Fatalf("scoped empty: %d %v", code, out)
	}
	if _, err := os.Stat(paths["visible.txt"]); !os.IsNotExist(err) {
		t.Fatalf("visible payload remains: %v", err)
	}
	for _, name := range []string{"blocked.txt", "other.txt", "expired-other.txt"} {
		if b, err := os.ReadFile(paths[name]); err != nil || string(b) != name {
			t.Fatalf("ineligible payload changed: %s %q %v", name, b, err)
		}
	}
}

func TestTrashEmptyRejectsInvalidStoreAndCanceledRequest(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		t.Run(map[bool]string{false: "canceled", true: "unknown-content"}[invalid], func(t *testing.T) {
			s, r := trashFixture(t)
			coreWrite(t, s.root.Name(), "retain.txt", "retain")
			trashPut(t, s, r, "retain.txt")
			id := trashID(t, s, r)
			if invalid {
				coreWrite(t, s.root.Name(), trashDirectory+"/operator-file", "do not remove")
			} else {
				ctx, cancel := context.WithCancel(r.Context())
				cancel()
				r = r.WithContext(ctx)
			}
			if code, out := trashCall(t, s, r, "trash_empty", nil); code != 400 || out["success"] != false || out["deleted"] != float64(0) {
				t.Fatalf("unsafe empty response: %d %v", code, out)
			}
			if b, err := os.ReadFile(filepath.Join(s.root.Name(), trashDirectory, id, "payload")); err != nil || string(b) != "retain" {
				t.Fatalf("rejected empty changed payload: %q %v", b, err)
			}
			if invalid {
				if b, err := os.ReadFile(filepath.Join(s.root.Name(), trashDirectory, "operator-file")); err != nil || string(b) != "do not remove" {
					t.Fatalf("unknown content changed: %q %v", b, err)
				}
			}
		})
	}
}

func TestTrashEmptyHTTPPermissionsAndRoot(t *testing.T) {
	cfg := resumeTestConfig(t)
	coreWrite(t, cfg.Root, "admin.txt", "admin original")
	coreWrite(t, cfg.Root, "personal/member.txt", "member original")
	cfg.Users["member"] = map[string]any{"password": "member-test-only", "root": "personal", "allow_all": true}
	for username, options := range map[string]map[string]any{
		"readonly": {"allow_delete": false},
	} {
		options["password"] = "denied-test-only"
		options["allow_all"] = true
		cfg.Users[username] = options
	}
	f := newCoreFixture(t, cfg)
	if code, _ := f.post("trash_empty", nil); code != 401 {
		t.Fatalf("anonymous empty: %d", code)
	}
	f.login("admin", "resumable-test-password")
	resumeCall(f, "delete", map[string]any{"items": operationItems("admin.txt", false)}, 200)
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
		code, body, headers := f.request(method, "/api/trash_empty", nil, map[string]string{"X-Gallery-CSRF": f.token})
		if code != 405 || ((method == http.MethodGet || method == http.MethodHead) && headers.Get("Allow") != "POST") {
			t.Fatalf("method %s: %d %s %v", method, code, body, headers)
		}
	}
	for label, headers := range map[string]map[string]string{
		"missing csrf": {}, "wrong csrf": {"X-Gallery-CSRF": "wrong"},
		"foreign origin": {"X-Gallery-CSRF": f.token, "Origin": "https://unrelated.example"},
		"cross site":     {"X-Gallery-CSRF": f.token, "Sec-Fetch-Site": "cross-site"},
	} {
		if code, body, _ := f.request(http.MethodPost, "/api/trash_empty", nil, headers); code != 403 {
			t.Fatalf("%s: %d %s", label, code, body)
		}
	}
	for _, username := range []string{"readonly"} {
		f.login(username, "denied-test-only")
		if code, body := f.post("trash_empty", nil); code != 403 {
			t.Fatalf("%s empty: %d %s", username, code, body)
		}
	}
	f.login("member", "member-test-only")
	resumeCall(f, "delete", map[string]any{"items": operationItems("member.txt", false)}, 200)
	if out := resumeCall(f, "trash_empty", nil, 200); out["deleted"] != float64(1) {
		t.Fatal(out)
	}
	if out := resumeCall(f, "trash_list", nil, 200); len(out["items"].([]any)) != 0 {
		t.Fatal("scoped user's bin not emptied", out)
	}
	f.login("admin", "resumable-test-password")
	out := resumeCall(f, "trash_list", nil, 200)
	items := out["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["path"] != "admin.txt" {
		t.Fatal("another root's bin changed", out)
	}
	if out = resumeCall(f, "trash_empty", nil, 200); out["deleted"] != float64(1) {
		t.Fatal(out)
	}
}

func TestTrashEmptyDeploymentPermissions(t *testing.T) {
	for _, name := range []string{"trash_enabled", "demo_mode"} {
		t.Run(name, func(t *testing.T) {
			cfg := resumeTestConfig(t)
			cfg.Options[name] = name == "demo_mode"
			f := resumeTestFixture(t, cfg)
			if code, body := f.post("trash_empty", nil); code != 403 {
				t.Fatalf("%s gate: %d %s", name, code, body)
			}
		})
	}
}

func TestTrashEmptyRemovalFailureReportsProgressAndCanRetry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny removal")
	}
	s, r := trashFixture(t)
	for _, name := range []string{"first.txt", "blocked.txt", "last.txt"} {
		coreWrite(t, s.root.Name(), name, name)
		trashPut(t, s, r, name)
	}
	var blockedDir string
	for _, item := range trashItems(t, s, r) {
		rec := item.(map[string]any)
		if rec["path"] == "blocked.txt" {
			blockedDir = filepath.Join(s.root.Name(), trashDirectory, rec["id"].(string))
		}
	}
	if err := os.Chmod(blockedDir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blockedDir, 0700) })
	r, audit := beginRequestAudit(r)
	code, out := trashCall(t, s, r, "trash_empty", nil)
	if code != 400 || out["success"] != false || out["error"] == "" {
		t.Fatalf("removal failure hidden: %d %v", code, out)
	}
	remaining, err := os.ReadDir(filepath.Join(s.root.Name(), trashDirectory))
	if err != nil {
		t.Fatal(err)
	}
	deleted := 3 - len(remaining)
	if out["deleted"] != float64(deleted) || audit.succeeded != deleted || audit.failed != 1 || audit.unattempted != 2-deleted {
		t.Fatalf("inaccurate removal progress: %v audit=%+v remaining=%d", out, audit, len(remaining))
	}
	if b, err := os.ReadFile(filepath.Join(blockedDir, "payload")); err != nil || string(b) != "blocked.txt" {
		t.Fatalf("failed payload changed: %q %v", b, err)
	}
	if err = os.Chmod(blockedDir, 0700); err != nil {
		t.Fatal(err)
	}
	if code, out = trashCall(t, s, r, "trash_empty", nil); code != 200 || out["deleted"] != float64(len(remaining)) {
		t.Fatalf("retry after removal failure: %d %v", code, out)
	}
}

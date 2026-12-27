package gallery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func fingerprintBytes(data []byte) string {
	h := sha256.New()
	for len(data) > 0 {
		n := min(len(data), int(resumeChunkBytes))
		sum := sha256.Sum256(data[:n])
		h.Write(sum[:])
		data = data[n:]
	}
	return hex.EncodeToString(h.Sum(nil))
}
func resumeTestConfig(t *testing.T) Config {
	c := coreConfig(t)
	c.Options["username"] = "admin"
	c.Options["password"] = "resumable-test-password"
	c.Options["allow_all"] = true
	return c
}
func resumeTestFixture(t *testing.T, c Config) *coreFixture {
	f := newCoreFixture(t, c)
	f.login("admin", "resumable-test-password")
	return f
}
func resumeJSON(t *testing.T, status int, b []byte, want int) map[string]any {
	t.Helper()
	if status != want {
		t.Fatalf("HTTP %d want %d: %s", status, want, b)
	}
	var out map[string]any
	if e := json.Unmarshal(b, &out); e != nil {
		t.Fatal(e)
	}
	return out
}
func resumeCall(f *coreFixture, action string, p map[string]any, want int) map[string]any {
	f.t.Helper()
	status, b := f.post(action, p)
	return resumeJSON(f.t, status, b, want)
}
func resumeInitTest(f *coreFixture, name string, data []byte) string {
	f.t.Helper()
	out := resumeCall(f, "upload_init", map[string]any{"filename": name, "size": len(data), "fingerprint": fingerprintBytes(data), "fingerprint_algorithm": resumeFingerprintAlgorithm}, 200)
	return out["id"].(string)
}
func resumeChunkTest(f *coreFixture, id string, offset int64, data []byte, want int) map[string]any {
	f.t.Helper()
	r, e := http.NewRequest("POST", f.server.URL+"/api/upload_chunk?id="+id+"&offset="+strconv.FormatInt(offset, 10), bytes.NewReader(data))
	if e != nil {
		f.t.Fatal(e)
	}
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("X-Gallery-CSRF", f.token)
	resp, e := f.client.Do(r)
	if e != nil {
		f.t.Fatal(e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(resp.Body)
	if e != nil {
		f.t.Fatal(e)
	}
	return resumeJSON(f.t, resp.StatusCode, b, want)
}
func resumeEditRecord(t *testing.T, f *coreFixture, id string, edit func(*resumeRecord, *os.Root)) {
	t.Helper()
	store, e := f.app.openResumeStore()
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	dir, e := openResumeRecord(store, id)
	if e != nil {
		t.Fatal(e)
	}
	defer dir.Close()
	rec, e := readResumeRecord(dir, id)
	if e != nil {
		t.Fatal(e)
	}
	edit(rec, dir)
	if e = writeResumeRecord(dir, rec); e != nil {
		t.Fatal(e)
	}
}
func resumeDirectRequest(f *coreFixture, body io.Reader) *http.Request {
	r := httptest.NewRequest("POST", "/api/upload_chunk", body)
	r.Header.Set("Content-Type", "application/octet-stream")
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, &requestState{FS: f.app.root, Options: f.cfg.Options, Username: "admin", Authenticated: true}))
}

func TestResumableRestartAndIdempotentCompletion(t *testing.T) {
	c := resumeTestConfig(t)
	f := resumeTestFixture(t, c)
	data := []byte("first block, then second block")
	id := resumeInitTest(f, "resumed.txt", data)
	if out := resumeChunkTest(f, id, 0, data[:9], 200); out["offset"] != float64(9) {
		t.Fatal(out)
	}
	// A process interruption can leave an unacknowledged tail; only durable offsets survive.
	payload := filepath.Join(c.Root, resumeDirectory, id, "data")
	file, e := os.OpenFile(payload, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	file.WriteString("unacknowledged tail")
	file.Close()
	f.server.Close()
	f.app.Close()
	f = resumeTestFixture(t, c)
	out := resumeCall(f, "upload_status", map[string]any{"id": id}, 200)
	if out["offset"] != float64(9) {
		t.Fatal(out)
	}
	info, e := os.Stat(payload)
	if e != nil || info.Size() != 9 {
		t.Fatalf("recovered size: %v %v", info, e)
	}
	resumeChunkTest(f, id, 9, data[9:], 200)
	first := resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	second := resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	published, err := os.Stat(filepath.Join(c.Root, "resumed.txt"))
	if err != nil || first["file_id"] != uploadedFileIdentity(f.app.root.Name(), published) || first["file_id"] != second["file_id"] {
		t.Fatalf("completion lost uploaded file identity: %v %v", first, err)
	}
	if first["path"] != "resumed.txt" || second["path"] != first["path"] || second["completed"] != true {
		t.Fatal(first, second)
	}
	got, e := os.ReadFile(filepath.Join(c.Root, "resumed.txt"))
	if e != nil || !bytes.Equal(got, data) {
		t.Fatalf("contents %q: %v", got, e)
	}
	for _, name := range []string{"data", "receipt"} {
		if _, e = os.Stat(filepath.Join(c.Root, resumeDirectory, id, name)); !errors.Is(e, os.ErrNotExist) {
			t.Fatalf("completed payload retained: %s %v", name, e)
		}
	}
	if _, e = os.Stat(filepath.Join(c.Root, ".gallery-resume-"+id)); !errors.Is(e, os.ErrNotExist) {
		t.Fatalf("staging retained: %v", e)
	}
	// Deleted files must not be resurrected by an old completion retry, including after restart.
	if e = os.Remove(filepath.Join(c.Root, "resumed.txt")); e != nil {
		t.Fatal(e)
	}
	f.server.Close()
	f.app.Close()
	f = resumeTestFixture(t, c)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	if _, e = os.Stat(filepath.Join(c.Root, "resumed.txt")); !errors.Is(e, os.ErrNotExist) {
		t.Fatalf("resurrected completed upload: %v", e)
	}
}

func TestResumableInitializationRetryPreservesReservation(t *testing.T) {
	c := resumeTestConfig(t)
	c.Options["upload_resume_max_bytes"] = 6
	c.Users["member"] = map[string]any{"password": "member-test-password", "allow_all": true}
	coreWrite(t, c.Root, "album/existing.txt", "existing")
	f := resumeTestFixture(t, c)
	f.login("member", "member-test-password")
	data := []byte("abcdef")
	id := randomID()
	request := map[string]any{"id": id, "filename": "image.bin", "size": len(data), "fingerprint": fingerprintBytes(data), "fingerprint_algorithm": resumeFingerprintAlgorithm}
	if out := resumeCall(f, "upload_init", request, 200); out["id"] != id {
		t.Fatal(out)
	}
	resumeChunkTest(f, id, 0, data[:3], 200)
	for key, value := range map[string]any{"filename": "other.bin", "dir": "album", "relativePath": "album/image.bin", "size": 4, "fingerprint": fingerprintBytes([]byte("ABCDEF"))} {
		changed := maps.Clone(request)
		changed[key] = value
		resumeCall(f, "upload_init", changed, 409)
	}
	f.login("admin", "resumable-test-password")
	resumeCall(f, "upload_init", request, 404)
	f.login("member", "member-test-password")
	if out := resumeCall(f, "upload_init", request, 200); out["id"] != id || out["offset"] != float64(3) {
		t.Fatal(out)
	}
	resumeChunkTest(f, id, 3, data[3:], 200)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	if out := resumeCall(f, "upload_init", request, 200); out["completed"] != true || out["path"] != "image.bin" {
		t.Fatal(out)
	}
	f.server.Close()
	f.app.Close()
	c.Users["member"]["root"] = "album"
	f = resumeTestFixture(t, c)
	f.login("member", "member-test-password")
	resumeCall(f, "upload_init", request, 404)
}

func TestResumableLimitsOffsetsFingerprintsAndCancellation(t *testing.T) {
	c := resumeTestConfig(t)
	c.Options["upload_max_filesize"] = 1024
	c.Options["max_request_bytes"] = 4096
	c.Options["upload_resume_max_bytes"] = 100
	f := resumeTestFixture(t, c)
	data := []byte("correct bytes")
	id := resumeInitTest(f, "one.txt", data)
	resumeChunkTest(f, id, 1, data, 409)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 409)
	resumeChunkTest(f, id, 0, append(data, 'x'), 413)
	if out := resumeCall(f, "upload_status", map[string]any{"id": id}, 200); out["offset"] != float64(0) {
		t.Fatal(out)
	}
	resumeChunkTest(f, id, 0, bytes.Repeat([]byte("x"), len(data)), 200)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 422)
	resumeCall(f, "upload_cancel", map[string]any{"id": id}, 200)
	resumeCall(f, "upload_status", map[string]any{"id": id}, 404)
	p := map[string]any{"filename": "large.txt", "size": 1025, "fingerprint": fingerprintBytes(nil), "fingerprint_algorithm": resumeFingerprintAlgorithm}
	resumeCall(f, "upload_init", p, 413)
	p["size"] = 101
	resumeCall(f, "upload_init", p, 503)
	p["size"] = 60
	one := resumeCall(f, "upload_init", p, 200)["id"].(string)
	resumeCall(f, "upload_init", p, 503)
	resumeCall(f, "upload_cancel", map[string]any{"id": one}, 200)
	resumeCall(f, "upload_init", p, 200)
	// The effective request limit also caps the whole file, not just each chunk.
	c = resumeTestConfig(t)
	c.Options["max_request_bytes"] = 1024
	c.Options["upload_max_filesize"] = 8192
	f = resumeTestFixture(t, c)
	p["size"] = 1025
	resumeCall(f, "upload_init", p, 413)
}

func TestResumableOwnershipPermissionsAndHiddenStorage(t *testing.T) {
	c := resumeTestConfig(t)
	coreWrite(t, c.Root, "scope/existing.txt", "test")
	c.Users["other"] = map[string]any{"password": "other-test-password", "allow_all": true}
	c.Users["scoped"] = map[string]any{"password": "scoped-test-password", "root": "scope", "allow_all": true}
	c.Users["viewer"] = map[string]any{"password": "viewer-test-password"}
	f := resumeTestFixture(t, c)
	id := resumeInitTest(f, "secret.txt", []byte("secret"))
	resumeChunkTest(f, id, 0, []byte("secret"), 200)
	for _, target := range []string{"/" + resumeDirectory + "/" + id + "/data", "/api/download?file=" + resumeDirectory + "/" + id + "/data"} {
		status, b, _ := f.request("GET", target, nil, nil)
		if status == 200 || bytes.Contains(b, []byte("secret")) {
			t.Fatalf("private staging exposed: %d %s", status, b)
		}
	}
	for _, user := range []string{"other", "scoped"} {
		f.login(user, user+"-test-password")
		for _, action := range []string{"upload_status", "upload_complete", "upload_cancel", "upload_ack"} {
			resumeCall(f, action, map[string]any{"id": id}, 404)
		}
		resumeChunkTest(f, id, 0, []byte("secret"), 404)
	}
	f.login("scoped", "scoped-test-password")
	scoped := resumeInitTest(f, "own.txt", []byte("own"))
	resumeChunkTest(f, scoped, 0, []byte("own"), 200)
	resumeCall(f, "upload_complete", map[string]any{"id": scoped}, 200)
	if data, e := os.ReadFile(filepath.Join(c.Root, "scope", "own.txt")); e != nil || string(data) != "own" {
		t.Fatalf("scoped commit %q %v", data, e)
	}
	f.login("viewer", "viewer-test-password")
	resumeCall(f, "upload_status", map[string]any{"id": id}, 403)
	resumeCall(f, "upload_ack", map[string]any{"id": id}, 403)
	f.login("admin", "resumable-test-password")
	// A new root for the same account cannot inherit an old root's upload.
	resumeEditRecord(t, f, id, func(rec *resumeRecord, _ *os.Root) { rec.Root = "scope" })
	resumeCall(f, "upload_status", map[string]any{"id": id}, 404)
}

type resumeBrokenReader struct{ done bool }

func (b *resumeBrokenReader) Read(p []byte) (int, error) {
	if b.done {
		return 0, io.ErrUnexpectedEOF
	}
	b.done = true
	return copy(p, "partial"), nil
}
func TestResumableInterruptedChunkRollsBack(t *testing.T) {
	f := resumeTestFixture(t, resumeTestConfig(t))
	id := resumeInitTest(f, "partial.txt", []byte("partial final"))
	r := resumeDirectRequest(f, &resumeBrokenReader{})
	r.ContentLength = -1
	_, err := f.app.resumeExisting(httptest.NewRecorder(), r, "upload_chunk", Params{"id": id, "offset": "0"})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error %v", err)
	}
	out := resumeCall(f, "upload_status", map[string]any{"id": id}, 200)
	if out["offset"] != float64(0) {
		t.Fatal(out)
	}
	info, err := os.Stat(filepath.Join(f.cfg.Root, resumeDirectory, id, "data"))
	if err != nil || info.Size() != 0 {
		t.Fatalf("partial bytes retained: %v %v", info, err)
	}
	resumeChunkTest(f, id, 0, []byte("partial final"), 200)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
}

type resumeBlockingReader struct {
	start  chan struct{}
	finish chan struct{}
	once   sync.Once
}

func (b *resumeBlockingReader) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.start); <-b.finish })
	return 0, io.ErrUnexpectedEOF
}
func TestResumableConcurrentChunksDoNotHoldOperationLock(t *testing.T) {
	f := resumeTestFixture(t, resumeTestConfig(t))
	id := resumeInitTest(f, "concurrent.txt", []byte("payload"))
	body := &resumeBlockingReader{start: make(chan struct{}), finish: make(chan struct{})}
	r := resumeDirectRequest(f, body)
	done := make(chan error, 1)
	go func() {
		_, err := f.app.resumeExisting(httptest.NewRecorder(), r, "upload_chunk", Params{"id": id, "offset": "0"})
		done <- err
	}()
	<-body.start
	resumeChunkTest(f, id, 0, []byte("payload"), 409)
	if !f.app.opMu.TryLock() {
		close(body.finish)
		<-done
		t.Fatal("network read held global operation mutex")
	}
	f.app.opMu.Unlock()
	// A different upload can reserve space while this one's network read is idle.
	resumeInitTest(f, "other.txt", []byte("other"))
	close(body.finish)
	if err := <-done; !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestResumableCrashCommitRecovery(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(strconv.FormatBool(committed), func(t *testing.T) {
			c := resumeTestConfig(t)
			f := resumeTestFixture(t, c)
			data := []byte("commit window")
			id := resumeInitTest(f, "crash.txt", data)
			resumeChunkTest(f, id, 0, data, 200)
			resumeEditRecord(t, f, id, func(rec *resumeRecord, dir *os.Root) {
				rec.State = "prepared"
				rec.Destination = "crash.txt"
				rec.Temporary = ".gallery-resume-" + id
				if err := dir.Link("data", "receipt"); err != nil {
					t.Fatal(err)
				}
				if err := f.app.root.Link(filepath.ToSlash(filepath.Join(resumeDirectory, id, "data")), rec.Temporary); err != nil {
					t.Fatal(err)
				}
				if committed {
					if err := f.app.root.Rename(rec.Temporary, rec.Destination); err != nil {
						t.Fatal(err)
					}
				}
			})
			f.server.Close()
			f.app.Close()
			f = resumeTestFixture(t, c)
			out := resumeCall(f, "upload_status", map[string]any{"id": id}, 200)
			if out["completed"] != committed {
				t.Fatal(out)
			}
			resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
			entries, err := os.ReadDir(c.Root)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), "crash") {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("duplicate commit: %v", entries)
			}
		})
	}
}

func TestResumableExpirationCleanupAndReleasedCapacity(t *testing.T) {
	c := resumeTestConfig(t)
	c.Options["upload_resume_max_bytes"] = 8
	f := resumeTestFixture(t, c)
	// Completion releases both the active slot and declared-byte reservation.
	for i := 0; i < resumeMaximumPerAccount+2; i++ {
		id := resumeInitTest(f, strconv.Itoa(i)+".txt", []byte("12345678"))
		resumeChunkTest(f, id, 0, []byte("12345678"), 200)
		resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	}
	id := resumeInitTest(f, "expired.txt", []byte("12345678"))
	resumeEditRecord(t, f, id, func(rec *resumeRecord, _ *os.Root) { rec.Expires = time.Now().Add(-time.Hour).Unix() })
	resumeCall(f, "upload_status", map[string]any{"id": id}, 410)
	if err := f.app.cleanupResumableUploads(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.Root, resumeDirectory, id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	resumeInitTest(f, "after.txt", []byte("12345678"))
	// Reclaim a crash before an initial manifest was ever acknowledged.
	orphan := strings.Repeat("a", 64)
	root := filepath.Join(c.Root, resumeDirectory, orphan)
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.app.cleanupResumableUploads(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unacknowledged orphan retained", err)
	}
}

func TestResumableChunkBoundaryAndEmptyFiles(t *testing.T) {
	f := resumeTestFixture(t, resumeTestConfig(t))
	data := bytes.Repeat([]byte("x"), int(resumeChunkBytes)+73)
	id := resumeInitTest(f, "boundary.txt", data)
	resumeChunkTest(f, id, 0, data, 413)
	resumeChunkTest(f, id, 0, data[:resumeChunkBytes], 200)
	resumeChunkTest(f, id, resumeChunkBytes, data[resumeChunkBytes:], 200)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	got, err := os.ReadFile(filepath.Join(f.cfg.Root, "boundary.txt"))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("block fingerprint mismatch", err)
	}
	id = resumeInitTest(f, "empty.txt", nil)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	info, err := os.Stat(filepath.Join(f.cfg.Root, "empty.txt"))
	if err != nil || info.Size() != 0 {
		t.Fatal(info, err)
	}
}

func TestResumableAdmissionConcurrentAndGlobalLimits(t *testing.T) {
	c := resumeTestConfig(t)
	for i := 0; i < 4; i++ {
		c.Users["user"+strconv.Itoa(i)] = map[string]any{"password": "other-test-password", "allow_all": true}
	}
	f := resumeTestFixture(t, c)
	p := map[string]any{"filename": "reserved.txt", "size": 1, "fingerprint": fingerprintBytes([]byte("x")), "fingerprint_algorithm": resumeFingerprintAlgorithm}
	statuses := make(chan int, 12)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); status, _ := f.post("upload_init", p); statuses <- status }()
	}
	wg.Wait()
	close(statuses)
	accepted, denied := 0, 0
	for status := range statuses {
		if status == 200 {
			accepted++
		} else if status == 429 {
			denied++
		} else {
			t.Fatalf("unexpected status %d", status)
		}
	}
	if accepted != resumeMaximumPerAccount || denied != 4 {
		t.Fatalf("admission race: accepted=%d denied=%d", accepted, denied)
	}
	for i := 0; i < 3; i++ {
		f.login("user"+strconv.Itoa(i), "other-test-password")
		for j := 0; j < resumeMaximumPerAccount; j++ {
			resumeCall(f, "upload_init", p, 200)
		}
	}
	f.login("user3", "other-test-password")
	resumeCall(f, "upload_init", p, 429)
}

func TestResumableRechecksTypeCSRFAndTargetPermissions(t *testing.T) {
	c := resumeTestConfig(t)
	c.Options["upload_allowed_file_types"] = ".txt"
	coreWrite(t, c.Root, "sub/existing.txt", "test")
	f := resumeTestFixture(t, c)
	id := resumeInitTest(f, "blocked.exe", []byte("test"))
	resumeChunkTest(f, id, 0, []byte("test"), 200)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 400)
	req, err := http.NewRequest("POST", f.server.URL+"/api/upload_chunk?id="+id+"&offset=0", strings.NewReader("test"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal("missing CSRF accepted", resp.StatusCode)
	}
	id = resumeCall(f, "upload_init", map[string]any{"dir": "sub", "filename": "pending.txt", "size": 4, "fingerprint": fingerprintBytes([]byte("test")), "fingerprint_algorithm": resumeFingerprintAlgorithm}, 200)["id"].(string)
	if err = os.Rename(filepath.Join(c.Root, "sub"), filepath.Join(c.Root, "moved")); err != nil {
		t.Fatal(err)
	}
	resumeCall(f, "upload_status", map[string]any{"id": id}, 400)
	// Cancellation remains possible for the authenticated owner after a target disappears.
	resumeCall(f, "upload_cancel", map[string]any{"id": id}, 200)
}

func TestResumableCleanupFailureKeepsReservation(t *testing.T) {
	c := resumeTestConfig(t)
	c.Options["upload_resume_max_bytes"] = 7
	f := resumeTestFixture(t, c)
	id := resumeInitTest(f, "kept.txt", []byte("payload"))
	resumeEditRecord(t, f, id, func(rec *resumeRecord, _ *os.Root) { rec.Temporary = ".gallery-resume-" + id })
	// A foreign non-empty directory cannot be unlinked as our staging hard link.
	// Cleanup must fail closed before deleting the manifest or refunding storage.
	coreWrite(t, c.Root, ".gallery-resume-"+id+"/foreign", "preserve")
	resumeCall(f, "upload_cancel", map[string]any{"id": id}, 400)
	if _, err := os.Stat(filepath.Join(c.Root, resumeDirectory, id, "record.json")); err != nil {
		t.Fatal("reservation lost after cleanup failure", err)
	}
	p := map[string]any{"filename": "second.txt", "size": 1, "fingerprint": fingerprintBytes([]byte("x")), "fingerprint_algorithm": resumeFingerprintAlgorithm}
	resumeCall(f, "upload_init", p, 503)
	if data, err := os.ReadFile(filepath.Join(c.Root, ".gallery-resume-"+id, "foreign")); err != nil || string(data) != "preserve" {
		t.Fatal("foreign directory damaged", err)
	}
}

func TestResumableCompletionReceiptCapacityIsBounded(t *testing.T) {
	c := resumeTestConfig(t)
	f := resumeTestFixture(t, c)
	id := resumeInitTest(f, "pending.txt", nil)
	resumeCall(f, "upload_ack", map[string]any{"id": id}, 409)
	store, err := f.app.openResumeStore()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var receipts []string
	for i := 1; i < resumeMaximumReceipts; i++ {
		rec := &resumeRecord{Format: 1, ID: randomID(), Owner: "admin", Root: ".", Filename: "done.txt", Fingerprint: fingerprintBytes(nil), Algorithm: resumeFingerprintAlgorithm, Expires: time.Now().Add(time.Hour).Unix(), State: "complete", Destination: "done.txt"}
		if err = store.Mkdir(rec.ID, 0700); err != nil {
			t.Fatal(err)
		}
		dir, e := openResumeRecord(store, rec.ID)
		if e != nil {
			t.Fatal(e)
		}
		err = writeResumeRecord(dir, rec)
		dir.Close()
		if err != nil {
			t.Fatal(err)
		}
		receipts = append(receipts, rec.ID)
	}
	p := map[string]any{"filename": "new.txt", "size": 0, "fingerprint": fingerprintBytes(nil), "fingerprint_algorithm": resumeFingerprintAlgorithm}
	resumeCall(f, "upload_init", p, 429)
	// Finishing an already reserved upload does not need another receipt slot.
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	// Losing the completion response cannot make this receipt eligible for eviction.
	resumeCall(f, "upload_init", p, 429)
	ack := resumeCall(f, "upload_ack", map[string]any{"id": id}, 200)
	if ack["acknowledged"] != true {
		t.Fatal(ack)
	}
	resumeCall(f, "upload_ack", map[string]any{"id": id}, 200)
	f.server.Close()
	f.app.Close()
	f = resumeTestFixture(t, c)
	out := resumeCall(f, "upload_status", map[string]any{"id": id}, 200)
	if out["acknowledged"] != true {
		t.Fatal("acknowledgment not durable", out)
	}
	resumeCall(f, "upload_init", p, 200)
	resumeCall(f, "upload_status", map[string]any{"id": id}, 404)
	if _, err = os.Stat(filepath.Join(c.Root, "pending.txt")); err != nil {
		t.Fatal("receipt eviction deleted final file", err)
	}
	// All unacknowledged receipts remain available after making room for new work.
	resumeCall(f, "upload_status", map[string]any{"id": receipts[0]}, 200)
	resumeCall(f, "upload_init", p, 429)
	// Acknowledgment order, not random directory ordering, controls eviction.
	for index, old := range receipts[:2] {
		resumeCall(f, "upload_ack", map[string]any{"id": old}, 200)
		resumeEditRecord(t, f, old, func(rec *resumeRecord, _ *os.Root) { rec.AcknowledgedAt = int64(index + 1) })
	}
	resumeCall(f, "upload_init", p, 200)
	resumeCall(f, "upload_status", map[string]any{"id": receipts[0]}, 404)
	resumeCall(f, "upload_status", map[string]any{"id": receipts[1]}, 200)
	resumeCall(f, "upload_init", p, 200)
	resumeCall(f, "upload_status", map[string]any{"id": receipts[1]}, 404)
}

func TestResumableAcknowledgmentDoesNotDependOnLaterDirectoryChanges(t *testing.T) {
	c := resumeTestConfig(t)
	coreWrite(t, c.Root, "sub/existing.txt", "existing")
	f := resumeTestFixture(t, c)
	id := resumeCall(f, "upload_init", map[string]any{"dir": "sub", "filename": "finished.txt", "size": 0, "fingerprint": fingerprintBytes(nil), "fingerprint_algorithm": resumeFingerprintAlgorithm}, 200)["id"].(string)
	resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
	if err := os.Rename(filepath.Join(c.Root, "sub"), filepath.Join(c.Root, "moved")); err != nil {
		t.Fatal(err)
	}
	out := resumeCall(f, "upload_ack", map[string]any{"id": id}, 200)
	if out["acknowledged"] != true {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(c.Root, "moved", "finished.txt")); err != nil {
		t.Fatal("acknowledgment affected final file", err)
	}
}

package gallery

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMagnetLinks(t *testing.T) {
	for _, test := range []struct {
		raw   string
		valid bool
	}{
		{"magnet:?xt=urn:btih:" + strings.Repeat("aa", 20) + "&dn=旅行&tr=udp://tracker.example:80", true},
		{"magnet:?xt=urn:btih:" + strings.Repeat("A", 32), true},
		{"magnet:?xt=urn:btmh:1220" + strings.Repeat("01", 32), false},
		{"https://example.org/download", false},
		{"magnet:?xt=urn:btih:" + strings.Repeat("a", 40) + "&tr=https://tracker.example/" + strings.Repeat("旅", 4000), false},
		{"magnet:?xt=urn:btih:" + strings.Repeat("Z", 40), false},
		{"magnet:?xt=urn:btih:" + strings.Repeat("A", 32) + "&xt=urn:btih:" + strings.Repeat("B", 32), false},
	} {
		uri, hash, _, err := parseMagnet(test.raw)
		if (err == nil) != test.valid {
			t.Fatalf("valid=%v: %v", test.valid, err)
		}
		if test.valid {
			canonical, rehashed, _, err := parseMagnet(uri)
			if err != nil || canonical != uri || rehashed != hash || len(hash) != 40 {
				t.Fatal("magnet normalization did not round-trip")
			}
		}
	}
}

type controlledMagnet struct {
	stage   string
	uri     string
	finish  chan error
	update  func(magnetProgress)
	prepare magnetPrepare
}

func magnetFixture(t *testing.T) (*coreFixture, chan controlledMagnet) {
	t.Helper()
	// Supply a deterministic engine without contacting the network.
	t.Setenv("PATH", t.TempDir())
	c := coreConfig(t)
	c.Options["username"], c.Options["password"] = "admin", "admin-test"
	c.Users["uploader"] = map[string]any{"password": "upload-test", "allow_upload": true}
	f := newCoreFixture(t, c)
	started := make(chan controlledMagnet, magnetConcurrency)
	runner := func(ctx context.Context, uri, stage string, update func(magnetProgress), prepare magnetPrepare) error {
		job := controlledMagnet{stage: stage, uri: uri, finish: make(chan error), update: update, prepare: prepare}
		update(magnetProgress{completed: 3, total: 7})
		started <- job
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-job.finish:
			if err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(stage, "封面.png"), []byte("example"), 0600); err != nil {
			return err
		}
		update(magnetProgress{completed: 7, total: 7})
		return nil
	}
	var err error
	f.app.magnets, err = newMagnetQueue(f.app, runner)
	if err != nil {
		t.Fatal(err)
	}
	return f, started
}

func addMagnetTest(t *testing.T, f *coreFixture, n int, dir string) magnetTask {
	t.Helper()
	link := fmt.Sprintf("magnet:?xt=urn:btih:%040x&tr=https://tracker.example/private-token", n)
	status, b := f.post("magnet_add", Params{"magnet": link, "dir": dir})
	var resp struct{ Task magnetTask }
	if status != 200 || json.Unmarshal(b, &resp) != nil || resp.Task.ID == "" {
		t.Fatalf("add: %d %s", status, b)
	}
	if strings.Contains(string(b), "private-token") {
		t.Fatal("tracker exposed")
	}
	return resp.Task
}
func nextMagnetTest(t *testing.T, c chan controlledMagnet) controlledMagnet {
	t.Helper()
	select {
	case job := <-c:
		return job
	case <-time.After(4 * time.Second):
		t.Fatal("engine did not start")
		return controlledMagnet{}
	}
}
func awaitMagnetTest(t *testing.T, f *coreFixture, id, want string) publicMagnetTask {
	t.Helper()
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		status, b := f.post("magnet_list", Params{})
		var resp struct{ Tasks []publicMagnetTask }
		if status != 200 || json.Unmarshal(b, &resp) != nil || strings.Contains(string(b), "private-token") {
			t.Fatalf("list: %d %s", status, b)
		}
		for _, task := range resp.Tasks {
			if task.ID == id && task.Status == want {
				return task
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("task never reached %s", want)
	return publicMagnetTask{}
}
func TestMagnetProgressMeasurementsAreLiveOnly(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	task := addMagnetTest(t, f, 1, "")
	engine := nextMagnetTest(t, started)
	if got := awaitMagnetTest(t, f, task.ID, "downloading"); got.MetadataConnections != nil {
		t.Fatal("reported peers before any metadata connection sample")
	}
	for _, count := range []int{0, 2} {
		engine.update(magnetProgress{metadataConnections: &count})
		got := awaitMagnetTest(t, f, task.ID, "downloading")
		if got.MetadataConnections == nil || *got.MetadataConnections != count || got.Completed != 3 || got.Total != 7 {
			t.Fatalf("metadata overwrote payload progress or lost its sample: %+v", got)
		}
	}
	for _, rate := range []int64{0, 2048} {
		payloadPeers := 1
		engine.update(magnetProgress{completed: 5, total: 7, downloadBytesPerSecond: &rate, transferConnections: &payloadPeers})
		got := awaitMagnetTest(t, f, task.ID, "downloading")
		if got.MetadataConnections != nil || got.Completed != 5 || got.DownloadBytesPerSecond == nil || *got.DownloadBytesPerSecond != rate ||
			got.TransferConnections == nil || *got.TransferConnections != payloadPeers {
			t.Fatalf("payload progress lost its measured rate or retained metadata peers: %+v", got)
		}
	}
	// The two running engines have a payload rate and a metadata connection
	// count, respectively. Saving another job must persist neither.
	addMagnetTest(t, f, 2, "")
	metadata := nextMagnetTest(t, started)
	peers := 2
	metadata.update(magnetProgress{metadataConnections: &peers})
	addMagnetTest(t, f, 3, "")
	saved, err := os.ReadFile(filepath.Join(f.cfg.Root, magnetDirectory, "queue.json"))
	if err != nil || strings.Contains(string(saved), "metadata_connections") || strings.Contains(string(saved), "download_bytes_per_second") || strings.Contains(string(saved), "transfer_connections") {
		t.Fatalf("live sample was saved, or could not read catalog: %v", err)
	}
	zero := 0
	engine.update(magnetProgress{metadataConnections: &zero})
	if got := awaitMagnetTest(t, f, task.ID, "downloading"); got.DownloadBytesPerSecond != nil || got.TransferConnections != nil {
		t.Fatal("metadata discovery retained a previous payload rate")
	}
	engine.finish <- errors.New("stopped before fetching metadata")
	if got := awaitMagnetTest(t, f, task.ID, "failed"); got.MetadataConnections != nil {
		t.Fatal("failed task reported live connections")
	}
	close(nextMagnetTest(t, started).finish)
	if status, _ := f.post("magnet_retry", Params{"id": task.ID}); status != 200 {
		t.Fatalf("retry returned %d", status)
	}
	retry := nextMagnetTest(t, started)
	if got := awaitMagnetTest(t, f, task.ID, "downloading"); got.MetadataConnections != nil {
		t.Fatal("retry reused the prior engine's connection count")
	}
	close(retry.finish)
	if got := awaitMagnetTest(t, f, task.ID, "done"); got.MetadataConnections != nil {
		t.Fatal("completed task reported live connections")
	}
}

func TestMagnetPayloadNameImprovesOnlyUnnamedTasks(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	for _, tc := range []struct{ suffix, want string }{
		{"", "海边短片.mp4"},
		{"&dn=旅行精选", "旅行精选"},
	} {
		link := "magnet:?xt=urn:btih:" + strings.Repeat("a", 40) + tc.suffix
		status, body := f.post("magnet_add", Params{"magnet": link})
		var response struct{ Task magnetTask }
		if status != http.StatusOK || json.Unmarshal(body, &response) != nil {
			t.Fatalf("add failed: %d", status)
		}
		id := response.Task.ID
		engine := nextMagnetTest(t, started)
		for _, invalid := range []string{"/private/staging", "../bad", strings.Repeat("x", 513)} {
			engine.update(magnetProgress{completed: 1, total: 7, name: invalid})
			if got := awaitMagnetTest(t, f, id, "downloading"); got.Name != response.Task.Name {
				t.Fatalf("unexpected name %q for invalid payload name", got.Name)
			}
		}
		engine.update(magnetProgress{completed: 3, total: 7, name: "海边短片.mp4"})
		if got := awaitMagnetTest(t, f, id, "downloading"); got.Name != tc.want {
			t.Fatalf("transfer name %q, want %q", got.Name, tc.want)
		}
		engine.finish <- errors.New("test interruption")
		awaitMagnetTest(t, f, id, "failed")
		status, body = f.post("magnet_retry", Params{"id": id})
		if status != 200 || json.Unmarshal(body, &response) != nil || response.Task.Name != tc.want {
			t.Fatal("retry lost task name")
		}
		next := nextMagnetTest(t, started)
		close(next.finish)
		result := awaitMagnetTest(t, f, id, "done")
		if result.Result == nil || result.Name != filepath.Base(result.Result.Path) {
			t.Fatal("completed task should use the actual imported filename")
		}
	}
}

// With one download already running, keep every other worker busy.
func fillRemainingMagnetSlots(t *testing.T, f *coreFixture, started chan controlledMagnet) []magnetTask {
	t.Helper()
	others := make([]magnetTask, magnetConcurrency-1)
	for i := range others {
		others[i] = addMagnetTest(t, f, 1000+i, "")
		if job := nextMagnetTest(t, started); filepath.Base(job.stage) != others[i].ID {
			t.Fatal("unexpected download while filling the queue")
		}
	}
	return others
}

func TestMagnetQueueAPI(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("uploader", "upload-test")
	if shareOptions(t, f, "dir", "")["magnet_download_enabled"] != false {
		t.Fatal("account with upload access can see the administrator's downloader")
	}
	if status, _ := f.post("magnet_list", Params{}); status != 403 {
		t.Fatal(status)
	}
	f.login("admin", "admin-test")
	if shareOptions(t, f, "dir", "")["magnet_download_enabled"] != true {
		t.Fatal("administrator cannot see the installed downloader")
	}
	if status, _, _ := f.request("GET", "/api/magnet_add", nil, nil); status != 405 {
		t.Fatal(status)
	}
	if status, _, _ := f.request("POST", "/api/magnet_cancel", Params{"id": "x"}, nil); status != 403 {
		t.Fatal(status)
	}
	if status, _ := f.post("magnet_add", Params{"magnet": "https://example.org"}); status != 400 {
		t.Fatal(status)
	}
	if status, _ := f.post("magnet_add", Params{"dir": "不存在", "magnet": "magnet:?xt=urn:btih:" + strings.Repeat("a", 40)}); status != 400 {
		t.Fatal(status)
	}
	if err := os.Mkdir(filepath.Join(f.cfg.Root, "周末"), 0755); err != nil {
		t.Fatal(err)
	}
	coreWrite(t, f.cfg.Root, "周末/封面.png", "original")
	first := addMagnetTest(t, f, 1, "周末")
	active := nextMagnetTest(t, started)
	if status, body := f.post("files", Params{"dir": ""}); status != 200 || strings.Contains(string(body), magnetDirectory) {
		t.Fatalf("private staging visible in album listing (status %d)", status)
	}
	if dupe := addMagnetTest(t, f, 1, "周末"); dupe.ID != first.ID {
		t.Fatal("duplicate started")
	}
	others := fillRemainingMagnetSlots(t, f, started)
	queued := addMagnetTest(t, f, 3, "周末")
	awaitMagnetTest(t, f, queued.ID, "waiting")
	if status, _ := f.post("magnet_cancel", Params{"id": queued.ID}); status != 200 {
		t.Fatal(status)
	}
	if status, _ := f.post("magnet_cancel", Params{"id": others[0].ID}); status != 200 {
		t.Fatal(status)
	}
	close(active.finish)
	result := awaitMagnetTest(t, f, first.ID, "done")
	if result.Name != "封面-2.png" || result.Completed != 7 || result.Result == nil ||
		*result.Result != (Item{Path: "周末/封面-2.png"}) {
		t.Fatalf("unexpected completion: %+v", result)
	}
	data, err := os.ReadFile(filepath.Join(f.cfg.Root, result.Result.Path))
	if err != nil || string(data) != "example" {
		t.Fatal(err)
	}
	awaitMagnetTest(t, f, others[0].ID, "cancelled")
	awaitMagnetTest(t, f, queued.ID, "cancelled")
	if again := addMagnetTest(t, f, 3, "周末"); again.ID == queued.ID {
		t.Fatal("cancelled job could not be re-added")
	}
}

func TestMagnetSavingState(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	first := addMagnetTest(t, f, 1, "")
	active := nextMagnetTest(t, started)
	func() {
		// Keep publication pending so we can query the task after the engine has finished.
		f.app.opMu.Lock()
		defer f.app.opMu.Unlock()
		close(active.finish)
		saving := awaitMagnetTest(t, f, first.ID, "saving")
		if saving.Completed != 7 || saving.Total != 7 || saving.Retryable {
			t.Fatalf("unexpected saving task: %+v", saving)
		}
		if dupe := addMagnetTest(t, f, 1, ""); dupe.ID != first.ID || dupe.Status != "saving" {
			t.Fatalf("duplicate disagrees with list: %+v", dupe)
		}
		for _, action := range []string{"magnet_cancel", "magnet_pause", "magnet_resume", "magnet_delete"} {
			if status, _ := f.post(action, Params{"id": first.ID}); status != 409 {
				t.Fatalf("%s on a pending import returned %d", action, status)
			}
		}
	}()
	result := awaitMagnetTest(t, f, first.ID, "done")
	if result.Result == nil || result.Result.Path != "封面.png" {
		t.Fatalf("unexpected published result: %+v", result)
	}
}

func TestMagnetDeleteFinishedRecords(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	kept := addMagnetTest(t, f, 1, "")
	close(nextMagnetTest(t, started).finish)
	result := awaitMagnetTest(t, f, kept.ID, "done")

	// Hold the engine open after cancellation to exercise a delete racing with its cleanup.
	engineStarted := make(chan struct{})
	shutdown, releaseEngine := context.WithCancel(context.Background())
	defer releaseEngine()
	q := f.app.magnets
	q.run = func(ctx context.Context, _, _ string, _ func(magnetProgress), _ magnetPrepare) error {
		close(engineStarted)
		<-ctx.Done()
		<-shutdown.Done()
		return ctx.Err()
	}
	task := addMagnetTest(t, f, 2, "")
	<-engineStarted
	params := Params{"id": task.ID}
	if status, _ := f.post("magnet_cancel", params); status != 200 {
		t.Fatal(status)
	}
	awaitMagnetTest(t, f, task.ID, "cancelling")
	if status, _ := f.post("magnet_delete", params); status != 409 {
		t.Fatalf("deleting during engine cleanup returned %d", status)
	}
	releaseEngine()
	awaitMagnetTest(t, f, task.ID, "cancelled")

	f.login("uploader", "upload-test")
	if status, _ := f.post("magnet_delete", params); status != 403 {
		t.Fatalf("non-admin deletion returned %d", status)
	}
	f.login("admin", "admin-test")
	if status, _, _ := f.request("POST", "/api/magnet_delete", params, nil); status != 403 {
		t.Fatalf("deletion without CSRF returned %d", status)
	}
	if status, _ := f.post("magnet_delete", params); status != 200 {
		t.Fatalf("deleting a cancelled record returned %d", status)
	}
	if status, _ := f.post("magnet_delete", Params{"id": kept.ID}); status != 200 {
		t.Fatalf("removing a completed record returned %d", status)
	}
	q.close()
	restored, err := newMagnetQueue(f.app, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = restored
	status, body := f.post("magnet_list", Params{})
	var list struct{ Tasks []publicMagnetTask }
	if status != 200 || json.Unmarshal(body, &list) != nil || len(list.Tasks) != 0 {
		t.Fatalf("restored history: %d %s", status, body)
	}
	if data, err := os.ReadFile(filepath.Join(f.cfg.Root, result.Result.Path)); err != nil || string(data) != "example" {
		t.Fatal("removing the completed record changed the saved file")
	}
}

func TestMagnetQueueFillsTenSlotsOnRestart(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	// Restore a backlog with no further additions to wake up the workers.
	old := f.app.magnets
	old.stop()
	old.workers.Wait()
	var tasks [12]magnetTask
	for i := range tasks {
		tasks[i] = addMagnetTest(t, f, i+1, "")
	}
	old.close()
	restored, err := newMagnetQueue(f.app, old.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = restored
	active := make(map[string]controlledMagnet)
	for range 10 {
		job := nextMagnetTest(t, started)
		active[filepath.Base(job.stage)] = job
	}
	for _, task := range tasks[:10] {
		if _, ok := active[task.ID]; !ok {
			t.Fatalf("expected %s among the first ten downloads", task.ID)
		}
	}
	awaitMagnetTest(t, f, tasks[10].ID, "waiting")
	awaitMagnetTest(t, f, tasks[11].ID, "waiting")
	close(active[tasks[0].ID].finish)
	if job := nextMagnetTest(t, started); filepath.Base(job.stage) != tasks[10].ID {
		t.Fatal("the eleventh download did not take the first free slot")
	}
	awaitMagnetTest(t, f, tasks[11].ID, "waiting")
}

func TestMagnetQueueRestarts(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	first := addMagnetTest(t, f, 1, "")
	partial := nextMagnetTest(t, started)
	if err := os.WriteFile(filepath.Join(partial.stage, "partial"), []byte("resume"), 0600); err != nil {
		t.Fatal(err)
	}
	old := f.app.magnets
	old.close()
	// Catalogs from before direct output contain only the private staging
	// layout. Preserve that layout when resuming an existing partial file.
	old.records[0].Direct = false
	raw, err := json.Marshal(old.records)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.cfg.Root, magnetDirectory, "queue.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := newMagnetQueue(f.app, old.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = restored
	continued := nextMagnetTest(t, started)
	if continued.prepare != nil {
		t.Fatal("legacy private transfer unexpectedly switched layouts")
	}
	data, err := os.ReadFile(filepath.Join(continued.stage, "partial"))
	if err != nil || continued.stage != partial.stage || string(data) != "resume" {
		t.Fatal("private partial file not preserved")
	}
	if status, _ := f.post("magnet_cancel", Params{"id": first.ID}); status != http.StatusOK {
		t.Fatal(status)
	}
	awaitMagnetTest(t, f, first.ID, "cancelled")
	restored.stop()
	restored.workers.Wait()
	if _, err = os.Stat(partial.stage); !os.IsNotExist(err) {
		t.Fatal("stale private files after cancellation")
	}
}

func TestMagnetRetryKeepsTargetAndTrackers(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	const dir = "原相册"
	if err := os.Mkdir(filepath.Join(f.cfg.Root, dir), 0755); err != nil {
		t.Fatal(err)
	}
	failed := addMagnetTest(t, f, 19, dir)
	first := nextMagnetTest(t, started)
	first.finish <- errors.New("连接种源超时")
	if !awaitMagnetTest(t, f, failed.ID, "failed").Retryable {
		t.Fatal("failed download should offer retry")
	}

	// Retry after Gallery restarts. Passing a different album must have no effect.
	old := f.app.magnets
	old.close()
	restored, err := newMagnetQueue(f.app, old.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = restored
	params := Params{"id": failed.ID, "dir": "", "magnet": "ignored"}
	if status, _, _ := f.request("POST", "/api/magnet_retry", params, nil); status != 403 {
		t.Fatal(status)
	}
	f.login("uploader", "upload-test")
	if status, _ := f.post("magnet_retry", params); status != 403 {
		t.Fatal(status)
	}
	f.login("admin", "admin-test")
	retry := func(want string) {
		t.Helper()
		status, b := f.post("magnet_retry", params)
		var resp struct{ Task magnetTask }
		if status != 200 || json.Unmarshal(b, &resp) != nil || resp.Task.ID != want || resp.Task.Dir != dir || strings.Contains(string(b), "private-token") {
			t.Fatalf("unexpected retry response %d: %s", status, b)
		}
	}
	// An independently resubmitted link is already active and must not start twice.
	other := addMagnetTest(t, f, 19, dir)
	nextMagnetTest(t, started)
	retry(other.ID)
	if status, _ := f.post("magnet_cancel", Params{"id": other.ID}); status != 200 {
		t.Fatal(status)
	}
	if status, _ := f.post("magnet_retry", Params{"id": other.ID}); status != 409 {
		t.Fatal(status)
	}
	retry(failed.ID)
	second := nextMagnetTest(t, started)
	retry(failed.ID)
	if first.uri != second.uri {
		t.Fatal("original tracker URL was not retained")
	}
	close(second.finish)
	if done := awaitMagnetTest(t, f, failed.ID, "done"); done.Retryable {
		t.Fatal("completed download still offers retry")
	}
	if _, err := os.Stat(filepath.Join(f.cfg.Root, dir, "封面.png")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.cfg.Root, "封面.png")); !os.IsNotExist(err) {
		t.Fatal("retry used the current album")
	}
	catalog, err := os.ReadFile(filepath.Join(f.cfg.Root, magnetDirectory, "queue.json"))
	if err != nil || strings.Contains(string(catalog), "private-token") {
		t.Fatal("finished tasks should release their saved link", err)
	}
}

func TestMagnetRetryUnavailableForOlderFailuresAndUncertainImports(t *testing.T) {
	f, _ := magnetFixture(t)
	f.login("admin", "admin-test")
	queue := f.app.magnets
	queue.stop()
	queue.workers.Wait()
	// An old release dropped the URI on failure. An interrupted import may already be in the album.
	legacy := &magnetRecord{magnetTask: magnetTask{ID: randomID(), Status: "failed"}, Owner: "admin", Library: f.app.root.Name()}
	uncertain := &magnetRecord{magnetTask: magnetTask{ID: randomID(), Status: "downloading"}, Owner: "admin", Library: f.app.root.Name(), Publishing: true, URI: "private-token"}
	queue.records = []*magnetRecord{legacy, uncertain}
	if err := queue.save(); err != nil {
		t.Fatal(err)
	}
	queue.close()
	restored, err := newMagnetQueue(f.app, queue.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = restored
	for _, job := range []*magnetRecord{legacy, uncertain} {
		task := awaitMagnetTest(t, f, job.ID, "failed")
		if task.Retryable {
			t.Fatal("offered retry without a safely replayable link")
		}
		if status, _ := f.post("magnet_retry", Params{"id": job.ID}); status != 409 {
			t.Fatal(status)
		}
	}
}

func stageMagnetCheckpoint(t *testing.T, job controlledMagnet) {
	t.Helper()
	_, hash, _, err := parseMagnet(job.uri)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := hex.DecodeString(hash)
	if err != nil {
		t.Fatal(err)
	}
	coreWrite(t, job.stage, "周末.jpeg", "verified photo pieces")
	// Only the BT identifier in the control header is inspected by Gallery.
	header := append([]byte{0, 1, 0, 0, 0, 1, 0, 0, 0, 20}, sum...)
	coreWrite(t, job.stage, "周末.jpeg.aria2", string(header))
}

func TestMagnetCheckpointMatchesTorrentAndPayload(t *testing.T) {
	store, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id, hash := randomID(), strings.Repeat("12", 20)
	if err := store.Mkdir(id, 0700); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(store.Name(), id)
	job := controlledMagnet{stage: root, uri: "magnet:?xt=urn:btih:" + hash}
	coreWrite(t, root, "周末.jpeg", "pieces")
	coreWrite(t, root, "周末.jpeg.aria2", "ordinary torrent content")
	if hasMagnetCheckpoint(store, id, hash) {
		t.Fatal("mistook a payload named .aria2 for a checkpoint")
	}
	stageMagnetCheckpoint(t, job)
	if !hasMagnetCheckpoint(store, id, hash) || hasMagnetCheckpoint(store, id, strings.Repeat("23", 20)) {
		t.Fatal("checkpoint hash match failed")
	}
	if err := os.Remove(filepath.Join(root, "周末.jpeg")); err != nil {
		t.Fatal(err)
	}
	if hasMagnetCheckpoint(store, id, hash) {
		t.Fatal("checkpoint without payload")
	}
	coreWrite(t, root, "周末.jpeg/part01", "one file in a multi-file torrent")
	if !hasMagnetCheckpoint(store, id, hash) {
		t.Fatal("multi-file torrent checkpoint not found")
	}
}

func TestMagnetInterruptedRetryKeepsCheckedFiles(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	task := addMagnetTest(t, f, 21, "")
	first := nextMagnetTest(t, started)
	stageMagnetCheckpoint(t, first)
	first.finish <- magnetTransferInterruption("连接种源超时")
	failed := awaitMagnetTest(t, f, task.ID, "failed")
	if !failed.HasPartial || !failed.Retryable || failed.Completed != 3 {
		t.Fatal(failed)
	}
	old := f.app.magnets
	old.close()
	restored, err := newMagnetQueue(f.app, old.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = restored
	if !awaitMagnetTest(t, f, task.ID, "failed").HasPartial {
		t.Fatal("restart lost the checkpoint")
	}
	params := Params{"id": task.ID}
	if status, _ := f.post("magnet_retry", params); status != 200 {
		t.Fatal(status)
	}
	second := nextMagnetTest(t, started)
	if status, _ := f.post("magnet_cancel", Params{"id": task.ID, "partial_only": true}); status != 409 {
		t.Fatal("a stale cleanup must not cancel an active transfer", status)
	}
	if data, err := os.ReadFile(filepath.Join(second.stage, "周末.jpeg")); err != nil || string(data) != "verified photo pieces" || second.stage != first.stage {
		t.Fatalf("lost the previously downloaded file: %q %v", data, err)
	}
	second.finish <- magnetTransferInterruption("再次中断")
	awaitMagnetTest(t, f, task.ID, "failed")
	if status, _ := f.post("magnet_cancel", Params{"id": task.ID, "partial_only": true}); status != 200 {
		t.Fatal(status)
	}
	cleared := awaitMagnetTest(t, f, task.ID, "failed")
	if !cleared.Retryable || cleared.HasPartial || cleared.Completed != 0 {
		t.Fatal(cleared)
	}
	if _, err := os.Stat(second.stage); !os.IsNotExist(err) {
		t.Fatalf("cleanup left partial files: %v", err)
	}
	if status, _ := f.post("magnet_retry", params); status != 200 {
		t.Fatal(status)
	}
	clean := nextMagnetTest(t, started)
	if entries, err := os.ReadDir(clean.stage); err != nil || len(entries) != 0 {
		t.Fatal("retry after cleanup did not start fresh", entries, err)
	}
	close(clean.finish)
	awaitMagnetTest(t, f, task.ID, "done")
}

func TestMagnetHistoryProtectsResumableFiles(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	first := addMagnetTest(t, f, 22, "")
	work := nextMagnetTest(t, started)
	stageMagnetCheckpoint(t, work)
	work.finish <- magnetTransferInterruption("连接中断")
	awaitMagnetTest(t, f, first.ID, "failed")
	if code, _ := f.post("magnet_delete", Params{"id": first.ID}); code != 409 {
		t.Fatalf("removing a resumable record returned %d", code)
	}
	q := f.app.magnets
	q.mu.Lock()
	for len(q.records) < magnetHistorySize {
		q.records = append(q.records, &magnetRecord{magnetTask: magnetTask{ID: randomID(), Status: "paused"}})
	}
	q.mu.Unlock()
	if code, _ := f.post("magnet_add", Params{"magnet": "magnet:?xt=urn:btih:" + strings.Repeat("d", 40)}); code != 429 {
		t.Fatalf("adding to a full queue of resumable jobs returned %d", code)
	}
	q.mu.Lock()
	q.records[1].Status = "done"
	q.mu.Unlock()
	second := addMagnetTest(t, f, 23, "")
	if !awaitMagnetTest(t, f, first.ID, "failed").HasPartial {
		t.Fatal("evicting old history lost the interrupted download")
	}
	if data, err := os.ReadFile(filepath.Join(work.stage, "周末.jpeg")); err != nil || string(data) != "verified photo pieces" {
		t.Fatalf("adding to a full history changed recoverable payload bytes: %v", err)
	}
	next := nextMagnetTest(t, started)
	stageMagnetCheckpoint(t, next)
	next.finish <- errors.New("下载内容校验失败")
	if awaitMagnetTest(t, f, second.ID, "failed").HasPartial {
		t.Fatal("kept an invalid transfer")
	}
	if _, err := os.Stat(next.stage); !os.IsNotExist(err) {
		t.Fatal("invalid work directory survived", err)
	}
	if code, _ := f.post("magnet_delete", Params{"id": second.ID}); code != 200 {
		t.Fatalf("removing a failed record without recoverable files returned %d", code)
	}
	if err := validateMagnetStore(q.store); err != nil {
		t.Fatalf("catalog can no longer reopen: %v", err)
	}
}

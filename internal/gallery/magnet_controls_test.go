package gallery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMagnetPauseReleasesSlotAndSurvivesRestart(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	first := addMagnetTest(t, f, 91, "")
	firstRun := nextMagnetTest(t, started)
	coreWrite(t, firstRun.stage, "partial.jpg", "received pieces")
	others := fillRemainingMagnetSlots(t, f, started)
	queued := addMagnetTest(t, f, 93, "")
	awaitMagnetTest(t, f, queued.ID, "waiting")

	action := func(name string, job magnetTask) {
		t.Helper()
		status, b := f.post(name, Params{"id": job.ID})
		if status != http.StatusOK {
			t.Fatalf("%s returned %d: %s", name, status, b)
		}
	}
	action("magnet_pause", queued)
	action("magnet_pause", queued)
	awaitMagnetTest(t, f, queued.ID, "paused")
	action("magnet_resume", queued)
	awaitMagnetTest(t, f, queued.ID, "waiting")

	action("magnet_pause", first)
	awaitMagnetTest(t, f, first.ID, "paused")
	next := nextMagnetTest(t, started)
	if filepath.Base(next.stage) != queued.ID {
		t.Fatal("pausing did not give the next queued task its slot")
	}
	close(next.finish)
	awaitMagnetTest(t, f, queued.ID, "done")
	for _, other := range others {
		action("magnet_cancel", other)
		awaitMagnetTest(t, f, other.ID, "cancelled")
	}

	old := f.app.magnets
	old.close()
	q, err := newMagnetQueue(f.app, old.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = q
	paused := awaitMagnetTest(t, f, first.ID, "paused")
	if paused.Completed != 3 || paused.Total != 7 {
		t.Fatalf("lost paused progress: %+v", paused)
	}
	action("magnet_resume", first)
	action("magnet_resume", first)
	resumed := nextMagnetTest(t, started)
	if resumed.stage != firstRun.stage {
		t.Fatal("resumed in a new stage")
	}
	if data, err := os.ReadFile(filepath.Join(resumed.stage, "partial.jpg")); err != nil || string(data) != "received pieces" {
		t.Fatal("lost files paused before restart", err)
	}
	action("magnet_pause", first)
	action("magnet_cancel", first)
	awaitMagnetTest(t, f, first.ID, "cancelled")
	q.stop()
	q.workers.Wait()
	if _, err := os.Stat(firstRun.stage); !os.IsNotExist(err) {
		t.Fatal("cancelling a paused job left staged data", err)
	}
	for _, job := range q.records {
		if job.ID == first.ID && (job.URI != "" || job.HasPartial) {
			t.Fatal("cancelled task retained its link or offered its discarded checkpoint")
		}
	}
	for _, name := range []string{"magnet_pause", "magnet_resume"} {
		if status, _ := f.post(name, Params{"id": queued.ID}); status != http.StatusConflict {
			t.Fatalf("%s accepted a completed task: %d", name, status)
		}
		if status, _, _ := f.request("POST", "/api/"+name, Params{"id": first.ID}, nil); status != http.StatusForbidden {
			t.Fatalf("%s accepted a cookie without CSRF: %d", name, status)
		}
	}
	f.login("uploader", "upload-test")
	for _, name := range []string{"magnet_pause", "magnet_resume"} {
		if status, _ := f.post(name, Params{"id": first.ID}); status != http.StatusForbidden {
			t.Fatalf("%s allowed a non-admin: %d", name, status)
		}
	}
}

func TestMagnetPausedHistoryIsNotEvicted(t *testing.T) {
	f, _ := magnetFixture(t)
	f.login("admin", "admin-test")
	q := f.app.magnets
	q.stop()
	q.workers.Wait()
	paused := addMagnetTest(t, f, 700, "")
	if status, _ := f.post("magnet_pause", Params{"id": paused.ID}); status != 200 {
		t.Fatal(status)
	}
	stage, err := openMagnetStage(q.store, paused.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	coreWrite(t, stage.Name(), "partial", "keep")
	stage.Close()
	for len(q.records) < magnetHistorySize {
		q.records = append(q.records, &magnetRecord{magnetTask: magnetTask{ID: randomID(), Status: "done"}})
	}
	addMagnetTest(t, f, 701, "")
	awaitMagnetTest(t, f, paused.ID, "paused")
	if raw, err := os.ReadFile(filepath.Join(q.store.Name(), paused.ID, "partial")); err != nil || string(raw) != "keep" {
		t.Fatal("trimming completed history removed a paused download", err)
	}
}

func TestMagnetAddMergesTrackersIntoExistingTransfer(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	task := addMagnetTest(t, f, 101, "")
	original := nextMagnetTest(t, started)
	coreWrite(t, original.stage, "partial.jpg", "received pieces")

	base := "magnet:?xt=urn:btih:" + strings.Repeat("0", 38) + "65&dn=other-name"
	const old = "https://tracker.example/private-token"
	const extra = "udp://new.example:80/announce"
	const pausedExtra = "https://another.example/announce?pass=private-token"
	update := func(trackers []string, expected int, status string) {
		t.Helper()
		uri := base
		for _, tracker := range trackers {
			uri += "&tr=" + url.QueryEscape(tracker)
		}
		code, body := f.post("magnet_add", Params{"magnet": uri})
		var result struct {
			Task   magnetTask
			Exists bool `json:"already_exists"`
			Added  int  `json:"trackers_added"`
		}
		if code != 200 || json.Unmarshal(body, &result) != nil || !result.Exists || result.Task.ID != task.ID ||
			result.Task.Name != task.Name || result.Added != expected || (status != "" && result.Task.Status != status) ||
			strings.Contains(string(body), "private-token") {
			t.Fatalf("unexpected update %d: %s", code, body)
		}
	}
	update([]string{extra, extra, old}, 1, "")
	refreshed := nextMagnetTest(t, started)
	check := func(run controlledMagnet, want []string) {
		t.Helper()
		link, err := url.Parse(run.uri)
		if err != nil || !slices.Equal(link.Query()["tr"], want) || run.stage != original.stage {
			t.Fatal("worker did not receive the merged link in its original stage", err)
		}
		if file, err := os.ReadFile(filepath.Join(run.stage, "partial.jpg")); err != nil || string(file) != "received pieces" {
			t.Fatal("refresh lost existing pieces", err)
		}
	}
	check(refreshed, []string{old, extra})
	update([]string{old, extra}, 0, "downloading")

	if status, _ := f.post("magnet_pause", Params{"id": task.ID}); status != 200 {
		t.Fatal(status)
	}
	update([]string{pausedExtra}, 1, "paused")
	queue := f.app.magnets
	queue.close()
	restored, err := newMagnetQueue(f.app, queue.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = restored
	awaitMagnetTest(t, f, task.ID, "paused")
	if status, _ := f.post("magnet_resume", Params{"id": task.ID}); status != 200 {
		t.Fatal(status)
	}
	last := nextMagnetTest(t, started)
	check(last, []string{old, extra, pausedExtra})
	close(last.finish)
	awaitMagnetTest(t, f, task.ID, "done")
}

func TestMagnetResumeWhilePreviousWorkerDrains(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	original := f.app.magnets
	original.close()
	draining, release := make(chan struct{}), make(chan struct{})
	q, err := newMagnetQueue(f.app, func(ctx context.Context, uri, stage string, progress func(magnetProgress), prepare magnetPrepare) error {
		err := original.run(ctx, uri, stage, progress, prepare)
		if ctx.Err() != nil {
			select {
			case draining <- struct{}{}:
				// Model the engine flushing a checkpoint before it hands back the stage.
				progress(magnetProgress{completed: 0})
				<-release
			case <-release:
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = q
	defer close(release)
	task := addMagnetTest(t, f, 301, "")
	nextMagnetTest(t, started)
	if status, _ := f.post("magnet_pause", Params{"id": task.ID}); status != 200 {
		t.Fatal(status)
	}
	select {
	case <-draining:
	case <-time.After(4 * time.Second):
		t.Fatal("paused worker did not begin stopping")
	}
	if status, _ := f.post("magnet_resume", Params{"id": task.ID}); status != 200 {
		t.Fatal(status)
	}
	// With one worker still draining, a different queued task should take the
	// second slot. Starting a second copy of the original would share its files.
	other := addMagnetTest(t, f, 302, "")
	otherRun := nextMagnetTest(t, started)
	if filepath.Base(otherRun.stage) != other.ID {
		t.Fatal("two workers used the same stage")
	}
	if task := awaitMagnetTest(t, f, task.ID, "waiting"); task.Completed != 3 {
		t.Fatal("a shutting-down worker overwrote the paused progress", task)
	}
	release <- struct{}{}
	resumed := nextMagnetTest(t, started)
	close(resumed.finish)
	close(otherRun.finish)
	awaitMagnetTest(t, f, task.ID, "done")
}

func TestMagnetVisibleFileSurvivesPauseAndRestart(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	const album, name = "旅行", "封面.png"
	dir := filepath.Join(f.cfg.Root, album)
	coreWrite(t, dir, name, "existing")
	task := addMagnetTest(t, f, 301, album)
	run := nextMagnetTest(t, started)
	sizes := map[string]int64{name: 7}
	linked, err := run.prepare(sizes)
	if !linked || err != nil {
		t.Fatalf("reserve: %v %v", linked, err)
	}
	downloading := awaitMagnetTest(t, f, task.ID, "downloading")
	if !downloading.FilesVisible || downloading.Result == nil || downloading.Result.Path != album+"/封面-2.png" {
		t.Fatalf("downloading result: %+v", downloading)
	}
	public := filepath.Join(f.cfg.Root, downloading.Result.Path)
	private := filepath.Join(run.stage, name)
	if err := os.WriteFile(private, []byte("exa"), 0600); err != nil {
		t.Fatal(err)
	}
	visible, err := os.Stat(public)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(public); err != nil || string(data) != "exa" {
		t.Fatalf("partial bytes not visible: %q, %v", data, err)
	}
	params := Params{"id": task.ID}
	if status, _ := f.post("magnet_pause", params); status != 200 {
		t.Fatal(status)
	}
	old := f.app.magnets
	old.close()
	queue, err := newMagnetQueue(f.app, old.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = queue
	paused := awaitMagnetTest(t, f, task.ID, "paused")
	if !paused.FilesVisible || paused.Result == nil || paused.Result.Path != downloading.Result.Path {
		t.Fatalf("paused target was lost: %+v", paused)
	}
	if status, _ := f.post("magnet_resume", params); status != 200 {
		t.Fatal(status)
	}
	retry := nextMagnetTest(t, started)
	if linked, err = retry.prepare(sizes); !linked || err != nil {
		t.Fatalf("resume: %v %v", linked, err)
	}
	info, err := os.Stat(filepath.Join(retry.stage, name))
	if err != nil || !os.SameFile(visible, info) {
		t.Fatalf("resumed transfer changed visible inode: %v", err)
	}
	close(retry.finish)
	done := awaitMagnetTest(t, f, task.ID, "done")
	if !done.FilesVisible || done.Result == nil || done.Result.Path != downloading.Result.Path {
		t.Fatalf("completion changed target: %+v", done)
	}
	info, err = os.Stat(public)
	if err != nil || !os.SameFile(visible, info) || !singleMagnetFile(info) {
		t.Fatalf("completed file was replaced or still has a workspace link: %v", err)
	}
	for path, want := range map[string]string{filepath.Join(dir, name): "existing", public: "example"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("unexpected album contents: %q %v", data, err)
		}
	}
	if status, _ := f.post("magnet_delete", params); status != 200 {
		t.Fatal(status)
	}
	if _, err := os.Stat(public); err != nil {
		t.Fatal("deleting history removed the completed file", err)
	}
}

func TestMagnetCancelPreservesForeignAlbumEntries(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	task := addMagnetTest(t, f, 302, "")
	run := nextMagnetTest(t, started)
	linked, err := run.prepare(map[string]int64{"照片/a.jpg": 3, "照片/b.jpg": 2})
	if !linked || err != nil {
		t.Fatalf("reserve: %v %v", linked, err)
	}
	dir := filepath.Join(f.cfg.Root, "照片")
	if err := os.Remove(filepath.Join(dir, "a.jpg")); err != nil {
		t.Fatal(err)
	}
	coreWrite(t, dir, "a.jpg", "replacement")
	coreWrite(t, dir, "other.png", "user file")
	params := Params{"id": task.ID}
	if status, _ := f.post("magnet_cancel", params); status != 200 {
		t.Fatal(status)
	}
	cancelled := awaitMagnetTest(t, f, task.ID, "cancelled")
	if cancelled.FilesVisible || cancelled.Result != nil {
		t.Fatalf("cancelled task still advertises its payload: %+v", cancelled)
	}
	for file, want := range map[string]string{"a.jpg": "replacement", "other.png": "user file"} {
		if got, err := os.ReadFile(filepath.Join(dir, file)); err != nil || string(got) != want {
			t.Fatalf("foreign entry %s changed: %q, %v", file, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "b.jpg")); !os.IsNotExist(err) {
		t.Fatalf("cancelled partial file still present: %v", err)
	}
}

func TestMagnetDirectFinalizationRecoversAfterCatalogWriteError(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	task := addMagnetTest(t, f, 303, "")
	run := nextMagnetTest(t, started)
	sizes := map[string]int64{"封面.png": 7}
	if linked, err := run.prepare(sizes); !linked || err != nil {
		t.Fatalf("reserve: %v %v", linked, err)
	}
	q := f.app.magnets
	catalog := filepath.Join(q.store.Name(), "queue.json")
	var durable []byte
	func() {
		f.app.opMu.Lock()
		defer f.app.opMu.Unlock()
		close(run.finish)
		awaitMagnetTest(t, f, task.ID, "saving")
		var err error
		durable, err = os.ReadFile(catalog)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(catalog); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(catalog, 0700); err != nil {
			t.Fatal(err)
		}
	}()
	awaitMagnetTest(t, f, task.ID, "done")
	if status, _ := f.post("magnet_delete", Params{"id": task.ID}); status != 500 {
		t.Fatalf("history cleanup with an unwritable catalog: %d", status)
	}
	if _, err := os.Stat(filepath.Join(run.stage, "封面.png")); err != nil {
		t.Fatalf("failed saving the outcome destroyed the restart checkpoint: %v", err)
	}
	q.close()
	if err := os.Remove(catalog); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog, durable, 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err := newMagnetQueue(f.app, q.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = reopened
	retry := nextMagnetTest(t, started)
	if linked, err := retry.prepare(sizes); !linked || err != nil {
		t.Fatalf("recovery: %v %v", linked, err)
	}
	close(retry.finish)
	done := awaitMagnetTest(t, f, task.ID, "done")
	if done.Result == nil || done.Result.Path != "封面.png" {
		t.Fatalf("duplicate final path after recovery: %+v", done)
	}
	if _, err := os.Stat(filepath.Join(f.cfg.Root, "封面-2.png")); !os.IsNotExist(err) {
		t.Fatalf("duplicate file after recovery: %v", err)
	}
}

func TestMagnetReaddingInterruptedLinkResumesOriginal(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	task := addMagnetTest(t, f, 501, "")
	first := nextMagnetTest(t, started)
	stageMagnetCheckpoint(t, first)
	first.finish <- magnetTransferInterruption("下载连接中断")
	if !awaitMagnetTest(t, f, task.ID, "failed").HasPartial {
		t.Fatal("missing checkpoint")
	}
	const extra = "udp://backup.example:80/announce"
	code, body := f.post("magnet_add", Params{"magnet": first.uri + "&tr=" + url.QueryEscape(extra)})
	var response struct {
		Task    magnetTask
		Resumed bool
		Added   int `json:"trackers_added"`
	}
	if code != 200 || json.Unmarshal(body, &response) != nil || !response.Resumed || response.Task.ID != task.ID || response.Added != 1 {
		t.Fatalf("pasting the link started a fresh download: %d %s", code, body)
	}
	retry := nextMagnetTest(t, started)
	link, err := url.Parse(retry.uri)
	if err != nil || !slices.Equal(link.Query()["tr"], []string{"https://tracker.example/private-token", extra}) || retry.stage != first.stage {
		t.Fatalf("new worker did not reuse original checkpoint and trackers: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(retry.stage, "周末.jpeg")); err != nil || string(data) != "verified photo pieces" {
		t.Fatalf("lost partial bytes: %v", err)
	}
	code, body = f.post("magnet_list", Params{})
	var list struct{ Tasks []publicMagnetTask }
	if code != 200 || json.Unmarshal(body, &list) != nil || len(list.Tasks) != 1 {
		t.Fatalf("unexpected tasks: %d %s", code, body)
	}
	close(retry.finish)
	awaitMagnetTest(t, f, task.ID, "done")
}

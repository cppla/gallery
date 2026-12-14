package gallery

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLibtorrentCheckpointRestartAndImport(t *testing.T) {
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	const filename, content = "catalog.torrent", "ordinary payload"
	piece := sha1.Sum([]byte(content))
	metadata := []byte(fmt.Sprintf("d6:lengthi%de4:name%d:%s12:piece lengthi16384e6:pieces20:%se", len(content), len(filename), filename, piece[:]))
	hash := fmt.Sprintf("%x", sha1.Sum(metadata))
	status, b := f.post("magnet_add", Params{"magnet": "magnet:?xt=urn:btih:" + hash})
	var added struct{ Task magnetTask }
	if status != 200 || json.Unmarshal(b, &added) != nil || added.Task.ID == "" {
		t.Fatalf("add: %d %s", status, b)
	}
	id := added.Task.ID
	first := nextMagnetTest(t, started)
	stateFile := first.stage + magnetMetadataSuffix
	if err := os.WriteFile(stateFile, metadata, 0600); err != nil {
		t.Fatal(err)
	}
	store := f.app.magnets.store
	if hasMagnetCheckpoint(store, id, hash) {
		t.Fatal("metadata alone is not a partial download")
	}
	coreWrite(t, first.stage, filename, content)
	if hasMagnetCheckpoint(store, id, strings.Repeat("b", 40)) {
		t.Fatal("checkpoint belonging to another torrent was accepted")
	}
	first.finish <- magnetTransferInterruption("下载连接中断")
	if !awaitMagnetTest(t, f, id, "failed").HasPartial {
		t.Fatal("interrupted libtorrent payload was discarded")
	}
	if err := os.WriteFile(stateFile+".tmp", []byte("interrupted metadata write"), 0600); err != nil {
		t.Fatal(err)
	}
	old := f.app.magnets
	old.close()
	q, err := newMagnetQueue(f.app, old.run)
	if err != nil {
		t.Fatal(err)
	}
	f.app.magnets = q
	if !awaitMagnetTest(t, f, id, "failed").HasPartial {
		t.Fatal("restart lost the checkpoint")
	}
	if status, _ := f.post("magnet_retry", Params{"id": id}); status != 200 {
		t.Fatal(status)
	}
	retry := nextMagnetTest(t, started)
	if raw, err := os.ReadFile(retry.stage + magnetMetadataSuffix); err != nil || string(raw) != string(metadata) {
		t.Fatalf("retry lost metadata: %q, %v", raw, err)
	}
	close(retry.finish)
	awaitMagnetTest(t, f, id, "done")
	if data, err := os.ReadFile(filepath.Join(f.cfg.Root, filename)); err != nil || string(data) != content {
		t.Fatal("ordinary .torrent payload missing:", err)
	}
	for _, name := range magnetMetadataNames(id) {
		for _, dir := range []string{f.cfg.Root, q.store.Name()} {
			if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatalf("unexpected sidecar %s/%s: %v", dir, name, err)
			}
		}
	}
}

func TestMagnetStoreRestoresOnlyManagedContent(t *testing.T) {
	dir := t.TempDir()
	data, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	store, err := openMagnetStore(data)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("1", 64)
	payload, err := openMagnetStage(store, id, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := payload.WriteFile("部分.bin", []byte("part"), 0600); err != nil {
		t.Fatal(err)
	}
	payload.Close()
	if err := store.WriteFile("queue.json", []byte(fmt.Sprintf(`[{"id":"%s","status":"waiting"}]`, id)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteFile(".gallery-tmp-"+strings.Repeat("a", 32), []byte("interrupted save"), 0600); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = openMagnetStore(data)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	payload, err = openMagnetStage(store, id, false)
	if err != nil {
		t.Fatal(err)
	}
	defer payload.Close()
	if got, err := payload.ReadFile("部分.bin"); err != nil || string(got) != "part" {
		t.Fatalf("restored = %q, %v", got, err)
	}
	if d, err := openMagnetStage(store, "../elsewhere", false); err == nil {
		d.Close()
		t.Fatal("invalid stage ID")
	}
}

func TestMagnetStorePreservesForeignData(t *testing.T) {
	for _, kind := range []string{"symbolic store", "regular store", "unowned contents", "invalid catalog", "symbolic catalog", "hardlinked catalog", "orphan stage", "linked stage", "orphan metadata", "linked metadata", "linked metadata temp"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			data, err := os.OpenRoot(base)
			if err != nil {
				t.Fatal(err)
			}
			defer data.Close()
			foreign := filepath.Join(base, "foreign")
			if err := os.WriteFile(foreign, []byte("[]"), 0600); err != nil {
				t.Fatal(err)
			}
			loc := filepath.Join(base, magnetDirectory)
			id := strings.Repeat("a", 64)
			if kind != "symbolic store" && kind != "regular store" {
				if err := os.Mkdir(loc, 0700); err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "symbolic store":
				err = os.Symlink(".", loc)
			case "regular store":
				err = os.WriteFile(loc, []byte("existing"), 0600)
			case "unowned contents":
				err = os.WriteFile(filepath.Join(loc, "old.txt"), []byte("existing"), 0600)
			case "invalid catalog":
				err = os.WriteFile(filepath.Join(loc, "queue.json"), []byte(`{"project":"other"}`), 0600)
			case "symbolic catalog":
				err = os.Symlink("../foreign", filepath.Join(loc, "queue.json"))
			case "hardlinked catalog":
				err = os.Link(foreign, filepath.Join(loc, "queue.json"))
			case "orphan stage":
				if err = os.WriteFile(filepath.Join(loc, "queue.json"), []byte("[]"), 0600); err == nil {
					err = os.Mkdir(filepath.Join(loc, id), 0700)
				}
			case "linked stage":
				if err = os.WriteFile(filepath.Join(loc, "queue.json"), []byte(fmt.Sprintf(`[{"id":"%s"}]`, id)), 0600); err == nil {
					err = os.Symlink("..", filepath.Join(loc, id))
				}
			case "orphan metadata":
				if err = os.WriteFile(filepath.Join(loc, "queue.json"), []byte("[]"), 0600); err == nil {
					err = os.WriteFile(filepath.Join(loc, id+magnetMetadataSuffix), []byte("foreign"), 0600)
				}
			case "linked metadata", "linked metadata temp":
				if err = os.WriteFile(filepath.Join(loc, "queue.json"), []byte(fmt.Sprintf(`[{"id":"%s"}]`, id)), 0600); err == nil {
					name := filepath.Join(loc, id+magnetMetadataSuffix)
					if kind == "linked metadata" {
						err = os.Link(foreign, name)
					} else {
						err = os.Symlink(foreign, name+".tmp")
					}
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if store, err := openMagnetStore(data); err == nil {
				store.Close()
				t.Fatal("accepted foreign directory")
			}
			if got, err := os.ReadFile(foreign); err != nil || string(got) != "[]" {
				t.Fatalf("foreign data changed: %q %v", got, err)
			}
		})
	}
}
func TestMagnetStageRefusesLinkedPartialFile(t *testing.T) {
	data, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	store, err := openMagnetStore(data)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := strings.Repeat("e", 64)
	for _, kind := range []string{"symbolic file", "symbolic dir", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			stage, err := openMagnetStage(store, id, false)
			if err != nil {
				t.Fatal(err)
			}
			err = stage.Mkdir("partial", 0700)
			if err != nil {
				t.Fatal(err)
			}
			if err := stage.WriteFile("payload", []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "symbolic file":
				err = stage.Symlink("../payload", "partial/resume")
			case "symbolic dir":
				err = stage.Symlink(".", "partial/resume")
			case "hardlink":
				err = stage.Link("payload", "partial/resume")
			}
			if err != nil {
				t.Fatal(err)
			}
			stage.Close()
			if st, err := openMagnetStage(store, id, false); err == nil {
				st.Close()
				t.Fatal("accepted linked partial")
			}
			if err := store.RemoveAll(id); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func startDirectFileMagnet(t *testing.T, name, content string) (*coreFixture, chan controlledMagnet, string, controlledMagnet) {
	t.Helper()
	f, started := magnetFixture(t)
	f.login("admin", "admin-test")
	piece := sha1.Sum([]byte(content))
	metadata := []byte(fmt.Sprintf("d6:lengthi%de4:name%d:%s12:piece lengthi16384e6:pieces20:%se", len(content), len(name), name, piece[:]))
	link := fmt.Sprintf("magnet:?xt=urn:btih:%x", sha1.Sum(metadata))
	status, b := f.post("magnet_add", Params{"magnet": link})
	var added struct{ Task magnetTask }
	if status != 200 || json.Unmarshal(b, &added) != nil || added.Task.ID == "" {
		t.Fatal(status, string(b))
	}
	id := added.Task.ID
	first := nextMagnetTest(t, started)
	if err := os.WriteFile(first.stage+magnetMetadataSuffix, metadata, 0600); err != nil {
		t.Fatal(err)
	}
	files := map[string]int64{name: int64(len(content))}
	if linked, err := first.prepare(files); err != nil || !linked {
		t.Fatal(linked, err)
	}
	return f, started, id, first
}

func TestMagnetTargetChangePreservesRetryThroughFinalization(t *testing.T) {
	const name, content = "封面.png", "example"
	f, started, id, first := startDirectFileMagnet(t, name, content)
	files := map[string]int64{name: int64(len(content))}
	if err := f.app.root.Rename(name, "moved.png"); err != nil {
		t.Fatal(err)
	}
	coreWrite(t, f.cfg.Root, name, "replacement")
	close(first.finish)
	checkConflict := func() {
		t.Helper()
		failed := awaitMagnetTest(t, f, id, "failed")
		if !failed.HasPartial || !failed.Retryable {
			t.Fatalf("lost checkpoint after an album file was replaced: %+v", failed)
		}
		if data, err := f.app.root.ReadFile(name); err != nil || string(data) != "replacement" {
			t.Fatal("overwrote a replacement", err)
		}
	}
	retry := func() controlledMagnet {
		t.Helper()
		if status, _ := f.post("magnet_retry", Params{"id": id}); status != 200 {
			t.Fatal(status)
		}
		return nextMagnetTest(t, started)
	}
	checkConflict()
	conflicting := retry()
	_, err := conflicting.prepare(files)
	if err == nil {
		t.Fatal("accepted a replacement")
	}
	conflicting.finish <- err
	checkConflict()
	if err := f.app.root.Rename(name, "keep.png"); err != nil {
		t.Fatal(err)
	}
	if err := f.app.root.Rename("moved.png", name); err != nil {
		t.Fatal(err)
	}
	restored := retry()
	if linked, err := restored.prepare(files); err != nil || !linked || restored.stage != first.stage {
		t.Fatalf("could not resume the restored file: %v", err)
	}
	close(restored.finish)
	done := awaitMagnetTest(t, f, id, "done")
	if done.Result == nil || done.Result.Path != name {
		t.Fatal(done)
	}
}

func TestMagnetDirectCatalogFailureBeforeFinalCheckRetainsFile(t *testing.T) {
	const name, content = "封面.png", "example"
	f, started, id, first := startDirectFileMagnet(t, name, content)
	catalog := filepath.Join(f.app.magnets.store.Name(), "queue.json")
	if err := os.Remove(catalog); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(catalog, 0700); err != nil {
		t.Fatal(err)
	}
	close(first.finish)
	failed := awaitMagnetTest(t, f, id, "failed")
	if !failed.Retryable || !failed.HasPartial || failed.Completed != int64(len(content)) {
		t.Fatalf("cannot resume downloaded bytes after catalog write error: %+v", failed)
	}
	if err := os.Remove(catalog); err != nil {
		t.Fatal(err)
	}
	if status, _ := f.post("magnet_retry", Params{"id": id}); status != 200 {
		t.Fatal(status)
	}
	retry := nextMagnetTest(t, started)
	if linked, err := retry.prepare(map[string]int64{name: int64(len(content))}); err != nil || !linked {
		t.Fatal(linked, err)
	}
	close(retry.finish)
	done := awaitMagnetTest(t, f, id, "done")
	if done.Result == nil || done.Result.Path != name {
		t.Fatal(done)
	}
}

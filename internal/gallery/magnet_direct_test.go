package gallery

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

func TestMagnetDirectReservationAndRecovery(t *testing.T) {
	cfg := resumeTestConfig(t)
	f := newCoreFixture(t, cfg)
	r := resumeDirectRequest(f, nil)
	store, err := openMagnetStore(f.app.root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	job := &magnetRecord{magnetTask: magnetTask{ID: strings.Repeat("a", 64)}}
	stage, err := openMagnetStage(store, job.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	if err := f.app.root.WriteFile("trip", []byte("existing"), 0644); err != nil {
		t.Fatal(err)
	}
	files := map[string]int64{"trip/day/photo.jpg": 3}
	item, err := f.app.prepareDirectMagnet(r, store, stage, job, files)
	if err != nil || item.Path != "trip-2" || !item.IsDir {
		t.Fatalf("reserve numbered directory beside existing file: %v, %v", item, err)
	}
	alias := "trip-2/day/photo.jpg"
	original, err := f.app.root.Stat(alias)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the durable state immediately before the placeholders became visible.
	workTop := path.Join(magnetDirectory, job.ID+magnetDirectWorkSuffix, "trip")
	if err := f.app.root.Rename(item.Path, workTop); err != nil {
		t.Fatal(err)
	}
	item, err = f.app.prepareDirectMagnet(r, store, stage, job, files)
	if err != nil || item.Path != "trip-2" {
		t.Fatalf("recover pending reservation: %v, %v", item, err)
	}
	restored, err := f.app.root.Stat(alias)
	if err != nil || !os.SameFile(original, restored) {
		t.Fatalf("lost reserved file after recovery: %v", err)
	}
	if err = stage.WriteFile("trip/day/photo.jpg", []byte("abc"), 0644); err != nil {
		t.Fatal(err)
	}
	item, err = f.app.finishDirectMagnet(r.Context(), r, store, stage, job)
	if err != nil || item.Path != "trip-2" {
		t.Fatalf("finish in place: %v, %v", item, err)
	}
	kept, err := f.app.root.ReadFile("trip")
	if err != nil || string(kept) != "existing" {
		t.Fatal("original name changed")
	}
}

func TestMagnetDirectChecksPoliciesBeforeExposure(t *testing.T) {
	cfg := resumeTestConfig(t)
	cfg.Options["upload_max_filesize"] = 4
	cfg.Options["files_exclude"] = "^hidden$"
	f := newCoreFixture(t, cfg)
	r := resumeDirectRequest(f, nil)
	store, err := openMagnetStore(f.app.root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	job := &magnetRecord{magnetTask: magnetTask{ID: strings.Repeat("b", 64)}}
	stage, err := openMagnetStage(store, job.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	for _, files := range []map[string]int64{{"bad/big": 5}, {"bad/hidden": 1}, {"bad/../escape": 1}, {"bad/a": 1, "bad/a/file": 1}} {
		if item, err := f.app.prepareDirectMagnet(r, store, stage, job, files); err == nil || item != nil {
			t.Fatalf("unexpected exposure of %v: %v", files, item)
		}
	}
	state(r).Options["upload_allowed_file_types"] = "image/*"
	if _, err := f.app.prepareDirectMagnet(r, store, stage, job, map[string]int64{"bad": 3}); !errors.Is(err, errMagnetDirectUnsupported) {
		t.Fatalf("configured content validation must precede exposure: %v", err)
	}
	if _, err := f.app.root.Stat("bad"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected partial album output: %v", err)
	}
}

func TestMagnetDirectRestoresMissingFileWithoutMovingReplacements(t *testing.T) {
	for _, source := range []string{"photo.jpg", "trip/day/photo.jpg"} {
		t.Run(source, func(t *testing.T) {
			f := newCoreFixture(t, resumeTestConfig(t))
			r := resumeDirectRequest(f, nil)
			store, err := openMagnetStore(f.app.root)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			job := &magnetRecord{magnetTask: magnetTask{ID: strings.Repeat("c", 64), Dir: "album"}}
			stage, err := openMagnetStage(store, job.ID, true)
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			if err := f.app.root.Mkdir("album", 0755); err != nil {
				t.Fatal(err)
			}
			files := map[string]int64{source: 4}
			resume := func() error {
				_, err := f.app.prepareDirectMagnet(r, store, stage, job, files)
				return err
			}
			finish := func() error {
				_, err := f.app.finishDirectMagnet(r.Context(), r, store, stage, job)
				return err
			}
			if err := resume(); err != nil {
				t.Fatal(err)
			}
			if err := stage.WriteFile(source, []byte("trip"), 0600); err != nil {
				t.Fatal(err)
			}
			target := path.Join(job.Dir, source)
			original, err := f.app.root.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range []func() error{resume, finish} {
				if err = f.app.root.Rename(target, target+".moved"); err != nil {
					t.Fatal(err)
				}
				if err = step(); !errors.Is(err, errMagnetOutputChanged) {
					t.Fatalf("moved output: %v", err)
				}
				if _, err = f.app.root.Stat(target); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected third link: %v", err)
				}
				if err = f.app.root.WriteFile(target, []byte("user"), 0644); err != nil {
					t.Fatal(err)
				}
				if err = step(); !errors.Is(err, errMagnetOutputChanged) {
					t.Fatalf("replaced output: %v", err)
				}
				data, err := f.app.root.ReadFile(target)
				if err != nil || string(data) != "user" {
					t.Fatalf("replacement changed: %q, %v", data, err)
				}
				if err = f.app.root.Remove(target); err != nil {
					t.Fatal(err)
				}
				if err = f.app.root.Remove(target + ".moved"); err != nil {
					t.Fatal(err)
				}
				if err = step(); err != nil {
					t.Fatalf("missing public link to existing data: %v", err)
				}
				recovered, err := f.app.root.Stat(target)
				if err != nil || !os.SameFile(original, recovered) {
					t.Fatalf("lost original downloaded file: %v", err)
				}
			}
			if err = f.app.root.Remove(target); err != nil {
				t.Fatal(err)
			}
			if err = f.app.root.Rename(job.Dir, "moved-album"); err != nil {
				t.Fatal(err)
			}
			checkAlbumConflict := func() {
				t.Helper()
				for _, step := range []func() error{resume, finish} {
					if err := step(); !errors.Is(err, errMagnetOutputChanged) {
						t.Fatalf("missing or replaced destination album: %v", err)
					}
				}
			}
			checkAlbumConflict()
			if err = f.app.root.WriteFile(job.Dir, []byte("kept"), 0644); err != nil {
				t.Fatal(err)
			}
			checkAlbumConflict()
			if err = f.app.root.Remove(job.Dir); err != nil {
				t.Fatal(err)
			}
			if err = f.app.root.Mkdir(job.Dir, 0755); err != nil {
				t.Fatal(err)
			}
			checkAlbumConflict()
			entries, err := fs.ReadDir(f.app.root.FS(), job.Dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("unexpected output in replacement album: %v, %v", entries, err)
			}
		})
	}
}

package gallery

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

const (
	magnetDirectory      = ".gallery-magnets"
	magnetMetadataSuffix = ".lt-metadata"
	magnetDirectSuffix   = ".direct.json"
	magnetMetadataLimit  = 30 << 20 // libtorrent's default max_metadata_size
)

// An existing data mount may already have content under this name. Claim an
// empty private directory, or reopen one whose catalog accounts for its jobs.
func openMagnetStore(data *os.Root) (*os.Root, error) {
	store, err := openPrivateMagnetDirectory(data, magnetDirectory)
	if err != nil {
		return nil, err
	}
	if err := validateMagnetStore(store); err != nil {
		store.Close()
		return nil, err
	}
	return store, nil
}

func openPrivateMagnetDirectory(parent *os.Root, name string) (*os.Root, error) {
	err := parent.Mkdir(name, 0700)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if err == nil {
		if err := syncResumeDirectory(parent, "."); err != nil {
			return nil, err
		}
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("magnet storage must be a private directory")
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	current, err := dir.Stat(".")
	if err != nil || !os.SameFile(current, info) {
		dir.Close()
		return nil, errors.New("magnet storage changed while opening")
	}
	return dir, nil
}

func singleMagnetFile(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && ok && stat.Nlink == 1
}

func validateMagnetStore(store *os.Root) error {
	const catalog = "queue.json"
	invalid := errors.New("unrecognized magnet storage contents")
	dir, err := store.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	// One catalog, bounded job history, and possibly interrupted atomic writes.
	// Read in batches instead of allocating for an unrelated directory tree.
	known := make(map[string]bool)
	direct := make(map[string]bool)
	catalogInfo, err := store.Lstat(catalog)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil {
		const maxCatalog = magnetHistorySize * privateRecordMaxBytes
		if !singleMagnetFile(catalogInfo) || catalogInfo.Size() > maxCatalog {
			return invalid
		}
		file, err := resumeFile(store, catalog, os.O_RDONLY)
		if err != nil {
			return err
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, maxCatalog+1))
		if err != nil {
			return err
		}
		raw = bytes.TrimSpace(raw)
		var jobs []struct {
			ID     string
			Direct bool
		}
		if len(raw) == 0 || len(raw) > maxCatalog || raw[0] != '[' || json.Unmarshal(raw, &jobs) != nil || len(jobs) > magnetHistorySize {
			return invalid
		}
		for _, job := range jobs {
			if !validResumeID(job.ID) || known[job.ID] {
				return invalid
			}
			known[job.ID] = true
			direct[job.ID] = job.Direct
		}
	}
	for {
		items, err := dir.ReadDir(64)
		for _, item := range items {
			switch {
			case catalogInfo == nil:
				return invalid
			case item.Name() == catalog, known[item.Name()] && item.IsDir():
				continue
			}
			owner, metadata := strings.CutSuffix(strings.TrimSuffix(item.Name(), ".tmp"), magnetMetadataSuffix)
			if metadata && known[owner] {
				info, err := item.Info()
				if err != nil || !validMetadataFile(info) {
					return invalid
				}
				continue
			}
			if owner, ok := strings.CutSuffix(strings.TrimSuffix(item.Name(), ".tmp"), magnetDirectSuffix); ok && direct[owner] {
				info, err := item.Info()
				if err != nil || !validDirectManifestFile(info) {
					return invalid
				}
				continue
			}
			if owner, ok := strings.CutSuffix(item.Name(), magnetDirectWorkSuffix); ok && direct[owner] {
				info, err := item.Info()
				if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
					return invalid
				}
				continue
			}
			suffix, ok := strings.CutPrefix(item.Name(), ".gallery-tmp-")
			if !ok || len(suffix) != 32 || strings.ToLower(suffix) != suffix {
				return invalid
			}
			if _, err := hex.DecodeString(suffix); err != nil {
				return invalid
			}
			info, err := item.Info()
			if err != nil || !singleMagnetFile(info) {
				return invalid
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func validMetadataFile(info fs.FileInfo) bool {
	return singleMagnetFile(info) && info.Size() <= magnetMetadataLimit
}

func validDirectManifestFile(info fs.FileInfo) bool {
	return singleMagnetFile(info) && info.Mode().Perm()&0077 == 0 && info.Size() <= magnetDirectManifestLimit
}

func magnetMetadataNames(id string) [2]string {
	return [2]string{id + magnetMetadataSuffix, id + magnetMetadataSuffix + ".tmp"}
}

func removeMagnetStage(store *os.Root, id string, direct bool) error {
	if !validResumeID(id) {
		return errors.New("invalid magnet task identifier")
	}
	for _, name := range magnetMetadataNames(id) {
		info, err := store.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !validMetadataFile(info) {
			return errors.New("invalid magnet metadata file")
		}
		if err := store.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if !direct {
		return store.RemoveAll(id)
	}
	for _, name := range []string{id + magnetDirectSuffix, id + magnetDirectSuffix + ".tmp"} {
		info, err := store.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !validDirectManifestFile(info) {
			return errors.New("invalid magnet target manifest")
		}
		if err := store.Remove(name); err != nil {
			return err
		}
	}
	return errors.Join(store.RemoveAll(id+magnetDirectWorkSuffix), store.RemoveAll(id))
}

func openMagnetStage(store *os.Root, id string, direct bool) (*os.Root, error) {
	if !validResumeID(id) {
		return nil, errors.New("invalid magnet task identifier")
	}
	for _, name := range magnetMetadataNames(id) {
		info, err := store.Lstat(name)
		if !errors.Is(err, fs.ErrNotExist) && (err != nil || !validMetadataFile(info)) {
			return nil, errors.New("invalid magnet metadata file")
		}
	}
	stage, err := openPrivateMagnetDirectory(store, id)
	if err != nil {
		return nil, err
	}
	if direct {
		_, err := store.Lstat(id + magnetDirectSuffix)
		if err == nil {
			if err := validateDirectMagnetStage(store, stage, id); err != nil {
				stage.Close()
				return nil, err
			}
			return stage, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			stage.Close()
			return nil, err
		}
		// A crash during preparation can leave private placeholder links.
		// Without a manifest none could have been exposed to the album.
		if err := store.RemoveAll(id + magnetDirectWorkSuffix); err != nil {
			stage.Close()
			return nil, err
		}
	}
	// The engine resumes in place and may open existing partial files for
	// writing. Check their types before giving the directory to the child.
	err = fs.WalkDir(stage.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil || !singleMagnetFile(info) {
			return errors.New("magnet staging contains a linked or special file")
		}
		return nil
	})
	if err != nil {
		stage.Close()
		return nil, err
	}
	return stage, nil
}

func hasMagnetCheckpoint(store *os.Root, id, hash string) bool {
	stage, err := store.OpenRoot(id)
	if err != nil {
		return false
	}
	defer stage.Close()
	if libtorrentMetadataMatches(store, id, hash) {
		// The engine rechecks existing pieces against the verified info
		// dictionary. Metadata by itself does not represent a partial file.
		hasData := false
		_, manifestErr := store.Lstat(id + magnetDirectSuffix)
		direct := manifestErr == nil && validateDirectMagnetStage(store, stage, id) == nil
		_ = fs.WalkDir(stage.FS(), ".", func(_ string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() {
				info, err := entry.Info()
				if err == nil && (singleMagnetFile(info) || direct && info.Mode().IsRegular()) && info.Size() > 0 {
					hasData = true
					return fs.SkipAll
				}
			}
			return err
		})
		return hasData
	}
	return legacyAria2Checkpoint(stage, hash)
}

func libtorrentMetadataMatches(store *os.Root, id, hash string) bool {
	f, err := resumeFile(store, id+magnetMetadataSuffix, os.O_RDONLY)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !validMetadataFile(info) || info.Size() == 0 {
		return false
	}
	// BitTorrent v1 identifies the raw info dictionary by SHA-1.
	digest := sha1.New()
	n, err := io.Copy(digest, io.LimitReader(f, magnetMetadataLimit+1))
	return err == nil && n == info.Size() && hex.EncodeToString(digest.Sum(nil)) == hash
}

// aria2 writes a control file beside the torrent's single file or root folder.
// Match its v1 BT header to this job, since actual payloads may also be named *.aria2.
// aria2 itself verifies the checkpoint and on-disk pieces when it resumes.
func legacyAria2Checkpoint(stage *os.Root, hash string) bool {
	names, err := fs.Glob(stage.FS(), "*.aria2")
	if err != nil {
		return false
	}
	for _, name := range names {
		payload, err := stage.Lstat(strings.TrimSuffix(name, ".aria2"))
		if err != nil || !(payload.IsDir() || singleMagnetFile(payload) && payload.Size() > 0) {
			continue
		}
		control, err := resumeFile(stage, name, os.O_RDONLY)
		if err != nil {
			continue
		}
		var header [30]byte
		_, err = io.ReadFull(control, header[:])
		control.Close()
		if err == nil && binary.BigEndian.Uint16(header[:2]) == 1 && header[5]&1 != 0 &&
			binary.BigEndian.Uint32(header[6:10]) == 20 && hex.EncodeToString(header[10:]) == hash {
			return true
		}
	}
	return false
}

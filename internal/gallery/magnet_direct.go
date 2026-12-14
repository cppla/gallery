package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const magnetDirectManifestLimit = 64 << 20
const magnetDirectWorkSuffix = ".direct-work"

var errMagnetDirectUnsupported = errors.New("此存储或上传规则需要在校验后保存文件")
var errMagnetOutputChanged = errors.New("下载文件在相册中已被移动或替换")

// The private file and the album entry are two names for the same bytes.
// Keep the identity of each entry so resumption and cancellation never take
// ownership of an unrelated file subsequently put at the same path.
type magnetDirectEntry struct {
	Device uint64
	Inode  uint64
	Size   int64 // -1 for directories
}

func directEntry(info fs.FileInfo, size int64) magnetDirectEntry {
	st := info.Sys().(*syscall.Stat_t)
	return magnetDirectEntry{uint64(st.Dev), uint64(st.Ino), size}
}

func (e magnetDirectEntry) matches(info fs.FileInfo) bool {
	return info != nil && (e.Size < 0 && info.IsDir() || e.Size >= 0 && info.Mode().IsRegular()) && directEntry(info, e.Size) == e
}

type magnetDirectManifest struct {
	Source  string
	Album   *magnetDirectEntry `json:",omitempty"` // Selected directory. Older reservations have no identity for it.
	Result  Item
	Entries map[string]magnetDirectEntry // original torrent paths, including its top-level entry
}

func readMagnetDirect(store *os.Root, id string) (*magnetDirectManifest, error) {
	f, err := resumeFile(store, id+magnetDirectSuffix, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	invalid := errors.New("无效的磁力下载文件记录")
	if !singleMagnetFile(info) || info.Size() > magnetDirectManifestLimit {
		return nil, invalid
	}
	raw, err := io.ReadAll(io.LimitReader(f, magnetDirectManifestLimit+1))
	if err != nil {
		return nil, err
	}
	var m magnetDirectManifest
	if len(raw) > magnetDirectManifestLimit || json.Unmarshal(raw, &m) != nil || !dataFilenameAllowed(m.Source) ||
		!fs.ValidPath(m.Result.Path) || m.Result.Path == "." || m.Album != nil && (m.Album.Size != -1 || m.Album.Inode == 0) {
		return nil, invalid
	}
	top, ok := m.Entries[m.Source]
	if !ok || (top.Size < 0) != m.Result.IsDir {
		return nil, invalid
	}
	for name, entry := range m.Entries {
		if !fs.ValidPath(name) || name != m.Source && !strings.HasPrefix(name, m.Source+"/") || entry.Inode == 0 || entry.Size < -1 {
			return nil, invalid
		}
		if name != m.Source {
			parent, ok := m.Entries[path.Dir(name)]
			if !ok || parent.Size >= 0 {
				return nil, invalid
			}
		}
	}
	return &m, nil
}

// A reservation belongs to the selected directory as well as to its name.
// Only an old reservation without a saved identity falls back to checking its children.
func (m *magnetDirectManifest) openAlbum(root *os.Root, dir string) (*os.Root, error) {
	album, err := root.OpenRoot(dir)
	if err != nil {
		if m != nil {
			// OpenRoot may return its own "not a directory" error for a regular
			// file. Stat also distinguishes that case from an inaccessible mount.
			info, statErr := root.Stat(dir)
			if errors.Is(statErr, fs.ErrNotExist) || errors.Is(statErr, unix.ENOTDIR) || statErr == nil && !info.IsDir() {
				return nil, errMagnetOutputChanged
			}
		}
		return nil, err
	}
	if m != nil && m.Album != nil {
		info, err := album.Stat(".")
		if err != nil {
			album.Close()
			return nil, err
		}
		if !m.Album.matches(info) {
			album.Close()
			return nil, errMagnetOutputChanged
		}
	}
	return album, nil
}

func validateDirectMagnetStage(store, stage *os.Root, id string) error {
	m, err := readMagnetDirect(store, id)
	if err != nil {
		return err
	}
	return fs.WalkDir(stage.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		e, ok := m.Entries[name]
		// A legacy checkpoint is always private. Only recorded payload inodes
		// can have a second name, and that name need not still exist.
		if ok && e.matches(info) && info.Sys().(*syscall.Stat_t).Nlink <= 2 || !ok && singleMagnetFile(info) {
			return nil
		}
		return errMagnetOutputChanged
	})
}

func (s *Server) prepareDirectMagnet(r *http.Request, store, stage *os.Root, job *magnetRecord, files map[string]int64) (*Item, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	r = withPathPolicyCache(r)
	m, err := readMagnetDirect(store, job.ID)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	dir := path.Join(".", job.Dir)
	if m != nil && path.Dir(m.Result.Path) != dir {
		return nil, errMagnetOutputChanged
	}
	album, err := m.openAlbum(s.fs(r), dir)
	if err != nil {
		return nil, err
	}
	defer album.Close()
	if _, err = s.destinationPath(r, job.Dir, true); err != nil {
		return nil, err
	}
	// MIME sniffing requires complete file contents. Such installations must
	// validate the bytes before making the file visible, as with a web upload.
	if strings.TrimSpace(s.strOpt(r, "upload_allowed_file_types")) != "" {
		if m != nil {
			return nil, errors.New("相册的上传类型规则已更改")
		}
		return nil, errMagnetDirectUnsupported
	}
	if len(files) == 0 {
		return nil, errors.New("下载结果没有文件")
	}
	source := ""
	names := make([]string, 0, len(files))
	sizes := make(map[string]int64, len(files))
	for name, size := range files {
		if !fs.ValidPath(name) || name == "." || size < 0 {
			return nil, errors.New("下载文件名无效")
		}
		parts := strings.Split(name, "/")
		for _, part := range parts {
			if !dataFilenameAllowed(part) {
				return nil, errors.New("下载文件名无效")
			}
		}
		if source == "" {
			source = parts[0]
		}
		if source != parts[0] {
			if m != nil {
				return nil, errMagnetOutputChanged
			}
			return nil, errMagnetDirectUnsupported
		}
		if max := s.intOpt(r, "upload_max_filesize"); max > 0 && size > max {
			return nil, errors.New("下载文件超过相册的单文件大小限制")
		}
		sizes[name] = size
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if _, file := files[parent]; file {
				return nil, errors.New("下载文件与目录重名")
			}
			sizes[parent] = -1
		}
	}
	for name := range sizes {
		names = append(names, name)
	}
	sort.Strings(names) // parents before children
	dest := source
	if m != nil {
		if m.Source != source || len(m.Entries) != len(sizes) {
			return nil, errMagnetOutputChanged
		}
		dest = path.Base(m.Result.Path)
	} else {
		dest, err = operationUnique(album, source, sizes[source] < 0)
		if err != nil {
			return nil, err
		}
	}
	for _, name := range names {
		original := path.Join(dir, name)
		isDir := sizes[name] < 0
		if err = s.checkPathName(r, original); err != nil {
			return nil, err
		}
		if err = s.checkFilters(r, original, isDir); err != nil {
			return nil, err
		}
		target := path.Join(dir, dest) + strings.TrimPrefix(name, source)
		if m != nil {
			e, ok := m.Entries[name]
			if !ok || e.Size != sizes[name] {
				return nil, errMagnetOutputChanged
			}
		}
		if _, err = s.destinationPath(r, target, isDir); err != nil {
			// A replacement can make its original children impossible to resolve
			// for policy checks. Preserve the checkpoint in that case.
			if m != nil {
				current, statErr := album.Lstat(dest + strings.TrimPrefix(name, source))
				if errors.Is(statErr, unix.ENOTDIR) || statErr == nil && !m.Entries[name].matches(current) {
					return nil, errMagnetOutputChanged
				}
			}
			return nil, err
		}
	}
	firstPreparation := m == nil
	if firstPreparation {
		m = &magnetDirectManifest{Source: source, Result: Item{Path: path.Join(dir, dest), IsDir: sizes[source] < 0}, Entries: make(map[string]magnetDirectEntry, len(sizes))}
		if err = s.buildMagnetMirror(r, store, stage, album, job.ID, m, names, sizes); err != nil {
			return nil, err
		}
	}
	// After a crash the mirror may be ready but not yet visible. Publishing an
	// empty mirror happens once, before the worker is permitted to write pieces.
	workName := job.ID + magnetDirectWorkSuffix
	info, err := store.Lstat(path.Join(workName, m.Source))
	if err == nil {
		if !m.Entries[m.Source].matches(info) {
			return nil, errMagnetOutputChanged
		}
		from, err := store.Open(workName)
		if err != nil {
			return nil, err
		}
		defer from.Close()
		to, err := album.Open(".")
		if err != nil {
			return nil, err
		}
		defer to.Close()
		err = renamePinnedAbsent(from, m.Source, to, dest, !m.Result.IsDir)
		if err != nil {
			// Separate bind mounts can report the same device yet reject rename.
			// Nothing has reached the album if the mount rejects this operation.
			if firstPreparation && (errors.Is(err, unix.EXDEV) || errors.Is(err, errExclusiveRenameUnsupported)) {
				if cleanupErr := store.RemoveAll(workName); cleanupErr != nil {
					return nil, cleanupErr
				}
				if cleanupErr := store.Remove(job.ID + magnetDirectSuffix); cleanupErr != nil {
					return nil, cleanupErr
				}
				return nil, errMagnetDirectUnsupported
			}
			if errors.Is(err, fs.ErrExist) {
				return nil, errMagnetOutputChanged
			}
			return nil, err
		}
		if err = syncResumeDirectory(album, "."); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err = m.walkAlbum(album, stage, nil); err != nil {
		return nil, err
	}
	return &m.Result, nil
}

func (s *Server) buildMagnetMirror(r *http.Request, store, stage, album *os.Root, id string, m *magnetDirectManifest, names []string, sizes map[string]int64) error {
	a, err := album.Stat(".")
	if err != nil {
		return err
	}
	b, err := stage.Stat(".")
	if err != nil {
		return err
	}
	parent := directEntry(a, -1)
	m.Album = &parent
	if parent.Device != directEntry(b, -1).Device {
		return errMagnetDirectUnsupported
	}
	workName := id + magnetDirectWorkSuffix
	// No manifest exists yet, so an interrupted mirror has never been public.
	if err = store.RemoveAll(workName); err != nil {
		return err
	}
	work, err := openPrivateMagnetDirectory(store, workName)
	if err != nil {
		return err
	}
	defer work.Close()
	saved := false
	defer func() {
		if !saved {
			_ = store.RemoveAll(workName)
		}
	}()
	for _, name := range names {
		if err := r.Context().Err(); err != nil {
			return err
		}
		size := sizes[name]
		if size < 0 {
			if err := stage.MkdirAll(name, 0700); err != nil {
				return err
			}
			if err := work.Mkdir(name, 0755); err != nil {
				return err
			}
		} else {
			f, err := stage.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
			if errors.Is(err, fs.ErrExist) {
				f, err = resumeFile(stage, name, os.O_RDONLY)
			}
			if err != nil {
				return err
			}
			info, err := f.Stat()
			if err == nil && (!singleMagnetFile(info) || info.Size() > size) {
				err = errMagnetOutputChanged
			}
			if err == nil {
				err = f.Chmod(0644)
			}
			if err = errors.Join(err, f.Close()); err != nil {
				return err
			}
			if err = linkMagnetEntry(stage, work, name, name); err != nil {
				if errors.Is(err, unix.EXDEV) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.EPERM) || errors.Is(err, unix.ENOSYS) {
					return errMagnetDirectUnsupported
				}
				return err
			}
			alias, err := work.Lstat(name)
			if err != nil {
				return err
			}
			if !os.SameFile(info, alias) {
				return errMagnetOutputChanged
			}
			if alias.Sys().(*syscall.Stat_t).Nlink != 2 {
				return errMagnetDirectUnsupported
			}
		}
		info, err := work.Lstat(name)
		if err != nil {
			return err
		}
		entry := directEntry(info, size)
		if entry.Inode == 0 {
			return errMagnetDirectUnsupported
		}
		m.Entries[name] = entry
	}
	// Make both names durable before a restart may use the manifest to resume.
	for i := len(names) - 1; i >= 0; i-- {
		if sizes[names[i]] < 0 {
			if err := syncResumeDirectory(stage, names[i]); err != nil {
				return err
			}
			if err := syncResumeDirectory(work, names[i]); err != nil {
				return err
			}
		}
	}
	if err := syncResumeDirectory(stage, "."); err != nil {
		return err
	}
	if err := syncResumeDirectory(work, "."); err != nil {
		return err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(raw) > magnetDirectManifestLimit {
		return errMagnetDirectUnsupported
	}
	if err = operationAtomicWrite(r.Context(), store, id+magnetDirectSuffix, bytes.NewReader(raw), int64(len(raw)), 0600); err != nil {
		return err
	}
	saved = true
	return syncResumeDirectory(store, ".")
}

func linkMagnetEntry(from, to *os.Root, source, target string) error {
	src, err := from.Open(path.Dir(source))
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := to.Open(path.Dir(target))
	if err != nil {
		return err
	}
	defer dst.Close()
	return unix.Linkat(int(src.Fd()), path.Base(source), int(dst.Fd()), path.Base(target), 0)
}

// Descend only into pinned directories from this job. During cleanup, retain
// replacements, symlinks and directories that now contain somebody else's files.
func (m *magnetDirectManifest) walkAlbum(album, stage *os.Root, visit func(string, *os.Root, string) error) error {
	children := make(map[string][]string)
	for name := range m.Entries {
		if name != m.Source {
			parent := path.Dir(name)
			children[parent] = append(children[parent], name)
		}
	}
	var walk func(string, *os.Root, string) error
	walk = func(name string, parent *os.Root, base string) error {
		entry := m.Entries[name]
		info, err := parent.Lstat(base)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		// Restore a missing public file only when its parent is still ours.
		// A moved file still has a second name, so it cannot be relinked here.
		restore := errors.Is(err, fs.ErrNotExist) && stage != nil && entry.Size >= 0 && (name != m.Source || m.Album != nil)
		if !restore && !entry.matches(info) {
			if stage == nil {
				return nil
			}
			return errMagnetOutputChanged
		}
		if entry.Size < 0 {
			sub, err := parent.OpenRoot(base)
			if err != nil {
				return err
			}
			defer sub.Close()
			opened, err := sub.Stat(".")
			if err != nil || !entry.matches(opened) {
				return errMagnetOutputChanged
			}
			for _, n := range children[name] {
				if err := walk(n, sub, path.Base(n)); err != nil {
					return err
				}
			}
		} else if stage != nil {
			wantLinks := uint64(2)
			if restore {
				wantLinks = 1
			}
			priv, err := stage.Lstat(name)
			if err != nil || !entry.matches(priv) || uint64(priv.Sys().(*syscall.Stat_t).Nlink) != wantLinks {
				return errMagnetOutputChanged
			}
		}
		if visit != nil {
			if err := visit(name, parent, base); err != nil {
				return err
			}
		}
		if restore {
			if err := linkMagnetEntry(stage, parent, name, base); err != nil {
				if errors.Is(err, fs.ErrExist) {
					return errMagnetOutputChanged
				}
				return err
			}
			return syncResumeDirectory(parent, ".")
		}
		return nil
	}
	return walk(m.Source, album, path.Base(m.Result.Path))
}

func (s *Server) finishDirectMagnet(ctx context.Context, r *http.Request, store, stage *os.Root, job *magnetRecord) (*Item, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	r = withPathPolicyCache(r)
	m, err := readMagnetDirect(store, job.ID)
	if err != nil {
		return nil, err
	}
	if path.Dir(m.Result.Path) != path.Join(".", job.Dir) {
		return nil, errMagnetOutputChanged
	}
	album, err := m.openAlbum(s.fs(r), path.Dir(m.Result.Path))
	if err != nil {
		return nil, err
	}
	defer album.Close()
	err = m.walkAlbum(album, stage, func(name string, parent *os.Root, base string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry := m.Entries[name]
		target := m.Result.Path + strings.TrimPrefix(name, m.Source)
		if _, err := s.destinationPath(r, target, entry.Size < 0); err != nil {
			return err
		}
		if entry.Size < 0 {
			return nil
		}
		priv, err := stage.Lstat(name)
		if err != nil || !entry.matches(priv) || entry.Size != priv.Size() {
			return errMagnetOutputChanged
		}
		if max := s.intOpt(r, "upload_max_filesize"); max > 0 && entry.Size > max {
			return errors.New("下载文件超过相册的单文件大小限制")
		}
		if s.strOpt(r, "upload_allowed_file_types") == "" {
			return nil
		}
		f, err := resumeFile(stage, name, os.O_RDONLY)
		if err != nil {
			return err
		}
		defer f.Close()
		return s.validateUploadType(r, f, base)
	})
	if err != nil {
		return nil, err
	}
	return &m.Result, nil
}

func (s *Server) discardDirectMagnet(store *os.Root, job *magnetRecord) error {
	m, err := readMagnetDirect(store, job.ID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if path.Dir(m.Result.Path) != path.Join(".", job.Dir) {
		return errMagnetOutputChanged
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	album, err := m.openAlbum(s.root, path.Dir(m.Result.Path))
	if errors.Is(err, errMagnetOutputChanged) {
		return nil
	}
	if err != nil {
		return err
	}
	defer album.Close()
	removedChild := make(map[string]bool)
	return m.walkAlbum(album, nil, func(name string, parent *os.Root, base string) error {
		// Only remove this name if it still refers to our inode.
		info, err := parent.Lstat(base)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !m.Entries[name].matches(info) || info.IsDir() && !removedChild[name] {
			return nil
		}
		err = parent.Remove(base)
		if err == nil {
			removedChild[path.Dir(name)] = true
		}
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST) {
			return nil
		}
		return err
	})
}

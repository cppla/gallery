package gallery

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

// The engine has exited before import starts. Its private staging directory
// contains only payload, including legitimate files named *.torrent or *.aria2.
func (s *Server) importMagnet(ctx context.Context, r *http.Request, dir, staging string) (*Item, error) {
	if !s.deploymentAdmin(r) || !s.allowed(r, "upload") {
		return nil, errors.New("没有向相册导入文件的权限")
	}
	r = withPathPolicyCache(r)
	dir, err := s.destinationPath(r, dir, true)
	if err != nil {
		return nil, err
	}
	album, err := s.fs(r).OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer album.Close()
	source, err := os.OpenRoot(staging)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	temp := ".gallery-tmp-" + randomID()
	if err := album.Mkdir(temp, 0700); err != nil {
		return nil, err
	}
	defer album.RemoveAll(temp)
	work, err := album.OpenRoot(temp)
	if err != nil {
		return nil, err
	}
	defer work.Close()

	// Prepare even a cross-filesystem download on the album's volume before
	// taking the mutation lock. Only complete top-level entries are published.
	files := 0
	err = fs.WalkDir(source.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || name == "." {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !dataFilenameAllowed(entry.Name()) {
			return errors.New("下载内容中的文件名无效")
		}
		dest := path.Join(dir, name)
		if err := s.checkPathName(r, dest); err != nil {
			return err
		}
		if err := s.checkFilters(r, dest, entry.IsDir()); err != nil {
			return err
		}
		if entry.IsDir() {
			return work.Mkdir(name, 0755)
		}
		if !entry.Type().IsRegular() {
			return errors.New("下载内容中包含链接或特殊文件")
		}
		files++
		return s.prepareMagnetFile(ctx, r, source, work, name)
	})
	if err != nil {
		return nil, err
	}
	if files == 0 {
		return nil, errors.New("下载结果没有可导入的文件")
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	if _, err := s.destinationPath(r, dir, true); err != nil {
		return nil, err
	}
	current, err := s.fs(r).Stat(dir)
	if err != nil {
		return nil, err
	}
	opened, err := album.Stat(".")
	if err != nil || !os.SameFile(opened, current) {
		return nil, errors.New("下载期间目标相册已更改")
	}
	entries, err := fs.ReadDir(work.FS(), ".")
	if err != nil {
		return nil, err
	}
	type publication struct {
		name, dest string
		info       fs.FileInfo
	}
	var published []publication
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			break
		}
		var dest string
		dest, err = operationUnique(album, entry.Name(), entry.IsDir())
		if err != nil {
			break
		}
		// A collision suffix can change the outcome of a configured filter.
		err = fs.WalkDir(work.FS(), entry.Name(), func(name string, item fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			target := path.Join(dir, dest) + strings.TrimPrefix(name, entry.Name())
			_, err := s.destinationPath(r, target, item.IsDir())
			return err
		})
		if err != nil {
			break
		}
		var info fs.FileInfo
		if info, err = entry.Info(); err != nil {
			break
		}
		if err = renameAbsent(album, path.Join(temp, entry.Name()), dest); err != nil {
			break
		}
		published = append(published, publication{entry.Name(), dest, info})
	}
	if err != nil {
		for _, pub := range published {
			// A host process may also write to a mounted album. Roll back
			// only the entry we published and never replace any other name.
			if info, e := album.Lstat(pub.dest); e == nil && os.SameFile(pub.info, info) {
				err = errors.Join(err, renameAbsent(album, pub.dest, path.Join(temp, pub.name)))
			}
		}
		return nil, err
	}
	if len(published) != 1 {
		return nil, nil
	}
	result := published[0]
	return &Item{Path: path.Join(dir, result.dest), IsDir: result.info.IsDir()}, nil
}

func (s *Server) prepareMagnetFile(ctx context.Context, r *http.Request, source, work *os.Root, name string) error {
	f, err := resumeFile(source, name, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !singleMagnetFile(info) {
		return errors.New("下载内容中包含硬链接")
	}
	if max := s.intOpt(r, "upload_max_filesize"); max > 0 && info.Size() > max {
		return errors.New("下载文件超过相册的单文件大小限制")
	}
	if err := s.validateUploadType(r, f, path.Base(name)); err != nil {
		return err
	}
	// A normal single-mount installation can publish even very large payloads
	// without a second copy. Link between pinned parent directories and verify
	// the new entry against the inspected descriptor before accepting it.
	parent := path.Dir(name)
	from, err := source.Open(parent)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := work.Open(parent)
	if err != nil {
		return err
	}
	defer to.Close()
	base := path.Base(name)
	if err := unix.Linkat(int(from.Fd()), base, int(to.Fd()), base, 0); err == nil {
		linked, err := work.Lstat(name)
		if err != nil || !os.SameFile(info, linked) {
			return errors.New("下载文件在导入过程中发生变化")
		}
		return f.Chmod(0644)
	}
	// Cross-device destinations and filesystems without hard links still
	// work. Exclusive creation also detects names that alias on this volume.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	out, err := work.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	n, err := operationCopy(ctx, out, f, info.Size())
	if err == nil && n != info.Size() {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}

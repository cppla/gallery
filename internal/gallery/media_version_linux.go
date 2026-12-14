//go:build linux

package gallery

import (
	"fmt"
	"io/fs"
	"syscall"
)

// ctime changes on writes even when an uploader restores mtime. Inode and
// device distinguish atomic replacements and different mounted filesystems.
// These are filesystem version markers, not a content hash or an atomic
// snapshot against another process modifying the source during a request.
func mediaFileVersion(info fs.FileInfo) (string, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat == nil || stat.Ino == 0 || (stat.Ctim.Sec == 0 && stat.Ctim.Nsec == 0) {
		return "", false
	}
	return fmt.Sprintf("%d:%d:%d:%d", stat.Dev, stat.Ino, stat.Ctim.Sec, stat.Ctim.Nsec), true
}

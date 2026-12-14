//go:build darwin

package gallery

import (
	"fmt"
	"io/fs"
	"syscall"
)

func mediaFileVersion(info fs.FileInfo) (string, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat == nil || stat.Ino == 0 || (stat.Ctimespec.Sec == 0 && stat.Ctimespec.Nsec == 0) {
		return "", false
	}
	return fmt.Sprintf("%d:%d:%d:%d", stat.Dev, stat.Ino, stat.Ctimespec.Sec, stat.Ctimespec.Nsec), true
}

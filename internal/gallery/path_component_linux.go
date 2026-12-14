//go:build linux

package gallery

import (
	"os"
	"syscall"
	"time"
)

// /proc/self/fd is not authoritative spelling: virtual/casefold mounts may
// retain the caller's alias in a dentry. Use the real directory-name index.
func filesystemEntryName(_ *os.Root, _, _ string, _ os.FileInfo) (string, error) {
	return "", errPathSpelling
}

func pathDirectoryChangeTime(info os.FileInfo) time.Time {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(int64(stat.Ctim.Sec), int64(stat.Ctim.Nsec))
	}
	return time.Time{}
}

//go:build !linux && !darwin

package gallery

import (
	"os"
	"time"
)

// Other platforms use bounded rooted directory enumeration. Do not retain an
// index without a reliable change timestamp for detecting case-only renames.
func filesystemEntryName(_ *os.Root, _, _ string, _ os.FileInfo) (string, error) {
	return "", errPathSpelling
}

func pathDirectoryChangeTime(_ os.FileInfo) time.Time { return time.Time{} }

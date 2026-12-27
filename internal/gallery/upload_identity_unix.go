//go:build linux || darwin

package gallery

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"syscall"
)

// Uploads are identified before publication. A rename (and removing the
// resumable upload's staging links) changes ctime but preserves this identity.
func uploadedFileIdentity(root string, info fs.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil || st.Ino == 0 {
		return ""
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "upload-v1\x00%s\x00%d:%d:%d:%d",
		root, st.Dev, st.Ino, info.Size(), info.ModTime().UnixNano()))
	return hex.EncodeToString(sum[:])
}

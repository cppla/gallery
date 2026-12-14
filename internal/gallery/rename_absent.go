//go:build darwin || linux

package gallery

import (
	"os"
	"path"

	"golang.org/x/sys/unix"
)

// Operate on single names relative to already rooted directory descriptors.
// A collision at the instant of publication leaves both objects intact.
func renameAbsentWithLinkFallback(root *os.Root, source, target string, allowLink bool) error {
	from, err := root.Open(path.Dir(source))
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := root.Open(path.Dir(target))
	if err != nil {
		return err
	}
	defer to.Close()
	return renamePinnedAbsent(from, path.Base(source), to, path.Base(target), allowLink)
}

func renamePinnedAbsent(from *os.File, oldName string, to *os.File, newName string, allowLink bool) error {
	fromFD, toFD := int(from.Fd()), int(to.Fd())
	err := renameAtAbsent(fromFD, oldName, toFD, newName)
	if err != unix.EOPNOTSUPP && err != unix.ENOSYS && err != unix.EINVAL {
		return err
	}
	if !allowLink {
		return errExclusiveRenameUnsupported
	}
	// Older kernels and some mounted filesystems support hard links without
	// exclusive rename. linkat never replaces an entry, including a symlink.
	if err = unix.Linkat(fromFD, oldName, toFD, newName, 0); err != nil {
		return err
	}
	return unix.Unlinkat(fromFD, oldName, 0)
}

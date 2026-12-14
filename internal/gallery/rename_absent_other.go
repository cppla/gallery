//go:build !darwin && !linux

package gallery

import "os"

func renamePinnedAbsent(from *os.File, oldName string, to *os.File, newName string, allowLink bool) error {
	return errExclusiveRenameUnsupported
}

func renameAbsentWithLinkFallback(root *os.Root, source, target string, allowLink bool) error {
	if !allowLink {
		return errExclusiveRenameUnsupported
	}
	if err := root.Link(source, target); err != nil {
		return err
	}
	return root.Remove(source)
}

package gallery

import "golang.org/x/sys/unix"

func renameAtAbsent(from int, source string, to int, target string) error {
	return unix.RenameatxNp(from, source, to, target, unix.RENAME_EXCL)
}

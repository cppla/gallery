//go:build darwin

package gallery

import (
	"encoding/binary"
	"os"
	"syscall"
	"time"
	"unsafe"
)

func pathDirectoryChangeTime(info os.FileInfo) time.Time {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(stat.Ctimespec.Sec, stat.Ctimespec.Nsec)
	}
	return time.Time{}
}

// Darwin sys/syscall.h and sys/attr.h define getattrlistat(476),
// ATTR_BIT_MAP_COUNT(5), ATTR_CMN_NAME(1), and FSOPT_NOFOLLOW(1).
// getattrlistat reads the entry name relative to an already rooted parent
// descriptor. Unlike Root.OpenFile(O_SYMLINK), it does not resolve the final
// symlink and it never opens the file's contents (including FIFOs).
func filesystemEntryName(root *os.Root, parent, component string, _ os.FileInfo) (string, error) {
	f, err := root.Open(parent)
	if err != nil {
		return "", err
	}
	defer f.Close()
	name, err := syscall.BytePtrFromString(component)
	if err != nil {
		return "", err
	}
	attributes := struct {
		BitmapCount                     uint16
		Reserved                        uint16
		Common, Volume, Dir, File, Fork uint32
	}{BitmapCount: 5, Common: 1}
	var data [4096]byte
	connection, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	var errno syscall.Errno
	if err = connection.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall6(476, fd, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1)
	}); err != nil {
		return "", err
	}
	if errno != 0 {
		return "", errno
	}
	// The returned buffer is a length word followed by attrreference_t:
	// signed offset relative to that reference, and a NUL-inclusive length.
	length := int64(binary.LittleEndian.Uint32(data[:4]))
	offset := int64(int32(binary.LittleEndian.Uint32(data[4:8])))
	nameLength := int64(binary.LittleEndian.Uint32(data[8:12]))
	start := int64(4) + offset
	if length < 12 || length > int64(len(data)) || start < 12 || nameLength < 2 || nameLength > length || start > length-nameLength || data[start+nameLength-1] != 0 {
		return "", errPathSpelling
	}
	return string(data[start : start+nameLength-1]), nil
}

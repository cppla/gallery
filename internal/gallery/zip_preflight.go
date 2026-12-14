package gallery

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// Bound metadata independently of compressed data and uncompressed file sizes.
// This is a per-archive parsing limit, not a process memory limit.
const zipDirectoryMaxBytes = 16 << 20

const (
	zipDirectorySignature = 0x02014b50
	zipEndSignature       = 0x06054b50
	zip64EndSignature     = 0x06064b50
	zip64LocatorSignature = 0x07064b50
)

var (
	errZIPFormat        = errors.New("Invalid or inconsistent ZIP directory")
	errZIPMetadataLimit = errors.New("Archive directory exceeds 16 MiB metadata limit")
	errZIPEntryLimit    = errors.New("Archive has too many entries")
)

type zipDirectoryLocation struct {
	end, offset, size int64
	entries           uint64
}

// openBoundedZIP never gives archive/zip unvalidated directory records. The
// original metadata is frozen, counted and replaced by a canonical footer;
// archive/zip therefore cannot follow a different directory offset or trust an
// unchecked entry count for allocation. File data stays on disk.
func openBoundedZIP(ctx context.Context, source io.ReaderAt, size, maxEntries int64) (*zip.Reader, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxEntries < 1 {
		return nil, errZIPEntryLimit
	}
	location, err := locateZIPDirectory(ctx, source, size)
	if err != nil {
		return nil, err
	}
	if location.size > zipDirectoryMaxBytes {
		return nil, errZIPMetadataLimit
	}
	if location.entries > uint64(maxEntries) {
		return nil, errZIPEntryLimit
	}
	// Account for self-extracting prefixes. Some writers include the prefix in
	// their offsets and others do not. A directory at its declared offset takes
	// precedence, as in archive/zip, but all parsing below uses the frozen range.
	physical := location.end - location.size
	base := physical - location.offset
	if base > 0 && location.size >= 46 {
		var signature [4]byte
		if err = readZIPAt(ctx, source, signature[:], location.offset); err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint32(signature[:]) == zipDirectorySignature {
			physical, base = location.offset, 0
		}
	}
	metadata := make([]byte, int(location.size)+98)
	directory := metadata[:int(location.size)]
	if err = readZIPAt(ctx, source, directory, physical); err != nil {
		return nil, err
	}
	count, err := countZIPDirectory(ctx, directory, maxEntries)
	if err != nil {
		return nil, err
	}
	if uint64(count) != location.entries {
		return nil, errZIPFormat
	}
	// Always use ZIP64 for the private view so large source offsets don't need
	// narrowing. No original comment/footer is exposed to the standard parser.
	zip64Offset := location.offset + location.size
	if zip64Offset > math.MaxInt64-98 {
		return nil, errZIPFormat
	}
	footer := metadata[len(directory):]
	put32, put64 := binary.LittleEndian.PutUint32, binary.LittleEndian.PutUint64
	put32(footer[0:4], zip64EndSignature)
	put64(footer[4:12], 44)
	binary.LittleEndian.PutUint16(footer[12:14], 45)
	binary.LittleEndian.PutUint16(footer[14:16], 45)
	put64(footer[24:32], uint64(count))
	put64(footer[32:40], uint64(count))
	put64(footer[40:48], uint64(len(directory)))
	put64(footer[48:56], uint64(location.offset))
	put32(footer[56:60], zip64LocatorSignature)
	put64(footer[64:72], uint64(zip64Offset))
	put32(footer[72:76], 1)
	put32(footer[76:80], zipEndSignature)
	put32(footer[84:88], math.MaxUint32) // Both 16-bit record counts are sentinels.
	put32(footer[88:92], math.MaxUint32)
	put32(footer[92:96], math.MaxUint32)
	view := &zipDirectoryView{
		ctx: ctx, data: io.NewSectionReader(source, base, location.offset),
		directoryOffset: location.offset, metadata: metadata,
	}
	reader, err := zip.NewReader(view, zip64Offset+98)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errZIPFormat
	}
	if int64(len(reader.File)) != count {
		return nil, errZIPFormat
	}
	return reader, nil
}

// The search and fixed-size ZIP64 reads are bounded before any size supplied by
// the archive is used for allocation. Spanned archives are not supported.
func locateZIPDirectory(ctx context.Context, source io.ReaderAt, size int64) (zipDirectoryLocation, error) {
	var location zipDirectoryLocation
	if size < 22 {
		return location, errZIPFormat
	}
	tail := make([]byte, int(min(size, 65<<10)))
	if err := readZIPAt(ctx, source, tail, size-int64(len(tail))); err != nil {
		return location, err
	}
	u16, u32, u64 := binary.LittleEndian.Uint16, binary.LittleEndian.Uint32, binary.LittleEndian.Uint64
	pos := len(tail) - 22
	for ; pos >= 0; pos-- {
		if u32(tail[pos:pos+4]) == zipEndSignature {
			break
		}
	}
	if pos < 0 || int(u16(tail[pos+20:pos+22])) > len(tail)-pos-22 {
		return location, errZIPFormat
	}
	end := tail[pos:]
	if u16(end[4:6]) != 0 || u16(end[6:8]) != 0 || u16(end[8:10]) != u16(end[10:12]) {
		return location, errZIPFormat
	}
	location.end = size - int64(len(tail)) + int64(pos)
	location.entries = uint64(u16(end[10:12]))
	directorySize, directoryOffset := uint64(u32(end[12:16])), uint64(u32(end[16:20]))
	if location.entries == math.MaxUint16 || directorySize == math.MaxUint32 || directoryOffset == math.MaxUint32 {
		var locator [20]byte
		if location.end < 20 {
			return location, errZIPFormat
		}
		if err := readZIPAt(ctx, source, locator[:], location.end-20); err != nil {
			return location, err
		}
		if u32(locator[:4]) != zip64LocatorSignature {
			// A classic archive may contain exactly 65535 records without ZIP64.
			if directorySize == math.MaxUint32 || directoryOffset == math.MaxUint32 {
				return location, errZIPFormat
			}
		} else {
			if u32(locator[4:8]) != 0 || u32(locator[16:20]) != 1 || location.end < 76 {
				return location, errZIPFormat
			}
			position := u64(locator[8:16])
			if position > uint64(location.end-76) {
				return location, errZIPFormat
			}
			var record [56]byte
			if err := readZIPAt(ctx, source, record[:], int64(position)); err != nil {
				return location, err
			}
			if u32(record[:4]) != zip64EndSignature || u64(record[4:12]) != uint64(location.end-20)-position-12 ||
				u32(record[16:20]) != 0 || u32(record[20:24]) != 0 || u64(record[24:32]) != u64(record[32:40]) {
				return location, errZIPFormat
			}
			location.end = int64(position)
			location.entries = u64(record[32:40])
			directorySize, directoryOffset = u64(record[40:48]), u64(record[48:56])
		}
	}
	// Check by subtraction before converting or adding untrusted 64-bit fields.
	if directorySize > uint64(location.end) || directoryOffset > uint64(location.end)-directorySize {
		return location, errZIPFormat
	}
	location.size, location.offset = int64(directorySize), int64(directoryOffset)
	return location, nil
}

func countZIPDirectory(ctx context.Context, directory []byte, maxEntries int64) (int64, error) {
	var count int64
	for len(directory) != 0 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		// An optional central directory digital signature is a terminal record.
		if len(directory) >= 6 && binary.LittleEndian.Uint32(directory[:4]) == 0x05054b50 &&
			int(binary.LittleEndian.Uint16(directory[4:6])) == len(directory)-6 {
			break
		}
		if len(directory) < 46 || binary.LittleEndian.Uint32(directory[:4]) != zipDirectorySignature {
			return 0, errZIPFormat
		}
		if count >= maxEntries {
			return 0, errZIPEntryLimit
		}
		u16 := binary.LittleEndian.Uint16
		recordSize := 46 + int(u16(directory[28:30])) + int(u16(directory[30:32])) + int(u16(directory[32:34]))
		if recordSize > len(directory) || u16(directory[34:36]) != 0 {
			return 0, errZIPFormat
		}
		count++
		directory = directory[recordSize:]
	}
	return count, nil
}

// readZIPAt checks cancellation between bounded reads, including while taking
// the metadata snapshot. Archive data is never loaded wholesale into memory.
func readZIPAt(ctx context.Context, source io.ReaderAt, p []byte, off int64) error {
	for len(p) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		next := min(len(p), 64<<10)
		n, err := source.ReadAt(p[:next], off)
		if n != next {
			return errZIPFormat
		}
		if err != nil {
			return err
		}
		p, off = p[next:], off+int64(next)
	}
	return nil
}

// Data offsets retain their original meaning relative to the archive base.
// Reads at/after the central directory always use the checked snapshot, even
// if an external process rewrites the original file after preflight.
type zipDirectoryView struct {
	ctx             context.Context
	data            io.ReaderAt
	directoryOffset int64
	metadata        []byte
}

func (v *zipDirectoryView) ReadAt(p []byte, off int64) (int, error) {
	if err := v.ctx.Err(); err != nil {
		return 0, err
	}
	if off < 0 {
		return 0, errZIPFormat
	}
	want, n := len(p), 0
	if off < v.directoryOffset {
		next := int(min(int64(len(p)), v.directoryOffset-off))
		var err error
		n, err = v.data.ReadAt(p[:next], off)
		if err != nil {
			return n, err
		}
		if n != next {
			return n, io.ErrUnexpectedEOF
		}
		p, off = p[n:], off+int64(n)
	}
	if len(p) != 0 && off-v.directoryOffset < int64(len(v.metadata)) {
		n += copy(p, v.metadata[off-v.directoryOffset:])
	}
	if n < want {
		return n, io.EOF
	}
	return n, nil
}

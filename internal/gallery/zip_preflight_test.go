package gallery

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type boundedZIPMember struct {
	name, contents string
	method         uint16
}

// All fixtures are small ordinary archives. These tests exercise format
// compatibility and low configured limits, not process resource exhaustion.
func boundedZIPFixture(t *testing.T, prefix []byte, absoluteOffsets bool, members []boundedZIPMember, comment string) []byte {
	t.Helper()
	var b bytes.Buffer
	b.Write(prefix)
	w := zip.NewWriter(&b)
	if absoluteOffsets {
		w.SetOffset(int64(len(prefix)))
	}
	if err := w.SetComment(comment); err != nil {
		t.Fatal(err)
	}
	for _, member := range members {
		header := &zip.FileHeader{Name: member.name, Method: member.method, Comment: "small member fixture"}
		out, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(out, member.contents); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func assertBoundedZIPContents(t *testing.T, reader *zip.Reader, members []boundedZIPMember) {
	t.Helper()
	if len(reader.File) != len(members) {
		t.Fatalf("entry count: got %d, want %d", len(reader.File), len(members))
	}
	for i, member := range members {
		file := reader.File[i]
		if file.Name != member.name || file.Comment != "small member fixture" {
			t.Fatalf("entry metadata: got %q / %q", file.Name, file.Comment)
		}
		in, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		contents, readErr := io.ReadAll(io.LimitReader(in, 4096))
		closeErr := in.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("read %s: %v / %v", member.name, readErr, closeErr)
		}
		if string(contents) != member.contents {
			t.Fatalf("contents of %s: got %q, want %q", member.name, contents, member.contents)
		}
	}
}

func TestBoundedZIPOrdinaryCompatibility(t *testing.T) {
	members := []boundedZIPMember{
		{"folder/", "", zip.Store},
		{"folder/stored.txt", "stored data", zip.Store},
		{"folder/说明.txt", "你好，ZIP", zip.Deflate},
	}
	for _, tc := range []struct {
		name            string
		prefix          []byte
		absoluteOffsets bool
	}{
		{name: "ordinary"},
		{name: "relative-prefix", prefix: []byte("small SFX fixture\n")},
		{name: "absolute-prefix", prefix: []byte("small SFX fixture\n"), absoluteOffsets: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := boundedZIPFixture(t, tc.prefix, tc.absoluteOffsets, members, "archive comment 注释")
			// The fixture itself must also be accepted by the standard reader.
			ordinary, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			assertBoundedZIPContents(t, ordinary, members)
			reader, err := openBoundedZIP(context.Background(), bytes.NewReader(data), int64(len(data)), int64(len(members)))
			if err != nil {
				t.Fatal(err)
			}
			assertBoundedZIPContents(t, reader, members)
		})
	}
}

// Use legal ZIP64 end records for a tiny archive, avoiding large files or
// sparse-file fixtures. Local headers and the central directory are unchanged.
func boundedZIP64Fixture(t *testing.T, data []byte) []byte {
	t.Helper()
	const endLength = 22
	if len(data) < endLength {
		t.Fatal("missing fixture EOCD")
	}
	endOffset := len(data) - endLength
	end := data[endOffset:]
	if binary.LittleEndian.Uint32(end) != 0x06054b50 || binary.LittleEndian.Uint16(end[20:]) != 0 {
		t.Fatal("ZIP64 fixture requires a normal ZIP without an archive comment")
	}
	count := uint64(binary.LittleEndian.Uint16(end[10:]))
	directorySize := uint64(binary.LittleEndian.Uint32(end[12:]))
	directoryOffset := uint64(binary.LittleEndian.Uint32(end[16:]))
	footer := make([]byte, 56+20+endLength)
	binary.LittleEndian.PutUint32(footer[0:], 0x06064b50)
	binary.LittleEndian.PutUint64(footer[4:], 44)
	binary.LittleEndian.PutUint16(footer[12:], 45)
	binary.LittleEndian.PutUint16(footer[14:], 45)
	binary.LittleEndian.PutUint64(footer[24:], count)
	binary.LittleEndian.PutUint64(footer[32:], count)
	binary.LittleEndian.PutUint64(footer[40:], directorySize)
	binary.LittleEndian.PutUint64(footer[48:], directoryOffset)
	binary.LittleEndian.PutUint32(footer[56:], 0x07064b50)
	binary.LittleEndian.PutUint64(footer[64:], uint64(endOffset))
	binary.LittleEndian.PutUint32(footer[72:], 1)
	binary.LittleEndian.PutUint32(footer[76:], 0x06054b50)
	binary.LittleEndian.PutUint16(footer[84:], 0xffff)
	binary.LittleEndian.PutUint16(footer[86:], 0xffff)
	binary.LittleEndian.PutUint32(footer[88:], 0xffffffff)
	binary.LittleEndian.PutUint32(footer[92:], 0xffffffff)
	result := append([]byte(nil), data[:endOffset]...)
	return append(result, footer...)
}

func TestBoundedZIP64Compatibility(t *testing.T) {
	members := []boundedZIPMember{{"stored.txt", "ZIP64 stored", zip.Store}, {"说明.txt", "ZIP64 压缩", zip.Deflate}}
	data := boundedZIP64Fixture(t, boundedZIPFixture(t, nil, false, members, ""))
	ordinary, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	assertBoundedZIPContents(t, ordinary, members)
	reader, err := openBoundedZIP(context.Background(), bytes.NewReader(data), int64(len(data)), int64(len(members)))
	if err != nil {
		t.Fatal(err)
	}
	assertBoundedZIPContents(t, reader, members)
}

func TestBoundedZIPEmptyCompatibility(t *testing.T) {
	data := boundedZIPFixture(t, nil, false, nil, "")
	for _, fixture := range [][]byte{data, boundedZIP64Fixture(t, data)} {
		reader, err := openBoundedZIP(context.Background(), bytes.NewReader(fixture), int64(len(fixture)), 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(reader.File) != 0 {
			t.Fatalf("empty archive has %d entries", len(reader.File))
		}
	}
}

func TestBoundedZIPEntryLimit(t *testing.T) {
	members := []boundedZIPMember{{"one.txt", "one", zip.Store}, {"two.txt", "two", zip.Deflate}}
	data := boundedZIPFixture(t, nil, false, members, "")
	for _, fixture := range [][]byte{data, boundedZIP64Fixture(t, data)} {
		if _, err := openBoundedZIP(context.Background(), bytes.NewReader(fixture), int64(len(fixture)), 1); err == nil {
			t.Fatal("two-entry archive accepted with a one-entry limit")
		}
		reader, err := openBoundedZIP(context.Background(), bytes.NewReader(fixture), int64(len(fixture)), 2)
		if err != nil {
			t.Fatal(err)
		}
		assertBoundedZIPContents(t, reader, members)
	}
}

type boundedZIPUnexpectedRead struct{ reads int }

func (r *boundedZIPUnexpectedRead) ReadAt(_ []byte, _ int64) (int, error) {
	r.reads++
	return 0, errors.New("unexpected read after cancellation")
}

func TestBoundedZIPCanceledBeforeReading(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := &boundedZIPUnexpectedRead{}
	if _, err := openBoundedZIP(ctx, source, 100, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call returned %v", err)
	}
	if source.reads != 0 {
		t.Fatalf("canceled call performed %d reads", source.reads)
	}
}

func TestBoundedZIPCountsActualDirectoryRecords(t *testing.T) {
	members := []boundedZIPMember{{"one.txt", "one", zip.Store}, {"two.txt", "two", zip.Store}}
	data := boundedZIPFixture(t, nil, false, members, "")
	location, err := locateZIPDirectory(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	directory := data[location.offset : location.offset+location.size]
	if _, err := countZIPDirectory(context.Background(), directory, 1); !errors.Is(err, errZIPEntryLimit) {
		t.Fatalf("actual record count was not limited: %v", err)
	}
	// A small inconsistent footer must not hide the second actual record.
	end := data[len(data)-22:]
	binary.LittleEndian.PutUint16(end[8:10], 1)
	binary.LittleEndian.PutUint16(end[10:12], 1)
	if _, err := openBoundedZIP(context.Background(), bytes.NewReader(data), int64(len(data)), 1); !errors.Is(err, errZIPEntryLimit) {
		t.Fatalf("declared count was trusted: %v", err)
	}
	if _, err := openBoundedZIP(context.Background(), bytes.NewReader(data), int64(len(data)), 2); !errors.Is(err, errZIPFormat) {
		t.Fatalf("inconsistent directory was accepted: %v", err)
	}
}

// This mock only supplies a small end record. No large ZIP or data allocation
// is needed to verify that the metadata cap rejects a declared oversized range.
type boundedZIPEndRecord struct {
	size, bytesRead int64
	end             [22]byte
}

func (r *boundedZIPEndRecord) ReadAt(p []byte, off int64) (int, error) {
	r.bytesRead += int64(len(p))
	clear(p)
	for i := range r.end {
		position := r.size - 22 + int64(i) - off
		if position >= 0 && position < int64(len(p)) {
			p[position] = r.end[i]
		}
	}
	return len(p), nil
}

func TestBoundedZIPMetadataLimitBeforeDirectoryRead(t *testing.T) {
	source := &boundedZIPEndRecord{size: zipDirectoryMaxBytes + 1 + 22}
	binary.LittleEndian.PutUint32(source.end[:4], zipEndSignature)
	binary.LittleEndian.PutUint16(source.end[8:10], 1)
	binary.LittleEndian.PutUint16(source.end[10:12], 1)
	binary.LittleEndian.PutUint32(source.end[12:16], zipDirectoryMaxBytes+1)
	if _, err := openBoundedZIP(context.Background(), source, source.size, 1); !errors.Is(err, errZIPMetadataLimit) {
		t.Fatalf("metadata cap: %v", err)
	}
	if source.bytesRead > 65<<10 {
		t.Fatalf("directory read before enforcing metadata cap: %d bytes", source.bytesRead)
	}
}

type boundedZIPSnapshotSource struct {
	data                     []byte
	directoryOffset, dirSize int64
	frozen                   bool
}

func (r *boundedZIPSnapshotSource) ReadAt(p []byte, off int64) (int, error) {
	if r.frozen && off+int64(len(p)) > r.directoryOffset {
		return 0, errors.New("original metadata reread after snapshot")
	}
	n, err := bytes.NewReader(r.data).ReadAt(p, off)
	if off == r.directoryOffset && int64(n) == r.dirSize {
		r.frozen = true
		clear(r.data[r.directoryOffset:])
	}
	return n, err
}

func TestBoundedZIPParsesOnlyFrozenMetadata(t *testing.T) {
	members := []boundedZIPMember{{"one.txt", "one", zip.Deflate}}
	data := boundedZIPFixture(t, nil, false, members, "")
	location, err := locateZIPDirectory(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	source := &boundedZIPSnapshotSource{data: data, directoryOffset: location.offset, dirSize: location.size}
	reader, err := openBoundedZIP(context.Background(), source, int64(len(data)), 1)
	if err != nil {
		t.Fatal(err)
	}
	if !source.frozen {
		t.Fatal("metadata snapshot was not taken")
	}
	assertBoundedZIPContents(t, reader, members)
}

func TestBoundedZIPViewCrossesMetadataBoundary(t *testing.T) {
	view := &zipDirectoryView{ctx: context.Background(), data: bytes.NewReader([]byte("data")), directoryOffset: 4, metadata: []byte("metadata")}
	buffer := make([]byte, 5)
	if n, err := view.ReadAt(buffer, 2); n != 5 || err != nil || string(buffer) != "tamet" {
		t.Fatalf("boundary read: %d %q %v", n, buffer, err)
	}
	if n, err := view.ReadAt(buffer, 10); n != 2 || !errors.Is(err, io.EOF) || string(buffer[:n]) != "ta" {
		t.Fatalf("short end read: %d %q %v", n, buffer[:n], err)
	}
	if _, err := view.ReadAt(buffer, -1); !errors.Is(err, errZIPFormat) {
		t.Fatalf("negative offset accepted: %v", err)
	}
}

func TestBoundedZIPExtractionLimitPreservesExistingData(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"max_extract_files": 1})
	coreWrite(t, f.root, "one.txt", "original")
	members := []boundedZIPMember{{"one.txt", "replacement", zip.Store}, {"two.txt", "second", zip.Deflate}}
	data := boundedZIPFixture(t, nil, false, members, "")
	if err := os.WriteFile(filepath.Join(f.root, "input.zip"), data, 0600); err != nil {
		t.Fatal(err)
	}
	status, body := f.post("unzip", map[string]any{"items": operationItems("input.zip", false)})
	if status != 400 {
		t.Fatalf("over-limit extraction: %d %s", status, body)
	}
	contents, err := os.ReadFile(filepath.Join(f.root, "one.txt"))
	if err != nil || string(contents) != "original" {
		t.Fatalf("existing data changed: %q %v", contents, err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "two.txt")); !os.IsNotExist(err) {
		t.Fatalf("partial extraction: %v", err)
	}
}

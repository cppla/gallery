package gallery

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"
	"sync"
)

// Each concurrent transfer leases a different node identity. Prefer the first
// free slot so that consecutive downloads normally use the same routing table.
type magnetDownloader struct {
	cache   *os.Root
	slots   [magnetConcurrency]sync.Mutex
	routers []string
}

const (
	dhtCacheSignature = "Gallery aria2 IPv4 routing cache v1\n"
	dhtCacheLimit     = 1 << 20
)

// aria2's v3 table has a 56-byte header and 56 bytes per node. An empty
// shutdown table must not displace the last snapshot with usable contacts.
func usableDHTTable(b []byte) bool {
	return len(b) > 56 && len(b) <= dhtCacheLimit && bytes.HasPrefix(b, []byte{0xa1, 0xa2, 0x02, 0, 0, 0, 0, 3}) &&
		uint64(binary.BigEndian.Uint32(b[48:52]))*56 == uint64(len(b)-56)
}

func (engine *magnetDownloader) warmDHT(local string) func() {
	table, finish := engine.leaseDHT("magnet-dht-", dhtCacheSignature, usableDHTTable)
	if len(table) > 0 {
		if err := os.WriteFile(local, table, 0600); err != nil {
			finish(nil)
			return func() {}
		}
	}
	return func() {
		file, err := os.Open(local)
		if err != nil {
			finish(nil)
			return
		}
		defer file.Close()
		updated, err := io.ReadAll(io.LimitReader(file, dhtCacheLimit+1))
		if err != nil {
			updated = nil
		}
		finish(updated)
	}
}

func dhtCacheName(prefix string, slot int) string {
	return prefix + strconv.Itoa(slot) + ".cache"
}

// Give concurrent workers separate snapshots. Only replace a cache entry
// owned by Gallery, and only with a nonempty, usable routing table.
func (engine *magnetDownloader) leaseDHT(prefix, signature string, valid func([]byte) bool) ([]byte, func([]byte)) {
	if engine.cache != nil {
		for slot := range engine.slots {
			lock := &engine.slots[slot]
			if !lock.TryLock() {
				continue
			}
			name := dhtCacheName(prefix, slot)
			table, save := engine.dhtSnapshot(name, signature, valid)
			if save != nil {
				return table, func(updated []byte) {
					defer lock.Unlock()
					if len(updated) <= dhtCacheLimit && valid(updated) {
						save(updated)
					}
				}
			}
			lock.Unlock()
		}
	}
	return nil, func([]byte) {}
}

func (engine *magnetDownloader) dhtSnapshot(name, signature string, valid func([]byte) bool) ([]byte, func([]byte)) {
	var original os.FileInfo
	var table []byte
	f, err := resumeFile(engine.cache, name, os.O_RDONLY)
	if err == nil {
		defer f.Close()
		original, err = f.Stat()
		if err != nil || !singleMagnetFile(original) {
			return nil, nil
		}
		b, err := io.ReadAll(io.LimitReader(f, dhtCacheLimit+int64(len(signature))+1))
		var owned bool
		table, owned = bytes.CutPrefix(b, []byte(signature))
		if err != nil || !owned || len(table) > dhtCacheLimit || !valid(table) {
			return nil, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	return table, func(updated []byte) {
		entry := append([]byte(signature), updated...)
		tmp, tempName, err := operationTemp(engine.cache, ".")
		if err != nil {
			return
		}
		defer engine.cache.Remove(tempName)
		_, err = tmp.Write(entry)
		if err == nil {
			err = tmp.Sync()
		}
		if closeErr := tmp.Close(); err != nil || closeErr != nil {
			return
		}
		if original == nil {
			// A file created here while the download ran still belongs to its owner.
			_ = renameAbsent(engine.cache, tempName, name)
		} else if current, err := engine.cache.Lstat(name); err == nil && singleMagnetFile(current) && os.SameFile(original, current) {
			_ = engine.cache.Rename(tempName, name)
		}
	}
}

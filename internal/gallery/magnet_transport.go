package gallery

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Native installations may still have only aria2. Probe the same isolated
// interpreter used by the worker, once during the lifetime of the server.
var libtorrentAvailable = sync.OnceValue(func() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "python3", "-I", "-B", "-c",
		`import libtorrent as lt; assert lt.version.startswith("2.")`).Run() == nil
})

func (engine *magnetDownloader) transfer(ctx context.Context, magnet, stage string, progress func(magnetProgress), prepare magnetPrepare) error {
	if libtorrentAvailable() {
		return engine.downloadLibtorrent(ctx, magnet, stage, progress, prepare)
	}
	// A temporary loss of the native runtime must preserve its saved pieces.
	if _, err := os.Lstat(stage + magnetMetadataSuffix); err == nil {
		return magnetTransferInterruption("续传此任务需要安装 python3-libtorrent")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return engine.download(ctx, magnet, stage, progress)
}

const dhtEndpointSignature = "Gallery libtorrent DHT endpoints v1\n"

// libtorrent restores IPv4 and IPv6 endpoints and obtains their node IDs itself.
// Before the first native session, also seed it with verified-format aria2 caches.
func (engine *magnetDownloader) libtorrentDHT(ctx context.Context) ([]string, func([]string)) {
	valid := func(raw []byte) bool { return len(raw) > 0 && len(raw) <= dhtCacheLimit }
	raw, save := engine.leaseDHT("magnet-libtorrent-dht-", dhtEndpointSignature, valid)
	contacts := cleanDHTEndpoints(strings.Fields(string(raw)))
	if len(contacts) == 0 && engine.cache != nil && ctx.Err() == nil {
		for slot := range engine.slots {
			name := dhtCacheName("magnet-dht-", slot)
			table, _ := engine.dhtSnapshot(name, dhtCacheSignature, usableDHTTable)
			for pos := 56; pos+56 <= len(table); pos += 56 {
				if table[pos] == 6 {
					ip := netip.AddrFrom4([4]byte(table[pos+8 : pos+12]))
					port := binary.BigEndian.Uint16(table[pos+12 : pos+14])
					contacts = append(contacts, netip.AddrPortFrom(ip, port).String())
				}
			}
		}
		contacts = cleanDHTEndpoints(contacts)
	}
	return contacts, func(updated []string) {
		// An offline or cancelled session must not evict known contacts.
		save([]byte(strings.Join(cleanDHTEndpoints(updated), "\n")))
	}
}

func cleanDHTEndpoints(values []string) []string {
	const maxNodes = 256
	var result []string
	seen := make(map[netip.AddrPort]bool)
	for _, value := range values {
		addr, err := netip.ParseAddrPort(value)
		if err != nil || addr.Port() == 0 || !addr.Addr().IsGlobalUnicast() || addr.Addr().Zone() != "" || seen[addr] {
			continue
		}
		seen[addr] = true
		result = append(result, addr.String())
		if len(result) == maxNodes {
			break
		}
	}
	return result
}

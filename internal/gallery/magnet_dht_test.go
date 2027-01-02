package gallery

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMagnetDHTReuseAcrossJobsAndRestart(t *testing.T) {
	cacheDir := t.TempDir()
	cache, err := os.OpenRoot(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	engine := &magnetDownloader{cache: cache}
	// These opaque aria2 tables have distinct local node IDs and one node.
	table := make([]byte, 112)
	copy(table, []byte{0xa1, 0xa2, 2, 0, 0, 0, 0, 3})
	binary.BigEndian.PutUint32(table[48:52], 1)
	table[24], table[56] = 1, 6
	tables := make([][]byte, magnetConcurrency)
	finishes := make([]func(), magnetConcurrency)
	for i := range tables {
		tables[i] = bytes.Clone(table)
		tables[i][24] = byte(i + 1)
		path := filepath.Join(t.TempDir(), "dht.dat")
		finishes[i] = engine.warmDHT(path)
		if err := os.WriteFile(path, tables[i], 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, finish := range slices.Backward(finishes) {
		finish()
	}
	path := filepath.Join(t.TempDir(), "dht.dat")
	finish := engine.warmDHT(path)
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, table) {
		t.Fatalf("sequential job lost the first worker's nodes: %v", err)
	}
	// aria2 can save a table containing only its local ID when offline.
	empty := bytes.Clone(table[:56])
	binary.BigEndian.PutUint32(empty[48:52], 0)
	if err := os.WriteFile(path, empty, 0600); err != nil {
		t.Fatal(err)
	}
	finish()
	cache.Close()
	reopened, err := os.OpenRoot(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	engine = &magnetDownloader{cache: reopened}
	for _, want := range tables {
		work := filepath.Join(t.TempDir(), "dht.dat")
		defer engine.warmDHT(work)()
		if got, err := os.ReadFile(work); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("restart lost routing table or workers reused the same identity: %v", err)
		}
	}
}

func TestMagnetDHTPreservesUnrelatedCacheEntries(t *testing.T) {
	for _, kind := range []string{"file", "symlink", "hardlink", "appears during transfer"} {
		t.Run(kind, func(t *testing.T) {
			cache, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer cache.Close()
			other := filepath.Join(t.TempDir(), "private")
			if err := os.WriteFile(other, []byte("my data"), 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(cache.Name(), "magnet-dht-0.cache")
			switch kind {
			case "file":
				err = os.WriteFile(path, []byte("my data"), 0600)
			case "symlink":
				err = os.Symlink(other, path)
			case "hardlink":
				err = os.Link(other, path)
			}
			if err != nil {
				t.Fatal(err)
			}
			engine := &magnetDownloader{cache: cache}
			local := filepath.Join(t.TempDir(), "dht.dat")
			end := engine.warmDHT(local)
			if _, err := os.Lstat(local); !os.IsNotExist(err) {
				t.Fatal("unrelated cache data copied into engine state", err)
			}
			if kind == "appears during transfer" {
				if err := os.WriteFile(path, []byte("my data"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			raw := make([]byte, 112)
			copy(raw, []byte{0xa1, 0xa2, 2, 0, 0, 0, 0, 3})
			binary.BigEndian.PutUint32(raw[48:52], 1)
			if err := os.WriteFile(local, raw, 0600); err != nil {
				t.Fatal(err)
			}
			end()
			for _, f := range []string{path, other} {
				if got, err := os.ReadFile(f); err != nil || string(got) != "my data" {
					t.Fatalf("changed %s: %q %v", f, got, err)
				}
			}
		})
	}
}

func TestMagnetLibtorrentDHTReusesOldAndNewNodes(t *testing.T) {
	cache, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	engine := &magnetDownloader{cache: cache, routers: []string{"start.example:6881"}}
	table := make([]byte, 112)
	copy(table, []byte{0xa1, 0xa2, 2, 0, 0, 0, 0, 3})
	binary.BigEndian.PutUint32(table[48:52], 1)
	table[56] = 6
	copy(table[64:68], []byte{192, 0, 2, 9})
	binary.BigEndian.PutUint16(table[68:70], 51413)
	if err := cache.WriteFile("magnet-dht-0.cache", append([]byte(dhtCacheSignature), table...), 0600); err != nil {
		t.Fatal(err)
	}
	table[67] = 10
	if err := cache.WriteFile("magnet-dht-9.cache", append([]byte(dhtCacheSignature), table...), 0600); err != nil {
		t.Fatal(err)
	}
	nodes, finish := engine.libtorrentDHT(t.Context())
	if !slices.Equal(nodes, []string{"192.0.2.9:51413", "192.0.2.10:51413"}) {
		t.Fatalf("lost previous engine's nodes on upgrade: %v", nodes)
	}
	finish([]string{"[2001:db8::1]:6881", "192.0.2.42:5555", "192.0.2.42:5555", "no address"})

	for range 2 {
		nodes, finish = engine.libtorrentDHT(t.Context())
		if !slices.Equal(nodes, []string{"[2001:db8::1]:6881", "192.0.2.42:5555"}) {
			t.Fatalf("unexpected native DHT bootstrap nodes: %v", nodes)
		}
		finish(nil)
	}
}

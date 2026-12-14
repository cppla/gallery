package gallery

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/trim21/go-bencode"
)

func TestMagnetBootstrapDHTReferrals(t *testing.T) {
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	router, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer router.Close()

	contact := append(bytes.Repeat([]byte{'d'}, 20), 127, 0, 0, 1, 0x1a, 0xe1)
	var packet [2048]byte
	done := make(chan error, 1)
	go func() {
		_ = router.SetDeadline(time.Now().Add(3 * time.Second))
		n, from, err := router.ReadFrom(packet[:])
		if err != nil {
			done <- err
			return
		}
		var q struct {
			Method string `bencode:"q"`
			Type   string `bencode:"y"`
			Tx     string `bencode:"t"`
			RO     int    `bencode:"ro"`
			Args   struct {
				ID     string `bencode:"id"`
				Target string `bencode:"target"`
			} `bencode:"a"`
		}
		if bencode.Unmarshal(packet[:n], &q) != nil || q.Method != "find_node" || q.Type != "q" || q.RO != 1 ||
			len(q.Args.ID) != 20 || q.Args.Target != q.Args.ID {
			done <- fmt.Errorf("invalid bootstrap request")
			return
		}
		// A real router introduces other nodes. It has no torrent peers or announce token.
		// Include a duplicate contact and an unusable port.
		badPort := bytes.Clone(contact)
		badPort[0], badPort[24], badPort[25] = 'z', 0, 0
		response := fmt.Sprintf("d1:rd2:id20:%s5:nodes78:%s%s%se1:t%d:%s1:y1:re",
			bytes.Repeat([]byte{'r'}, 20), contact, contact, badPort, len(q.Tx), q.Tx)
		_, err = router.WriteTo([]byte(response), from)
		done <- err
	}()
	local := filepath.Join(t.TempDir(), "dht.dat")
	// Start with an existing identity and routing contact, as on a container rebuild.
	old := make([]byte, 112)
	copy(old, []byte{0xa1, 0xa2, 2, 0, 0, 0, 0, 3})
	copy(old[24:44], bytes.Repeat([]byte{'a'}, 20))
	binary.BigEndian.PutUint32(old[48:52], 1)
	old[56] = 6
	copy(old[88:108], bytes.Repeat([]byte{'b'}, 20))
	if err := os.WriteFile(local, old, 0600); err != nil {
		t.Fatal(err)
	}
	engine := &magnetDownloader{routers: []string{silent.LocalAddr().String(), router.LocalAddr().String()}}
	engine.bootstrapDHT(t.Context(), local)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	table, err := os.ReadFile(local)
	if err != nil || !usableDHTTable(table) || len(table) != 168 ||
		!bytes.Equal(table[24:44], old[24:44]) || !bytes.Equal(table[56:112], old[56:]) ||
		!bytes.Equal(table[120:126], contact[20:26]) || !bytes.Equal(table[144:164], contact[:20]) {
		t.Fatalf("old routing table and referral were not merged: %x, %v", table, err)
	}

	// Losing all entry points must not discard the last good table or delay cancellation.
	engine.routers = []string{silent.LocalAddr().String()}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	engine.bootstrapDHT(ctx, local)
	got, err := os.ReadFile(local)
	if err != nil || !bytes.Equal(table, got) {
		t.Fatalf("offline bootstrap lost cached nodes: %v", err)
	}
}

package gallery

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"os"
	"time"

	"github.com/trim21/go-bencode"
)

// Use independent public starting nodes from the anacrolix DHT client's list.
// The bootstrap query needs only the local node ID.
var magnetDHTRouters = []string{
	"router.bittorrent.com:6881",
	"dht.transmissionbt.com:6881",
	"dht.libtorrent.org:25401",
}

// A bootstrap router may return referrals but no announce token in response
// to get_peers. aria2 discards that reply. Ask for routing contacts with
// BEP 5 find_node first, then let aria2 query those nodes for the torrent.
func (engine *magnetDownloader) bootstrapDHT(ctx context.Context, local string) {
	if len(engine.routers) == 0 {
		return
	}
	var table []byte
	if cached, err := os.ReadFile(local); err == nil && usableDHTTable(cached) {
		table = cached
	} else {
		table = make([]byte, 56)
		copy(table, []byte{0xa1, 0xa2, 2, 0, 0, 0, 0, 3})
		binary.BigEndian.PutUint64(table[8:16], uint64(time.Now().Unix()))
		rand.Read(table[24:44]) // local aria2 node ID
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	localID := [20]byte(table[24:44])
	replies := make(chan []byte, len(engine.routers))
	for _, router := range engine.routers {
		go func() { replies <- dhtReferrals(ctx, router, localID[:]) }()
	}
	for range engine.routers {
		select {
		case <-ctx.Done():
			return
		case contacts := <-replies:
			if len(contacts) == 0 {
				continue
			}
			// A partial write must leave the warmed table usable by aria2.
			if err := os.WriteFile(local+".bootstrap", mergeDHTContacts(table, contacts), 0600); err == nil {
				_ = os.Rename(local+".bootstrap", local)
			}
			return
		}
	}
}

// aria2 v3 stores 56 bytes per node, whereas a compact BEP 5 referral is
// the 20-byte node ID followed by the 6-byte IPv4 address and port.
func mergeDHTContacts(table, contacts []byte) []byte {
	seen := map[string]bool{}
	for pos := 56; pos < len(table); pos += 56 {
		seen[string(table[pos+32:pos+52])] = true
	}
	for len(contacts) >= 26 && len(table)+56 <= dhtCacheLimit {
		id := string(contacts[:20])
		if !seen[id] {
			entry := make([]byte, 56)
			entry[0] = 6
			copy(entry[8:14], contacts[20:26])
			copy(entry[32:52], id)
			table = append(table, entry...)
			seen[id] = true
		}
		contacts = contacts[26:]
	}
	binary.BigEndian.PutUint32(table[48:52], uint32((len(table)-56)/56))
	return table
}

func dhtReferrals(ctx context.Context, router string, localID []byte) []byte {
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", router)
	if err != nil {
		return nil
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var transaction [8]byte
	rand.Read(transaction[:])
	// Declare this short-lived socket read-only so routers do not advertise it.
	query := fmt.Sprintf("d1:ad2:id20:%s6:target20:%se1:q9:find_node2:roi1e1:t8:%s1:y1:qe", localID, localID, transaction[:])
	if _, err := conn.Write([]byte(query)); err != nil {
		return nil
	}
	var packet [2048]byte
	n, err := conn.Read(packet[:])
	if err != nil {
		return nil
	}
	var reply struct {
		Type        string `bencode:"y"`
		Transaction string `bencode:"t"`
		Response    struct {
			ID    string `bencode:"id"`
			Nodes []byte `bencode:"nodes"`
		} `bencode:"r"`
	}
	if bencode.UnmarshalRelaxed(packet[:n], &reply) != nil || reply.Type != "r" ||
		reply.Transaction != string(transaction[:]) || len(reply.Response.ID) != 20 || len(reply.Response.Nodes)%26 != 0 {
		return nil
	}
	var contacts []byte
	source := conn.RemoteAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
	for nodes := reply.Response.Nodes; len(nodes) >= 26; nodes = nodes[26:] {
		addr := netip.AddrFrom4([4]byte(nodes[20:24]))
		if binary.BigEndian.Uint16(nodes[24:26]) == 0 || bytes.Equal(nodes[:20], localID) {
			continue
		}
		// A public router can only introduce public contacts. Allow private
		// routers to introduce their own address space in a private swarm.
		if addr.IsLoopback() && !source.IsLoopback() || addr.IsPrivate() && !source.IsPrivate() ||
			!addr.IsGlobalUnicast() && !addr.IsLoopback() {
			continue
		}
		contacts = append(contacts, nodes[:26]...)
	}
	return contacts
}

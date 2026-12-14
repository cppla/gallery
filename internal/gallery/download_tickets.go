package gallery

import (
	"net/http"
	"slices"
	"sync"
	"time"
)

// Keep only selection manifests. ZIP data still uses the bounded download
// resources and the request's current filesystem and access settings.
const (
	selectionTicketTTL       = 2 * time.Minute
	maxSelectionTickets      = 256
	maxOwnerSelectionTickets = 16
	maxSelectionTicketBytes  = 16 << 20
)

type selectionTicket struct {
	id, owner string
	expires   time.Time
	items     []Item
	bytes     int
	fetched   bool
}

type selectionTickets struct {
	mu      sync.Mutex
	entries []selectionTicket // oldest first
}

func (s *Server) selectionOwner(r *http.Request) string {
	st := state(r)
	return s.authMAC("zip-selection-v1", st.Token, st.Username, s.fs(r).Name())
}

func (s *selectionTickets) expireLocked(now time.Time) {
	s.entries = slices.DeleteFunc(s.entries, func(t selectionTicket) bool { return !now.Before(t.expires) })
}

func (s *selectionTickets) expire(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(now)
}

func (s *selectionTickets) prepare(owner string, items []Item, now time.Time) string {
	// Account for backing-array capacity as well as the decoded paths.
	size := 32 * cap(items)
	for _, item := range items {
		size += len(item.Path)
	}
	if size > maxSelectionTicketBytes {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(now)
	count, owned, total := len(s.entries)+1, 1, size
	for _, ticket := range s.entries {
		total += ticket.bytes
		if ticket.owner == owner {
			owned++
		}
	}
	s.entries = slices.DeleteFunc(s.entries, func(t selectionTicket) bool {
		if t.fetched && (count > maxSelectionTickets || total > maxSelectionTicketBytes || t.owner == owner && owned > maxOwnerSelectionTickets) {
			count--
			total -= t.bytes
			if t.owner == owner {
				owned--
			}
			return true
		}
		return false
	})
	if count > maxSelectionTickets || owned > maxOwnerSelectionTickets || total > maxSelectionTicketBytes {
		return ""
	}
	id := randomID()
	s.entries = append(s.entries, selectionTicket{id: id, owner: owner, expires: now.Add(selectionTicketTTL), items: items, bytes: size})
	return id
}

func (s *selectionTickets) lookup(owner, id string, now time.Time, fetch bool) []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entries {
		t := &s.entries[i]
		if t.id == id && t.owner == owner && now.Before(t.expires) {
			t.fetched = t.fetched || fetch
			return t.items
		}
	}
	return nil
}

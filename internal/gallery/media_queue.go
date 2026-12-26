package gallery

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	mediaQueueCapacity = 32
	mediaQueueWait     = 10 * time.Second
)

var (
	errMediaQueueFull = errors.New("Media processing queue is full; retry later")
	errMediaQueueWait = errors.New("Media processing wait timed out; retry later")
)

// The scheduler bounds both decoders and waiters. A cache key can have only
// one active decoder; waiters recheck its cache after acquiring their lease.
// Waiting never holds a source file. A scoped request keeps its authorized
// os.Root until it finishes, so its root cannot be swapped while it is queued.
type mediaScheduler struct {
	mu         sync.Mutex
	active     map[string]bool
	waiting    []*mediaWaiter
	concurrent int
	capacity   int
	wait       time.Duration
}

type mediaWaiter struct {
	key   string
	ready chan struct{}
}

func newMediaScheduler(concurrent, capacity int, wait time.Duration) *mediaScheduler {
	return &mediaScheduler{active: make(map[string]bool), concurrent: concurrent, capacity: capacity, wait: wait}
}

func (s *mediaScheduler) acquire(ctx context.Context, key string) (func(), error) {
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if len(s.active) < s.concurrent && !s.active[key] {
		s.active[key] = true
		s.mu.Unlock()
		return s.lease(key), nil
	}
	if len(s.waiting) >= s.capacity {
		s.mu.Unlock()
		return nil, errMediaQueueFull
	}
	w := &mediaWaiter{key: key, ready: make(chan struct{})}
	s.waiting = append(s.waiting, w)
	deadline := time.Now().Add(s.wait)
	s.mu.Unlock()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	case <-w.ready:
		if ctx.Err() == nil && time.Now().Before(deadline) {
			return s.lease(key), nil
		}
	}
	s.mu.Lock()
	if i := slices.Index(s.waiting, w); i >= 0 {
		s.waiting = slices.Delete(s.waiting, i, i+1)
	} else {
		// A release reserved this slot just as the request expired.
		s.releaseLocked(key)
	}
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errMediaQueueWait
}

// Hand off one freed slot before unlocking so new arrivals cannot jump the
// queue. A duplicate of a busy key keeps its place without blocking other keys.
func (s *mediaScheduler) releaseLocked(key string) {
	delete(s.active, key)
	for i, w := range s.waiting {
		if s.active[w.key] {
			continue
		}
		s.waiting = slices.Delete(s.waiting, i, i+1)
		s.active[w.key] = true
		close(w.ready)
		return
	}
}

func (s *mediaScheduler) lease(key string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.releaseLocked(key)
			s.mu.Unlock()
		})
	}
}

func (s *Server) acquireMedia(ctx context.Context, key string) (func(), error) {
	if s.media == nil {
		return func() {}, ctx.Err()
	}
	return s.media.acquire(ctx, key)
}

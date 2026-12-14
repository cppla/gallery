package gallery

import (
	"context"
	"errors"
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
	waiting    int
	concurrent int
	capacity   int
	wait       time.Duration
	changed    chan struct{}
}

func newMediaScheduler(concurrent, capacity int, wait time.Duration) *mediaScheduler {
	return &mediaScheduler{active: make(map[string]bool), concurrent: concurrent, capacity: capacity, wait: wait, changed: make(chan struct{})}
}

func (s *mediaScheduler) acquire(ctx context.Context, key string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if len(s.active) < s.concurrent && !s.active[key] {
		s.active[key] = true
		s.mu.Unlock()
		return s.lease(key), nil
	}
	if s.waiting >= s.capacity {
		s.mu.Unlock()
		return nil, errMediaQueueFull
	}
	s.waiting++
	changed := s.changed
	s.mu.Unlock()
	deadline := time.Now().Add(s.wait)
	timer := time.NewTimer(s.wait)
	defer timer.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-timer.C:
			err = errMediaQueueWait
		case <-changed:
		}
		s.mu.Lock()
		if err == nil {
			err = ctx.Err()
		}
		if err == nil && !time.Now().Before(deadline) {
			err = errMediaQueueWait
		}
		if err != nil {
			s.waiting--
			s.mu.Unlock()
			return nil, err
		}
		if len(s.active) < s.concurrent && !s.active[key] {
			s.waiting--
			s.active[key] = true
			s.mu.Unlock()
			return s.lease(key), nil
		}
		changed = s.changed
		s.mu.Unlock()
	}
}

func (s *mediaScheduler) lease(key string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.active, key)
			close(s.changed)
			s.changed = make(chan struct{})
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

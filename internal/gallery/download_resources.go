package gallery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	downloadConcurrency         = 4
	downloadWriteIdle           = 60 * time.Second
	downloadMinimumBudget int64 = 64 << 20
)

var errDownloadResourcesBusy = errors.New("ZIP download resources are busy; retry shortly")

type downloadResourceLimits struct {
	concurrent int
	bytes      int64
	writeIdle  time.Duration
}

type retainedDownload struct {
	bytes int64
	// A failed Close cannot be proven to have released disk storage. Only
	// known-closed files can have their accounting reclaimed on disappearance.
	closed bool
}

// These limits cover this process's temporary archive output, including the
// time a client spends receiving it. They do not cover filesystem block/journal
// overhead or coordinate separate Gallery processes sharing the same state.
type downloadResources struct {
	mu       sync.Mutex
	limits   downloadResourceLimits
	active   int
	used     int64
	retained map[string]retainedDownload
	remove   func(string) error
}

func downloadTemporaryBudget(archiveLimit int64) int64 {
	if archiveLimit <= 0 {
		archiveLimit = 4 << 30
	}
	if archiveLimit > math.MaxInt64/2 {
		return math.MaxInt64
	}
	return max(downloadMinimumBudget, archiveLimit*2)
}

func newDownloadResources(stateDir string, archiveLimit int64) (*downloadResources, error) {
	return newDownloadResourcesWithLimits(stateDir, downloadResourceLimits{
		concurrent: downloadConcurrency, bytes: downloadTemporaryBudget(archiveLimit), writeIdle: downloadWriteIdle,
	})
}

func newDownloadResourcesWithLimits(stateDir string, limits downloadResourceLimits) (*downloadResources, error) {
	if limits.concurrent < 1 || limits.bytes < 1 || limits.writeIdle <= 0 {
		return nil, errors.New("invalid ZIP download resource limits")
	}
	b := &downloadResources{limits: limits, retained: make(map[string]retainedDownload), remove: os.Remove}
	dir, err := os.Open(stateDir)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	// Account for archives left by an interrupted process. Do not remove them
	// during startup: another process may still be using the same directory.
	for {
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), "gallery-download-") || !strings.HasSuffix(entry.Name(), ".zip") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return nil, err
			}
			if !info.Mode().IsRegular() {
				continue
			}
			if info.Size() < 0 || info.Size() > math.MaxInt64-b.used {
				return nil, errors.New("existing ZIP temporary output exceeds accounting capacity")
			}
			b.used += info.Size()
			b.retained[filepath.Join(stateDir, entry.Name())] = retainedDownload{bytes: info.Size(), closed: true}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	return b, nil
}

type downloadLease struct {
	owner *downloadResources
	bytes int64
	done  bool
}

func (b *downloadResources) acquire(ctx context.Context) (*downloadLease, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for name, retained := range b.retained {
		if !retained.closed {
			continue
		}
		if _, err := os.Lstat(name); os.IsNotExist(err) {
			b.used -= retained.bytes
			delete(b.retained, name)
		}
	}
	if b.active >= b.limits.concurrent || b.used >= b.limits.bytes {
		return nil, errDownloadResourcesBusy
	}
	b.active++
	return &downloadLease{owner: b}, nil
}

func (l *downloadLease) reserve(n int64) bool {
	b := l.owner
	b.mu.Lock()
	defer b.mu.Unlock()
	if l.done || n < 0 || b.used > b.limits.bytes || n > b.limits.bytes-b.used {
		return false
	}
	b.used += n
	l.bytes += n
	return true
}

func (l *downloadLease) refund(n int64) {
	b := l.owner
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used -= n
	l.bytes -= n
}

// cleanup must run after all writes. A removal failure keeps the actual bytes
// charged; forgetting them would let subsequent requests exceed the budget.
func (l *downloadLease) cleanup(file *os.File) {
	var closeErr, removeErr error
	name := ""
	if file != nil {
		name = file.Name()
		closeErr = file.Close()
		removeErr = l.owner.remove(name)
		if os.IsNotExist(removeErr) {
			removeErr = nil
		}
	}
	b := l.owner
	b.mu.Lock()
	if !l.done {
		l.done = true
		b.active--
		if closeErr == nil && removeErr == nil {
			b.used -= l.bytes
		} else {
			b.retained[name] = retainedDownload{bytes: l.bytes, closed: closeErr == nil}
		}
	}
	b.mu.Unlock()
	if closeErr != nil || removeErr != nil {
		slog.Error("ZIP temporary output cleanup failed; storage remains charged", "error", errors.Join(closeErr, removeErr))
	}
}

type downloadBudgetWriter struct {
	ctx   context.Context
	lease *downloadLease
	dst   io.Writer
}

func (w *downloadBudgetWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if !w.lease.reserve(int64(len(p))) {
		return 0, errDownloadResourcesBusy
	}
	n, err := w.dst.Write(p)
	w.lease.refund(int64(len(p) - n))
	if n != len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

func lockDownloadOperation(ctx context.Context, mu *sync.Mutex) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if mu.TryLock() {
		return nil
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if mu.TryLock() {
				return nil
			}
		}
	}
}

type downloadResponseWriter struct {
	http.ResponseWriter
	ctx        context.Context
	controller *http.ResponseController
	idle       time.Duration
	failed     bool
}

func (w *downloadResponseWriter) refreshDeadline() error {
	if err := w.ctx.Err(); err != nil {
		w.failed = true
		return err
	}
	err := w.controller.SetWriteDeadline(time.Now().Add(w.idle))
	if errors.Is(err, http.ErrNotSupported) {
		return nil
	}
	if err != nil {
		w.failed = true
	}
	return err
}

func (w *downloadResponseWriter) Write(p []byte) (int, error) {
	if err := w.refreshDeadline(); err != nil {
		return 0, err
	}
	n, err := w.ResponseWriter.Write(p)
	if err != nil || n != len(p) {
		w.failed = true
	}
	return n, err
}

func (w *downloadResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func serveDownloadContent(w http.ResponseWriter, r *http.Request, file *os.File, name string, idle time.Duration) {
	d := &downloadResponseWriter{ResponseWriter: w, ctx: r.Context(), controller: http.NewResponseController(w), idle: idle}
	defer func() {
		if d.failed {
			recordAuditIncompleteResponse(r)
			// Keep a failed response from blocking in net/http's final flush.
			_ = d.controller.SetWriteDeadline(time.Now())
		} else {
			_ = d.controller.SetWriteDeadline(time.Time{})
		}
	}()
	if err := d.refreshDeadline(); err != nil {
		fail(w, http.StatusInternalServerError, "Could not set ZIP response deadline")
		return
	}
	http.ServeContent(d, r, name+".zip", time.Now(), file)
	if d.failed {
		return
	}
	// The final small write may still be buffered by net/http. Flush it while
	// the idle deadline applies, then clear the deadline for connection reuse.
	if err := d.refreshDeadline(); err != nil {
		return
	}
	if err := d.controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		d.failed = true
	}
}

func downloadResourceError(w http.ResponseWriter, err error) {
	if errors.Is(err, errDownloadResourcesBusy) {
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusServiceUnavailable, errDownloadResourcesBusy.Error())
	} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		fail(w, http.StatusRequestTimeout, "Request canceled")
	} else {
		fail(w, http.StatusBadRequest, fmt.Sprintf("Could not prepare ZIP download: %s", operationError(err)))
	}
}

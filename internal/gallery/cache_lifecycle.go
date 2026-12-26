package gallery

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const mediaCacheMaxFiles = 100000
const mediaCacheDirectory = ".cache/gallery"

var errMediaCacheUnavailable = errors.New("media cache unavailable or capacity exhausted")

type mediaCacheEntry struct {
	size     int64
	modified time.Time
	info     fs.FileInfo
	readers  int
}

type mediaCacheStats struct {
	Bytes        int64     `json:"bytes"`
	Files        int       `json:"files"`
	MaxBytes     int64     `json:"max_bytes"`
	MaxAgeHours  int64     `json:"max_age_hours"`
	MaxFiles     int       `json:"max_files"`
	Enabled      bool      `json:"enabled"`
	ScanComplete bool      `json:"scan_complete"`
	LastCleanup  time.Time `json:"last_cleanup"`
}

// The private cache belongs to one Gallery process. Readers pin entries so
// eviction cannot refund storage that an open response still retains. The
// budget covers logical file bytes, not filesystem allocation overhead.
type mediaCacheStore struct {
	mu          sync.Mutex
	root        *os.Root
	cacheDir    string
	maxBytes    int64
	maxAge      time.Duration
	entries     map[string]*mediaCacheEntry
	videoScenes map[string]videoScene
	used        int64
	complete    bool
	lastCleanup time.Time
	stop        chan struct{}
	done        chan struct{}
	once        sync.Once
	closeErr    error
	maxFiles    int
}

func newMediaCacheStore(cacheDir string, maxBytes int64, maxAge time.Duration) (*mediaCacheStore, error) {
	root, err := os.OpenRoot(cacheDir)
	if err != nil {
		return nil, err
	}
	return newMediaCacheStoreRoot(root, cacheDir, maxBytes, maxAge)
}

// Keep the cache on the data filesystem while retaining a confined descriptor
// for every directory boundary. Never follow a preexisting .cache/gallery link
// or change ownership/permissions of unrelated files in a shared .cache.
func newPersistentMediaCacheStore(data *os.Root, maxBytes int64, maxAge time.Duration) (*mediaCacheStore, error) {
	current := data
	for _, dir := range strings.Split(mediaCacheDirectory, "/") {
		if err := current.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			if current != data {
				current.Close()
			}
			return nil, err
		}
		info, err := current.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			if current != data {
				current.Close()
			}
			return nil, errors.New("cache directory must be a real private directory")
		}
		next, err := current.OpenRoot(dir)
		if current != data {
			current.Close()
		}
		if err != nil {
			return nil, err
		}
		current = next
	}
	return newMediaCacheStoreRoot(current, filepath.Join(data.Name(), filepath.FromSlash(mediaCacheDirectory)), maxBytes, maxAge)
}

func newMediaCacheStoreRoot(root *os.Root, cacheDir string, maxBytes int64, maxAge time.Duration) (*mediaCacheStore, error) {
	if maxBytes < 0 {
		root.Close()
		return nil, errors.New("cache_max_bytes must be non-negative")
	}
	m := &mediaCacheStore{root: root, cacheDir: cacheDir, maxBytes: maxBytes, maxAge: maxAge, entries: map[string]*mediaCacheEntry{}, stop: make(chan struct{}), done: make(chan struct{}), maxFiles: mediaCacheMaxFiles}
	for _, dir := range []string{"images", "metadata"} {
		if err := root.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			root.Close()
			return nil, err
		}
		info, e := root.Lstat(dir)
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			root.Close()
			return nil, errors.New("cache directory must be a real private directory")
		}
	}
	if err := m.scanLocked(); err != nil {
		slog.Warn("media cache scan incomplete; cache reuse paused", "error", err)
	}
	m.maintainLocked(time.Now())
	go m.run()
	return m, nil
}

func (m *mediaCacheStore) run() {
	defer close(m.done)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case now := <-ticker.C:
			m.mu.Lock()
			// The cache is application-owned. Incomplete startup scans are retried;
			// normal hits never enumerate the directory or rewrite timestamps.
			if !m.complete {
				if err := m.scanLocked(); err != nil {
					slog.Warn("media cache scan incomplete", "error", err)
				}
			}
			m.maintainLocked(now)
			m.mu.Unlock()
		}
	}
}
func (m *mediaCacheStore) Close() error {
	if m == nil {
		return nil
	}
	m.once.Do(func() {
		close(m.stop)
		<-m.done
		m.mu.Lock()
		defer m.mu.Unlock()
		m.complete = false
		m.closeErr = m.root.Close()
	})
	return m.closeErr
}

func mediaCacheTemporary(name string) bool {
	parts := strings.Split(name, "/")
	if len(parts) != 2 || (parts[0] != "images" && parts[0] != "metadata") {
		return false
	}
	value := strings.TrimPrefix(parts[1], ".preview-")
	if value == parts[1] {
		return false
	}
	// Earlier releases used os.CreateTemp's decimal suffix. Those staging
	// files are derived cache too and must not survive an interrupted write.
	if len(value) > 0 && len(value) <= 10 {
		for _, r := range value {
			if r < '0' || r > '9' {
				return false
			}
		}
		return true
	}
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

func mediaCacheName(name string) bool {
	parts := strings.Split(filepath.ToSlash(name), "/")
	if len(parts) != 2 {
		return false
	}
	suffix := filepath.Ext(parts[1])
	preview := parts[0] == "images" && (suffix == ".jpg" || suffix == ".mp4")
	metadata := parts[0] == "metadata" && suffix == ".json"
	if !preview && !metadata {
		return false
	}
	base := strings.TrimSuffix(parts[1], suffix)
	if len(base) != 64 {
		return false
	}
	for _, r := range base {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}
func (m *mediaCacheStore) relative(filename string) (string, error) {
	name, e := filepath.Rel(m.cacheDir, filename)
	if e != nil || !mediaCacheName(name) {
		return "", errMediaCacheUnavailable
	}
	return filepath.ToSlash(name), nil
}

// Batched, nonrecursive enumeration has a hard entry budget. If an inherited
// cache exceeds it or cannot be inspected, writes/reuse fail closed until a
// later cleanup can establish complete accounting. User files are unaffected.
func (m *mediaCacheStore) scanLocked() error {
	m.complete = false
	scanned := 0
	for _, dir := range []string{"images", "metadata"} {
		f, e := m.root.Open(dir)
		if e != nil {
			return e
		}
		for {
			entries, readErr := f.ReadDir(128)
			for _, entry := range entries {
				scanned++
				if scanned > m.maxFiles {
					f.Close()
					return errors.New("media cache exceeds scan entry limit")
				}
				select {
				case <-m.stop:
					f.Close()
					return errors.New("cache closing")
				default:
				}
				name := dir + "/" + entry.Name()
				if !mediaCacheName(name) && !mediaCacheTemporary(name) {
					continue
				}
				info, e := m.root.Lstat(name)
				if errors.Is(e, fs.ErrNotExist) {
					continue
				}
				if e != nil {
					f.Close()
					return e
				}
				if !info.Mode().IsRegular() {
					continue
				}
				previousSize := int64(0)
				if previous := m.entries[name]; previous != nil {
					if previous.readers != 0 {
						continue
					}
					previousSize = previous.size
				} else if len(m.entries) >= m.maxFiles {
					f.Close()
					return errors.New("media cache exceeds tracked entry limit")
				}
				if info.Size() < 0 || info.Size() > math.MaxInt64-(m.used-previousSize) {
					f.Close()
					return errors.New("media cache size overflow")
				}
				m.entries[name] = &mediaCacheEntry{size: info.Size(), modified: info.ModTime(), info: info}
				m.used += info.Size() - previousSize
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
			if readErr != nil {
				f.Close()
				return readErr
			}
		}
		f.Close()
	}
	// Reconcile disappeared entries only when no response owns their descriptor.
	for name, entry := range m.entries {
		if entry.readers == 0 {
			if _, err := m.root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
				m.used -= entry.size
				delete(m.entries, name)
			}
		}
	}
	m.complete = true
	return nil
}
func (m *mediaCacheStore) removeLocked(name string, entry *mediaCacheEntry) bool {
	if entry.readers != 0 {
		return false
	}
	err := m.root.Remove(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	m.used -= entry.size
	delete(m.entries, name)
	return true
}
func (m *mediaCacheStore) makeRoomLocked(bytes int64, files int) bool {
	if bytes < 0 || m.maxBytes < 0 || (m.maxBytes > 0 && bytes > m.maxBytes) || files < 0 || files > m.maxFiles {
		return false
	}
	fits := func(used int64, count int) bool {
		return used <= math.MaxInt64-bytes && (m.maxBytes == 0 || used <= m.maxBytes-bytes) && count <= m.maxFiles-files
	}
	if fits(m.used, len(m.entries)) {
		return true
	}
	names := make([]string, 0, len(m.entries))
	var pinnedBytes int64
	for name, entry := range m.entries {
		if entry.readers == 0 {
			names = append(names, name)
		} else {
			pinnedBytes += entry.size
		}
	}
	// Don't evict thumbnails for a write that still cannot fit while readers
	// hold other entries. Maintenance can always reclaim whatever is idle.
	if files > 0 && !fits(pinnedBytes, len(m.entries)-len(names)) {
		return false
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := m.entries[names[i]], m.entries[names[j]]
		if a.modified.Equal(b.modified) {
			return names[i] < names[j]
		}
		return a.modified.Before(b.modified)
	})
	for _, name := range names {
		m.removeLocked(name, m.entries[name])
		if fits(m.used, len(m.entries)) {
			return true
		}
	}
	return false
}
func (m *mediaCacheStore) maintainLocked(now time.Time) {
	for name, e := range m.entries {
		if mediaCacheTemporary(name) || m.maxBytes < 0 || m.maxAge <= 0 || now.Sub(e.modified) >= m.maxAge {
			m.removeLocked(name, e)
		}
	}
	m.makeRoomLocked(0, 0)
	m.lastCleanup = now
}
func (m *mediaCacheStore) enabled() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.complete && m.maxBytes >= 0 && m.maxAge > 0
}
func (m *mediaCacheStore) stats() mediaCacheStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return mediaCacheStats{Bytes: m.used, Files: len(m.entries), MaxBytes: m.maxBytes, MaxAgeHours: int64(m.maxAge / time.Hour), MaxFiles: m.maxFiles, Enabled: m.complete && m.maxBytes >= 0 && m.maxAge > 0, ScanComplete: m.complete, LastCleanup: m.lastCleanup}
}
func (m *mediaCacheStore) write(filename string, data []byte) error {
	if m == nil {
		return errMediaCacheUnavailable
	}
	name, err := m.relative(filename)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.complete || m.maxBytes < 0 || m.maxAge <= 0 || (m.maxBytes > 0 && int64(len(data)) > m.maxBytes) {
		return errMediaCacheUnavailable
	}
	if now := time.Now(); now.Sub(m.lastCleanup) >= time.Minute {
		m.maintainLocked(now)
	}
	if old := m.entries[name]; old != nil {
		return nil
	}
	// Reserve capacity before allocating the on-disk temporary output. All
	// writers serialize here; failed cleanup keeps the temporary bytes charged.
	if !m.makeRoomLocked(int64(len(data)), 1) {
		return errMediaCacheUnavailable
	}
	tmp := filepath.ToSlash(filepath.Join(filepath.Dir(name), ".preview-"+randomID()))
	f, err := m.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	n, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = m.root.Rename(tmp, name)
	}
	if writeErr != nil {
		if removeErr := m.root.Remove(tmp); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			// Treat an unremovable staging file as incomplete accounting; further
			// persistent writes must stop. No error changes the generated preview.
			if info, statErr := m.root.Lstat(tmp); statErr == nil && info.Mode().IsRegular() {
				if info.Size() >= 0 && info.Size() <= math.MaxInt64-m.used {
					m.entries[tmp] = &mediaCacheEntry{size: info.Size(), modified: info.ModTime(), info: info}
					m.used += info.Size()
				}
			}
			m.complete = false
		}
		return writeErr
	}
	info, err := m.root.Lstat(name)
	if err != nil {
		m.complete = false
		return err
	}
	if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > math.MaxInt64-m.used {
		m.complete = false
		return errMediaCacheUnavailable
	}
	m.entries[name] = &mediaCacheEntry{size: info.Size(), modified: info.ModTime(), info: info}
	m.used += info.Size()
	return nil
}
func (m *mediaCacheStore) open(filename string) (*os.File, func(), error) {
	if m == nil {
		return nil, nil, errMediaCacheUnavailable
	}
	name, err := m.relative(filename)
	if err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.complete || m.maxBytes < 0 || m.maxAge <= 0 {
		return nil, nil, errMediaCacheUnavailable
	}
	e := m.entries[name]
	if e == nil {
		return nil, nil, fs.ErrNotExist
	}
	if time.Since(e.modified) >= m.maxAge {
		m.removeLocked(name, e)
		return nil, nil, fs.ErrNotExist
	}
	f, err := m.root.Open(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			m.removeLocked(name, e)
		}
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(e.info, info) || info.Size() != e.size || !info.ModTime().Equal(e.modified) {
		f.Close()
		m.removeLocked(name, e)
		return nil, nil, errMediaCacheUnavailable
	}
	e.readers++
	var once sync.Once
	release := func() { once.Do(func() { f.Close(); m.mu.Lock(); e.readers--; m.mu.Unlock() }) }
	return f, release, nil
}
func (m *mediaCacheStore) read(filename string) ([]byte, error) {
	f, close, err := m.open(filename)
	if err != nil {
		return nil, err
	}
	defer close()
	// Only JSON metadata uses this helper. Keep corrupt private files bounded.
	data, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if len(data) > 16<<20 {
		return nil, errors.New("cached metadata too large")
	}
	return data, err
}
func (m *mediaCacheStore) clear(dry bool) (int, error) {
	if m == nil {
		return 0, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !dry {
		m.videoScenes = nil
	}
	scanErr := m.scanLocked()
	count := 0
	for name, e := range m.entries {
		if e.readers != 0 {
			continue
		}
		if dry {
			count++
			continue
		}
		if !m.removeLocked(name, e) {
			return count, fmt.Errorf("cannot remove cache entry")
		}
		count++
	}
	if !dry {
		m.lastCleanup = time.Now()
	}
	return count, scanErr
}
func (s *Server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	if s.cacheStore == nil {
		fail(w, 503, "Cache statistics unavailable")
		return
	}
	writeJSON(w, 200, s.cacheStore.stats())
}

package gallery

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

var errPathSpelling = errors.New("cannot verify filesystem path spelling")

type pathPolicyCacheKey struct{}
type pathDirectoryKey struct {
	root   *os.Root
	parent string
}
type pathDirectoryIndex struct {
	info       os.FileInfo
	changed    time.Time
	names      map[string]struct{}
	textBytes  int
	lastAccess uint64
	tooLarge   bool
}
type pathPolicyCache struct {
	mu                                   sync.Mutex
	indexes                              map[pathDirectoryKey]*pathDirectoryIndex
	entries, textBytes                   int
	maxEntries, maxBytes, maxDirectories int
	clock                                uint64
}

func withPathPolicyCache(r *http.Request) *http.Request {
	cache := &pathPolicyCache{indexes: make(map[pathDirectoryKey]*pathDirectoryIndex), maxEntries: 100000, maxBytes: 16 << 20, maxDirectories: 256}
	return r.WithContext(context.WithValue(r.Context(), pathPolicyCacheKey{}, cache))
}

func samePathDirectory(a, b os.FileInfo, changed time.Time) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && changed.Equal(pathDirectoryChangeTime(b))
}

func (c *pathPolicyCache) remove(key pathDirectoryKey) {
	if previous := c.indexes[key]; previous != nil {
		c.entries -= len(previous.names)
		c.textBytes -= previous.textBytes
		delete(c.indexes, key)
	}
}

func (c *pathPolicyCache) makeRoom(entries, textBytes int) bool {
	if entries > c.maxEntries || textBytes > c.maxBytes {
		return false
	}
	for len(c.indexes) >= c.maxDirectories || c.entries+entries > c.maxEntries || c.textBytes+textBytes > c.maxBytes {
		var oldest pathDirectoryKey
		var age uint64
		found := false
		for key, index := range c.indexes {
			if !found || index.lastAccess < age {
				oldest, age, found = key, index.lastAccess, true
			}
		}
		if !found {
			return false
		}
		c.remove(oldest)
	}
	return true
}

// Linux dentry/proc-fd names can retain lookup aliases on case-insensitive
// mounts (including host bind mounts). Use names actually read from the parent
// directory instead. The request owns this bounded index; no global cache can
// outlive the operation or carry spelling between different user roots.
func indexedEntryName(ctx context.Context, root *os.Root, parent, component string, expected os.FileInfo) (string, error) {
	c, _ := ctx.Value(pathPolicyCacheKey{}).(*pathPolicyCache)
	if c == nil {
		return enumeratedEntryName(ctx, root, parent, component, expected)
	}
	directory, err := root.Open(parent)
	if err != nil {
		return "", errPathSpelling
	}
	defer directory.Close()
	info, err := directory.Stat()
	if err != nil {
		return "", errPathSpelling
	}
	if pathDirectoryChangeTime(info).IsZero() {
		return enumeratedEntryName(ctx, root, parent, component, expected)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := pathDirectoryKey{root, parent}
	refreshed := false
lookup:
	index := c.indexes[key]
	if index != nil && !samePathDirectory(index.info, info, index.changed) {
		c.remove(key)
		index = nil
	}
	fromCache := index != nil
	if index != nil && index.tooLarge {
		c.clock++
		index.lastAccess = c.clock
		return enumeratedEntryName(ctx, root, parent, component, expected)
	}
	if index == nil {
		// Empty-directory indexes and oversize markers have no name bytes,
		// but still consume one of the bounded directory-index slots.
		if !c.makeRoom(0, 0) {
			return enumeratedEntryName(ctx, root, parent, component, expected)
		}
		index = &pathDirectoryIndex{info: info, changed: pathDirectoryChangeTime(info), names: make(map[string]struct{})}
		for {
			entries, readErr := directory.ReadDir(128)
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				return "", errPathSpelling
			}
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return "", err
				}
				if _, exists := index.names[entry.Name()]; exists {
					continue
				}
				if !c.makeRoom(len(index.names)+1, index.textBytes+len(entry.Name())) {
					// Do not turn the cache budget into a directory size limit.
					// Remember to use a constant-memory scan for this directory
					// rather than rebuilding an index that cannot be retained.
					c.clock++
					c.indexes[key] = &pathDirectoryIndex{info: info, changed: index.changed, tooLarge: true, lastAccess: c.clock}
					return enumeratedEntryName(ctx, root, parent, component, expected)
				}
				index.names[entry.Name()] = struct{}{}
				index.textBytes += len(entry.Name())
			}
			if errors.Is(readErr, io.EOF) {
				break
			}
		}
		finished, err := directory.Stat()
		if err != nil || !samePathDirectory(info, finished, index.changed) {
			return "", errPathSpelling
		}
		c.entries += len(index.names)
		c.textBytes += index.textBytes
		c.indexes[key] = index
	}
	c.clock++
	index.lastAccess = c.clock
	actual, lookupErr := func() (string, error) {
		if _, exact := index.names[component]; exact {
			actual, err := root.Lstat(path.Join(parent, component))
			if err == nil && os.SameFile(expected, actual) {
				return component, nil
			}
			return "", errPathSpelling
		}
		matched, matches := "", 0
		for name := range index.names {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			info, err := root.Lstat(path.Join(parent, name))
			if err != nil {
				return "", errPathSpelling
			}
			if os.SameFile(expected, info) {
				matched, matches = name, matches+1
			}
		}
		if matches == 1 {
			return matched, nil
		}
		return "", errPathSpelling
	}()
	if lookupErr != nil && fromCache && !refreshed && ctx.Err() == nil {
		// A newly created entry can share its parent's filesystem timestamp
		// tick with the previous snapshot. Its existence was already verified
		// by Lstat, so refresh a missing/stale cached name once before refusing.
		c.remove(key)
		refreshed = true
		info, err = directory.Stat()
		if err != nil {
			return "", errPathSpelling
		}
		goto lookup
	}
	return actual, lookupErr
}

// actualPathComponent obtains the name recorded by the filesystem, rather
// than trusting the spelling used for lookup. Case-insensitive and Unicode-
// normalizing filesystems may resolve different strings to the same entry.
// Platform helpers use bounded metadata calls or a request-local directory
// index, so ordinary directory browsing does not enumerate each parent for
// every child. Directories beyond the resident index budget use a slower,
// constant-memory scan instead of becoming inaccessible.
func actualPathComponent(ctx context.Context, root *os.Root, parent, component string, expected os.FileInfo) (string, error) {
	if component == "" || component == "." || component == ".." || strings.ContainsAny(component, "/\\\x00") {
		return "", errPathSpelling
	}
	actual, err := filesystemEntryName(root, parent, component, expected)
	if err != nil {
		// A filesystem without native name metadata uses actual directory
		// entries. Its request-local index is revalidated before every lookup.
		actual, err = indexedEntryName(ctx, root, parent, component, expected)
	}
	if err != nil || actual == "" || actual == "." || actual == ".." || strings.ContainsAny(actual, "/\\\x00") {
		return "", errPathSpelling
	}
	// A rename during metadata lookup must not substitute another entry's
	// spelling. In particular, do not fall back to the unverified request name.
	checked, err := root.Lstat(path.Join(parent, actual))
	if err != nil || !os.SameFile(expected, checked) {
		return "", errPathSpelling
	}
	return actual, nil
}

// Native metadata or a request index handles ordinary lookups above. If those
// are unavailable, scan bounded batches and require the exact entry or one unique
// matching inode. Multiple hard-link candidates are not interchangeable path
// names for filtering; an ambiguous alias is refused.
func enumeratedEntryName(ctx context.Context, root *os.Root, parent, component string, expected os.FileInfo) (string, error) {
	directory, err := root.Open(parent)
	if err != nil {
		return "", errPathSpelling
	}
	defer directory.Close()
	matched, matches := "", 0
	for {
		entries, readErr := directory.ReadDir(128)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return "", errPathSpelling
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			info, statErr := root.Lstat(path.Join(parent, entry.Name()))
			if statErr != nil {
				return "", errPathSpelling
			}
			if os.SameFile(expected, info) {
				if entry.Name() == component {
					return entry.Name(), nil
				}
				matched, matches = entry.Name(), matches+1
			}
		}
		if errors.Is(readErr, io.EOF) {
			if matches == 1 {
				return matched, nil
			}
			return "", errPathSpelling
		}
	}
}

// destinationPath validates the proposed type even when the final entry or
// some parents do not exist yet. Filters also apply to the physical path under
// existing relative symlinks, not only to the spelling supplied by the client.
func (s *Server) destinationPath(r *http.Request, raw string, isDir bool) (string, error) {
	name, err := s.path(r, raw)
	if err != nil {
		return "", err
	}
	if err = s.checkFilters(r, name, isDir); err != nil {
		return "", err
	}
	current, err := s.physicalPath(r, name)
	if err != nil {
		return "", err
	}
	if err = s.checkFilters(r, current, isDir); err != nil {
		return "", err
	}
	return name, nil
}

// physicalPath expands links one component at a time. In a link target,
// ".." refers to the parent of the resolved directory, so the target must not
// be cleaned before expansion. os.Root confines the actual file operation;
// this helper enforces protected names and supplies the path for filtering.
func (s *Server) physicalPath(r *http.Request, name string) (string, error) {
	parts, current, links := strings.Split(name, "/"), ".", 0
	info, err := s.fs(r).Lstat(current)
	if err != nil {
		return "", errors.New("path is not accessible")
	}
	for len(parts) > 0 {
		if err := r.Context().Err(); err != nil {
			return "", err
		}
		part := parts[0]
		parts = parts[1:]
		if info != nil && !info.IsDir() {
			return "", errors.New("path component is not a directory")
		}
		switch part {
		case "", ".":
			continue
		case "..":
			if current == "." || info == nil {
				return "", errors.New("invalid symlink parent")
			}
			current = path.Dir(current)
			info, err = s.fs(r).Lstat(current)
			if err != nil {
				return "", errors.New("path is not accessible")
			}
			continue
		}
		candidate := path.Join(current, part)
		if err = s.checkPathName(r, candidate); err != nil {
			return "", err
		}
		next, err := s.fs(r).Lstat(candidate)
		if os.IsNotExist(err) {
			current, info = candidate, nil
			continue
		}
		if err != nil {
			return "", errors.New("path is not accessible")
		}
		actual, err := actualPathComponent(r.Context(), s.fs(r), current, part, next)
		if err != nil {
			return "", err
		}
		candidate = path.Join(current, actual)
		if err = s.checkPathName(r, candidate); err != nil {
			return "", err
		}
		if next.Mode()&os.ModeSymlink == 0 {
			if err = s.checkFilters(r, candidate, next.IsDir()); err != nil {
				return "", err
			}
			current, info = candidate, next
			continue
		}
		links++
		if !s.boolOpt(r, "allow_symlinks") || links > 32 {
			return "", errors.New("invalid symlink")
		}
		// A symlink's own recorded name is also subject to filters, before
		// expansion removes that name from the final physical path.
		resolved, err := s.fs(r).Stat(candidate)
		if err != nil {
			return "", errors.New("path is not accessible")
		}
		if err = s.checkFilters(r, candidate, resolved.IsDir()); err != nil {
			return "", err
		}
		target, err := s.fs(r).Readlink(candidate)
		if err != nil || target == "" || path.IsAbs(target) || strings.ContainsAny(target, "\\\x00") {
			return "", errors.New("invalid symlink")
		}
		// Resolve the raw target from the link's already resolved parent.
		parts = append(strings.Split(target, "/"), parts...)
	}
	return current, nil
}

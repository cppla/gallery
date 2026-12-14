package gallery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

const trashDirectory = ".gallery-trash"
const trashRecordVersion = "gallery-trash-v1"

// Trash lives inside the user's existing data filesystem so moving an item is
// atomic and survives replacement of a container with an ephemeral state dir.
// Host processes and separate Gallery processes must not modify this private
// directory concurrently. Invalid records are never automatically deleted.
type trashRecord struct {
	Version   string    `json:"version"`
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Owner     string    `json:"owner"`
	IsDir     bool      `json:"is_dir"`
	Size      int64     `json:"size"`
	DeletedAt time.Time `json:"deleted_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type trashLimits struct {
	bytes int64
	items int
	hours int64
}

func (s *Server) trashLimits(r *http.Request) trashLimits {
	// Root-owned deployment options are deliberately not inferred from saved
	// record metadata. A zero byte limit means unlimited capacity; zero items
	// or retention still disables admission.
	get := func(key string, fallback int64) int64 {
		if s.opt(r, key) == nil {
			return fallback
		}
		return max(0, s.intOpt(r, key))
	}
	return trashLimits{bytes: get("trash_max_bytes", 0), items: int(min(get("trash_max_items", 10000), 100000)), hours: min(get("trash_retention_hours", 720), 24*3650)}
}

func validTrashID(id string) bool {
	if len(id) != 64 {
		return false
	}
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 32 && strings.ToLower(id) == id
}
func trashOwner(r *http.Request) (string, error) {
	st := state(r)
	if st == nil || !st.Authenticated || st.Username == "" {
		return "", errors.New("Sign in to use the recycle bin")
	}
	return st.Username, nil
}
func openTrash(root *os.Root, create bool) (*os.Root, error) {
	info, err := root.Lstat(trashDirectory)
	if os.IsNotExist(err) && create {
		if err = root.Mkdir(trashDirectory, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
		info, err = root.Lstat(trashDirectory)
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Recycle bin must be a private directory")
	}
	return root.OpenRoot(trashDirectory)
}

func readTrashRecord(root *os.Root, id string) (trashRecord, error) {
	var rec trashRecord
	if !validTrashID(id) {
		return rec, errors.New("Invalid recycle bin item")
	}
	info, err := root.Lstat(id)
	if err != nil {
		return rec, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return rec, errors.New("Invalid recycle bin entry")
	}
	linfo, err := root.Lstat(id + "/metadata.json")
	if err != nil {
		return rec, err
	}
	if !linfo.Mode().IsRegular() || linfo.Size() > privateRecordMaxBytes {
		return rec, errors.New("Invalid recycle bin metadata")
	}
	file, err := root.Open(id + "/metadata.json")
	if err != nil {
		return rec, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > privateRecordMaxBytes {
		return rec, errors.New("Invalid recycle bin metadata")
	}
	// Refuse a symlink even if it happens to point to another regular file in root.
	linfo, err = root.Lstat(id + "/metadata.json")
	if err != nil || !linfo.Mode().IsRegular() || !os.SameFile(info, linfo) {
		return rec, errors.New("Invalid recycle bin metadata")
	}
	data, err := io.ReadAll(io.LimitReader(file, privateRecordMaxBytes+1))
	if err != nil || len(data) > privateRecordMaxBytes {
		return rec, errors.New("Invalid recycle bin metadata")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&rec); err != nil {
		return rec, errors.New("Invalid recycle bin metadata")
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return rec, errors.New("Invalid recycle bin metadata")
	}
	if rec.Version != trashRecordVersion || rec.ID != id || rec.Owner == "" || len(rec.Owner) > maxUsernameBytes || rec.Path == "" || rec.Path == "." || path.IsAbs(rec.Path) || path.Clean(rec.Path) != rec.Path || strings.ContainsAny(rec.Path, "\\\x00") || rec.Size < 0 || rec.DeletedAt.IsZero() || !rec.ExpiresAt.After(rec.DeletedAt) {
		return rec, errors.New("Invalid recycle bin metadata")
	}
	for _, part := range strings.Split(rec.Path, "/") {
		if part == ".." || strings.HasPrefix(part, ".") {
			return rec, errors.New("Invalid recycle bin original path")
		}
	}
	directory, err := root.Open(id)
	if err != nil {
		return rec, err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(3)
	if err != nil && err != io.EOF {
		return rec, err
	}
	for _, entry := range entries {
		if entry.Name() != "metadata.json" && entry.Name() != "payload" {
			return rec, errors.New("Unrecognized recycle bin content")
		}
	}
	if len(entries) > 2 {
		return rec, errors.New("Unrecognized recycle bin content")
	}
	payload, err := root.Lstat(id + "/payload")
	if err != nil {
		return rec, err
	}
	if (payload.Mode()&os.ModeSymlink == 0 && payload.IsDir() != rec.IsDir) || (!payload.IsDir() && !payload.Mode().IsRegular() && payload.Mode()&os.ModeSymlink == 0) {
		return rec, errors.New("Invalid recycle bin payload")
	}
	return rec, nil
}

// scanTrash only accepts bounded, explicitly marked records. Unknown files
// cause a safe failure instead of becoming candidates for recursive deletion.
func scanTrash(ctx context.Context, root *os.Root, maximum int) ([]trashRecord, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	records := []trashRecord{}
	seen := 0
	for {
		entries, e := dir.ReadDir(128)
		if e != nil && e != io.EOF {
			return nil, e
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			seen++
			if seen > maximum {
				return nil, errors.New("Recycle bin item scan exceeds its configured limit")
			}
			rec, err := readTrashRecord(root, entry.Name())
			if os.IsNotExist(err) && rec.ID == "" && entry.IsDir() && validTrashID(entry.Name()) {
				// Admission creates the ID directory first and cleanup removes it last.
				// A nonrecursive remove recovers these empty directories and refuses
				// directories that still contain a payload or any unrecognized file.
				if removeErr := root.Remove(entry.Name()); removeErr == nil {
					continue
				}
			}
			if os.IsNotExist(err) && rec.Version == trashRecordVersion && rec.ID == entry.Name() {
				// Metadata was durably saved before moving the source. With no
				// payload and no other entries, either admission never committed
				// or restoration completed before metadata cleanup. Remove only
				// that verified metadata, never an unknown orphan payload.
				if e := root.Remove(rec.ID + "/metadata.json"); e != nil {
					return nil, e
				}
				if e := root.Remove(rec.ID); e != nil {
					return nil, e
				}
				continue
			}
			if err != nil {
				return nil, err
			}
			records = append(records, rec)
		}
		if e == io.EOF {
			return records, nil
		}
	}
}

func removeTrashRecord(root *os.Root, rec trashRecord) error {
	// Root.RemoveAll never follows symlinks inside a directory tree.
	if err := root.RemoveAll(rec.ID + "/payload"); err != nil {
		return err
	}
	if err := root.Remove(rec.ID + "/metadata.json"); err != nil {
		return err
	}
	return root.Remove(rec.ID)
}
func (s *Server) trashRecordsLocked(r *http.Request, root *os.Root) ([]trashRecord, error) {
	// Permit inspection/cleanup after an operator reduces the admission quota.
	records, err := scanTrash(r.Context(), root, 100000)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	live := records[:0]
	// Bound each maintenance pass. Remaining expired items still consume
	// admission quota until removed, but cannot be listed or restored.
	cleaned := 0
	for _, rec := range records {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		if !rec.ExpiresAt.After(now) && cleaned < 16 {
			if err := removeTrashRecord(root, rec); err != nil {
				return nil, err
			}
			cleaned++
		} else {
			live = append(live, rec)
		}
	}
	return live, nil
}

// cleanupTrashRoot is safe to call periodically for a configured root. Scoped
// roots are also cleaned lazily during their own recycle-bin operations.
func (s *Server) cleanupTrashRoot(r *http.Request) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	root, err := openTrash(s.fs(r), false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	_, err = s.trashRecordsLocked(r, root)
	return err
}

// trashItem is called with opMu already held, after ordinary delete permission
// checks. Moving a file to trash must never silently become permanent deletion.
func (s *Server) trashItem(r *http.Request, source string) error {
	owner, err := trashOwner(r)
	if err != nil {
		return err
	}
	source, err = s.path(r, source)
	if err != nil || source == "." {
		return errors.New("Invalid recycle bin source")
	}
	entries, err := s.operationTreePolicy(r, source, true)
	if err != nil {
		return err
	}
	var bytes int64
	for _, entry := range entries {
		if !entry.info.IsDir() {
			if entry.info.Size() < 0 || entry.info.Size() > math.MaxInt64-bytes {
				return errors.New("Recycle bin size overflow")
			}
			bytes += entry.info.Size()
		}
	}
	limits := s.trashLimits(r)
	if limits.items <= 0 || limits.hours <= 0 || (limits.bytes > 0 && bytes > limits.bytes) {
		return errors.New("Recycle bin capacity exceeded; permanently remove selected recycled items first")
	}
	root, err := openTrash(s.fs(r), true)
	if err != nil {
		return err
	}
	defer root.Close()
	records, err := s.trashRecordsLocked(r, root)
	if err != nil {
		return err
	}
	used := int64(0)
	for _, rec := range records {
		if rec.Size > math.MaxInt64-used {
			return errors.New("Recycle bin size overflow")
		}
		used += rec.Size
	}
	if bytes > math.MaxInt64-used {
		return errors.New("Recycle bin size overflow")
	}
	if len(records) >= limits.items || (limits.bytes > 0 && used > limits.bytes-bytes) {
		return errors.New("Recycle bin capacity exceeded; permanently remove selected recycled items first")
	}
	id := randomID()
	now := time.Now().UTC()
	info, err := s.fs(r).Stat(source)
	if err != nil {
		return err
	}
	rec := trashRecord{Version: trashRecordVersion, ID: id, Path: source, Owner: owner, IsDir: info.IsDir(), Size: bytes, DeletedAt: now, ExpiresAt: now.Add(time.Duration(limits.hours) * time.Hour)}
	// Measure the encoded representation before creating a record or moving
	// user data. JSON escaping can expand an otherwise valid filesystem path.
	encoded, err := marshalPrivateRecord(rec)
	if err != nil {
		return err
	}
	if err = root.Mkdir(id, 0700); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = root.Remove(id + "/metadata.json")
			_ = root.Remove(id)
		}
	}()
	file, err := root.OpenFile(id+"/metadata.json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(encoded)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// Both names are relative to the same already-open data root.
	if err = s.fs(r).Rename(source, path.Join(trashDirectory, id, "payload")); err != nil {
		return err
	}
	committed = true
	return nil
}

type trashNode struct {
	info   os.FileInfo
	link   string
	future string
}

// Inspect stored entries without dereferencing links. Validate each future
// path, including symlinks in the restored tree, before the atomic rename.
func (s *Server) validateTrashRestore(r *http.Request, store *os.Root, rec trashRecord, dest string) error {
	if _, err := s.destinationPath(r, dest, rec.IsDir); err != nil {
		return err
	}
	if err := operationMustNotExist(s.fs(r), dest); err != nil {
		return err
	}
	parent, err := s.fs(r).Stat(path.Dir(dest))
	if err != nil || !parent.IsDir() {
		return errors.New("Original parent directory is unavailable")
	}
	base, err := s.physicalPath(r, dest)
	if err != nil {
		return err
	}
	pending := map[string]trashNode{}
	limit := s.operationLimit(r, "max_recursive_entries", 100000)
	var walk func(string, string, int) error
	walk = func(stored, relative string, depth int) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		if int64(len(pending)) >= limit || depth > 128 {
			return errors.New("Recycle bin restore exceeds traversal limit")
		}
		info, err := store.Lstat(stored)
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return errors.New("Unsupported recycled filesystem object")
		}
		target := path.Join(dest, relative)
		node := trashNode{info: info, future: target}
		if info.Mode()&os.ModeSymlink != 0 {
			node.link, err = store.Readlink(stored)
			if err != nil {
				return err
			}
		}
		pending[path.Join(base, relative)] = node
		if !info.IsDir() {
			return nil
		}
		dir, err := store.Open(stored)
		if err != nil {
			return err
		}
		defer dir.Close()
		for {
			entries, e := dir.ReadDir(128)
			if e != nil && e != io.EOF {
				return e
			}
			for _, entry := range entries {
				if err = walk(path.Join(stored, entry.Name()), path.Join(relative, entry.Name()), depth+1); err != nil {
					return err
				}
			}
			if e == io.EOF {
				return nil
			}
		}
	}
	if err = walk(rec.ID+"/payload", "", 0); err != nil {
		return err
	}
	for name, node := range pending {
		links := 0
		_, info, resolveErr := s.resolveTrashFuturePath(r, name, pending, &links)
		if resolveErr != nil {
			return resolveErr
		}
		if _, err = s.destinationPath(r, node.future, info.IsDir()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) resolveTrashFuturePath(r *http.Request, name string, pending map[string]trashNode, links *int) (string, os.FileInfo, error) {
	parts, current := strings.Split(name, "/"), "."
	previous, err := s.fs(r).Lstat(".")
	if err != nil {
		return "", nil, err
	}
	for len(parts) > 0 {
		if err := r.Context().Err(); err != nil {
			return "", nil, err
		}
		part := parts[0]
		parts = parts[1:]
		if !previous.IsDir() {
			return "", nil, errors.New("Restored path parent is not a directory")
		}
		switch part {
		case "", ".":
			continue
		case "..":
			if current == "." {
				return "", nil, errors.New("Restored link leaves data root")
			}
			current = path.Dir(current)
			if node, exists := pending[current]; exists {
				previous = node.info
			} else {
				previous, err = s.fs(r).Lstat(current)
				if err != nil {
					return "", nil, err
				}
			}
			continue
		}
		candidate := path.Join(current, part)
		if err := s.checkPathName(r, candidate); err != nil {
			return "", nil, err
		}
		node, exists := pending[candidate]
		if !exists {
			info, err := s.fs(r).Lstat(candidate)
			if err != nil {
				return "", nil, errors.New("Restored link target is unavailable")
			}
			actual, err := actualPathComponent(r.Context(), s.fs(r), current, part, info)
			if err != nil {
				return "", nil, err
			}
			candidate = path.Join(current, actual)
			node.info = info
			if info.Mode()&os.ModeSymlink != 0 {
				node.link, err = s.fs(r).Readlink(candidate)
				if err != nil {
					return "", nil, err
				}
			}
		}
		if err := s.checkPathName(r, candidate); err != nil {
			return "", nil, err
		}
		if node.info.Mode()&os.ModeSymlink == 0 {
			if err := s.checkFilters(r, candidate, node.info.IsDir()); err != nil {
				return "", nil, err
			}
			current = candidate
			previous = node.info
			continue
		}
		(*links)++
		if !s.boolOpt(r, "allow_symlinks") || *links > 32 || node.link == "" || path.IsAbs(node.link) || strings.ContainsAny(node.link, "\\\x00") {
			return "", nil, errors.New("Invalid restored symbolic link")
		}
		// Do not path.Clean the raw target: '..' applies after each earlier
		// symlink has been expanded, exactly as it does on the filesystem.
		current, previous, err = s.resolveTrashFuturePath(r, current+"/"+node.link, pending, links)
		if err != nil {
			return "", nil, err
		}
		if err = s.checkFilters(r, candidate, previous.IsDir()); err != nil {
			return "", nil, err
		}
	}
	return current, previous, nil
}

// Each deletion gets an immutable, fixed-length ID, even if a path is reused.
func trashSnapshot(records []trashRecord) string {
	ids := make([]string, len(records))
	for i, rec := range records {
		ids[i] = rec.ID
	}
	sort.Strings(ids)
	h := sha256.New()
	for _, id := range ids {
		io.WriteString(h, id)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// emptyTrashLocked removes only records that this account can currently list
// and permanently delete. Keep expiry maintenance separate so this action does
// not remove another owner's expired payloads as a side effect.
func (s *Server) emptyTrashLocked(r *http.Request, owner string, p Params) (int, any) {
	deleted := 0
	failure := func(err error) (int, any) {
		return 400, map[string]any{"success": false, "error": operationError(err), "deleted": deleted}
	}
	root, err := openTrash(s.fs(r), false)
	var records []trashRecord
	if err == nil {
		defer root.Close()
		records, err = scanTrash(r.Context(), root, 100000)
		if err != nil {
			return failure(err)
		}
	} else if !os.IsNotExist(err) {
		return failure(err)
	}
	eligible := make([]trashRecord, 0, len(records))
	for _, rec := range records {
		if err = r.Context().Err(); err != nil {
			return failure(err)
		}
		if rec.Owner != owner || !rec.ExpiresAt.After(time.Now()) {
			continue
		}
		if _, err = s.destinationPath(r, rec.Path, rec.IsDir); err != nil {
			if r.Context().Err() != nil {
				return failure(r.Context().Err())
			}
			continue
		}
		eligible = append(eligible, rec)
	}
	if _, supplied := p["snapshot"]; supplied && p.String("snapshot") != trashSnapshot(eligible) {
		return http.StatusConflict, map[string]any{"success": false, "deleted": 0, "code": "trash_changed", "error": "Recycle bin contents have changed"}
	}
	for i, rec := range eligible {
		if err = r.Context().Err(); err != nil {
			recordAuditUnattempted(r, len(eligible)-i)
			return failure(err)
		}
		err = removeTrashRecord(root, rec)
		recordAuditOperation(r, rec.Path, "", err == nil, err != nil)
		if err != nil {
			recordAuditUnattempted(r, len(eligible)-i-1)
			return failure(err)
		}
		deleted++
	}
	return 200, map[string]any{"success": true, "deleted": deleted}
}

// The browser lists the bin before and after a selection. Validate only the
// requested records inside each batch so unrelated records are not rescanned.
const trashBatchLimit = 100

func (s *Server) trashBatchLocked(r *http.Request, root *os.Root, owner, action string, p Params) (int, any) {
	raw, ok := p["ids"].([]any)
	_, hasID := p["id"]
	if !ok || hasID || len(raw) == 0 || len(raw) > trashBatchLimit {
		return operationFailure(400, "Expected 1 to 100 recycle bin IDs")
	}
	_, keepBoth := p["conflict"]
	if keepBoth && (action != "trash_restore" || p["conflict"] != "keep_both") {
		return operationFailure(400, "Invalid conflict policy")
	}
	ids := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, value := range raw {
		id, ok := value.(string)
		if !ok || !validTrashID(id) || seen[id] {
			return operationFailure(400, "Invalid or duplicate recycle bin ID")
		}
		seen[id] = true
		ids = append(ids, id)
	}
	results := make(map[string]any, len(ids))
	for i, id := range ids {
		if r.Context().Err() != nil {
			recordAuditUnattempted(r, len(ids)-i)
			return 200, map[string]any{"success": true, "interrupted": true, "results": results}
		}
		rec, err := readTrashRecord(root, id)
		if err != nil {
			message := operationError(err)
			if os.IsNotExist(err) {
				message = "Recycle bin item not found"
			}
			recordAuditOperation(r, "", "", false, false)
			results[id] = map[string]any{"success": false, "error": message}
			continue
		}
		_, results[id] = s.changeTrashRecordLocked(r, root, rec, owner, action, p)
	}
	return 200, map[string]any{"success": true, "results": results}
}

func (s *Server) changeTrashRecordLocked(r *http.Request, root *os.Root, rec trashRecord, owner, action string, p Params) (int, any) {
	if rec.Owner != owner || !rec.ExpiresAt.After(time.Now()) {
		recordAuditOperation(r, "", "", false, false)
		return operationFailure(404, "Recycle bin item not found")
	}
	if _, err := s.destinationPath(r, rec.Path, rec.IsDir); err != nil {
		recordAuditOperation(r, "", "", false, false)
		return operationFailure(403, "Original path is no longer permitted")
	}
	if action == "trash_restore" {
		conflict, specified := p["conflict"]
		if specified && conflict != "keep_both" {
			return operationFailure(http.StatusBadRequest, "Invalid conflict policy")
		}
		return s.restoreTrashLocked(r, root, rec, specified)
	}
	if action != "trash_delete" {
		return operationFailure(400, "Unknown recycle bin action")
	}
	err := removeTrashRecord(root, rec)
	recordAuditOperation(r, rec.Path, "", err == nil, err != nil)
	if err != nil {
		return operationFailure(400, operationError(err))
	}
	return 200, map[string]any{"success": true}
}

func (s *Server) handleTrash(w http.ResponseWriter, r *http.Request, action string, p Params) {
	owner, err := trashOwner(r)
	if err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	if !s.matchesPageScope(w, r) {
		return
	}
	s.opMu.Lock()
	status, result := func() (int, any) {
		defer s.opMu.Unlock()
		if action == "trash_empty" {
			return s.emptyTrashLocked(r, owner, p)
		}
		root, err := openTrash(s.fs(r), false)
		if os.IsNotExist(err) && action == "trash_list" {
			limits := s.trashLimits(r)
			return 200, map[string]any{"success": true, "items": []any{}, "snapshot": trashSnapshot(nil), "bytes": 0, "max_bytes": limits.bytes, "max_items": limits.items, "retention_hours": limits.hours}
		}
		if err != nil {
			return operationFailure(400, operationError(err))
		}
		defer root.Close()
		if _, batch := p["ids"]; batch && (action == "trash_restore" || action == "trash_delete") {
			return s.trashBatchLocked(r, root, owner, action, p)
		}
		records, err := s.trashRecordsLocked(r, root)
		if err != nil {
			return operationFailure(400, operationError(err))
		}
		if action == "trash_list" {
			limits := s.trashLimits(r)
			visible := []trashRecord{}
			var used int64
			for _, rec := range records {
				if rec.Size > math.MaxInt64-used {
					return operationFailure(400, "Recycle bin size overflow")
				}
				used += rec.Size
				if rec.Owner == owner && rec.ExpiresAt.After(time.Now()) {
					if _, err = s.destinationPath(r, rec.Path, rec.IsDir); err == nil {
						visible = append(visible, rec)
					}
				}
			}
			sort.Slice(visible, func(i, j int) bool { return visible[i].DeletedAt.After(visible[j].DeletedAt) })
			return 200, map[string]any{"success": true, "items": visible, "snapshot": trashSnapshot(visible), "bytes": used, "max_bytes": limits.bytes, "max_items": limits.items, "retention_hours": limits.hours}
		}
		id := p.String("id")
		if !validTrashID(id) {
			return operationFailure(400, "Invalid recycle bin item")
		}
		for _, rec := range records {
			if rec.ID == id {
				return s.changeTrashRecordLocked(r, root, rec, owner, action, p)
			}
		}
		return operationFailure(404, "Recycle bin item not found")
	}()
	writeJSON(w, status, result)
}

func (s *Server) restoreTrashLocked(r *http.Request, store *os.Root, rec trashRecord, keepBoth bool) (int, any) {
	dest := rec.Path
	fail := func(status int, err error) (int, any) {
		recordAuditOperation(r, rec.Path, dest, false, false)
		if errors.Is(err, errDestinationExists) || errors.Is(err, os.ErrExist) {
			return http.StatusConflict, map[string]any{"success": false, "error": errDestinationExists.Error(), "code": "name_conflict"}
		}
		return operationFailure(status, operationError(err))
	}
	if keepBoth {
		name, err := operationUnique(s.fs(r), rec.Path, rec.IsDir)
		if err != nil {
			return fail(http.StatusConflict, err)
		}
		dest = name
	}
	if err := s.validateTrashRestore(r, store, rec, dest); err != nil {
		return fail(http.StatusConflict, err)
	}
	source := path.Join(trashDirectory, rec.ID, "payload")
	// The recycle record must be consumed in the same step that publishes the payload.
	// A hard-link fallback can publish the destination but fail to unlink the record's payload.
	err := renameAbsentWithLinkFallback(s.fs(r), source, dest, false)
	if err == errExclusiveRenameUnsupported {
		err = fallbackTrashRename(s.fs(r), source, dest, keepBoth)
	}
	if err != nil {
		return fail(http.StatusBadRequest, err)
	}
	// Publishing succeeded even if cleanup fails. The record no longer has a payload to restore.
	_ = store.Remove(rec.ID + "/metadata.json")
	_ = store.Remove(rec.ID)
	recordAuditOperation(r, rec.Path, dest, true, false)
	return http.StatusOK, map[string]any{"success": true, "path": dest}
}

func fallbackTrashRename(root *os.Root, source, dest string, keepBoth bool) error {
	if keepBoth {
		return errors.New("当前资料盘不支持安全地保留两份。请先移走同名项目，再恢复到原位置。")
	}
	// Preserve ordinary restoration on mounts without exclusive rename. opMu serializes
	// Gallery writers, but external writers must not create dest between this check and Rename.
	return renameAfterFinalCheck(root, source, dest)
}

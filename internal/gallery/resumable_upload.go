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
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	resumeDirectory                  = ".gallery-uploads"
	resumeChunkBytes           int64 = 8 << 20
	resumeMaximumActive              = 32
	resumeMaximumPerAccount          = 8
	resumeMaximumReceipts            = 256
	resumeFingerprintAlgorithm       = "sha256-chunks-v1"
)

type resumableUploads struct {
	mu   sync.Mutex
	busy map[string]bool
}

func newResumableUploads() *resumableUploads { return &resumableUploads{busy: make(map[string]bool)} }

type resumeRecord struct {
	Format         int    `json:"format"`
	ID             string `json:"id"`
	Owner          string `json:"owner"`
	Root           string `json:"root"`
	Directory      string `json:"directory"`
	RelativePath   string `json:"relative_path"`
	Filename       string `json:"filename"`
	Size           int64  `json:"size"`
	Fingerprint    string `json:"fingerprint"`
	Algorithm      string `json:"fingerprint_algorithm"`
	Offset         int64  `json:"offset"`
	Expires        int64  `json:"expires_at"`
	State          string `json:"state"`
	Destination    string `json:"destination,omitempty"`
	FileID         string `json:"file_id,omitempty"`
	Temporary      string `json:"temporary,omitempty"`
	Acknowledged   bool   `json:"acknowledged,omitempty"`
	AcknowledgedAt int64  `json:"acknowledged_at,omitempty"`
}

type resumeError struct {
	status  int
	message string
}

func (e *resumeError) Error() string              { return e.message }
func resumeFail(status int, message string) error { return &resumeError{status, message} }
func validResumeID(id string) bool {
	if len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && id == strings.ToLower(id)
}
func (s *Server) openResumeStore() (*os.Root, error) {
	mkdirErr := s.root.Mkdir(resumeDirectory, 0700)
	if mkdirErr != nil && !errors.Is(mkdirErr, os.ErrExist) {
		return nil, mkdirErr
	}
	if mkdirErr == nil {
		if err := syncResumeDirectory(s.root, "."); err != nil {
			return nil, err
		}
	}
	info, err := s.root.Lstat(resumeDirectory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid resumable storage")
	}
	return s.root.OpenRoot(resumeDirectory)
}
func openResumeRecord(store *os.Root, id string) (*os.Root, error) {
	if !validResumeID(id) {
		return nil, resumeFail(400, "Invalid upload identifier")
	}
	info, err := store.Lstat(id)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid upload record")
	}
	return store.OpenRoot(id)
}
func readResumeRecord(dir *os.Root, id string) (*resumeRecord, error) {
	info, err := dir.Lstat("record.json")
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > privateRecordMaxBytes {
		return nil, errors.New("invalid upload record")
	}
	f, err := dir.Open("record.json")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("invalid upload record")
	}
	data, err := io.ReadAll(io.LimitReader(f, privateRecordMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > privateRecordMaxBytes {
		return nil, errors.New("invalid upload record")
	}
	var rec resumeRecord
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&rec); err != nil {
		return nil, err
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, errors.New("invalid upload record")
	}
	if rec.Format != 1 || rec.ID != id || !validResumeID(id) || !validCredentialUsername(rec.Owner) || rec.Size < 0 || rec.Size > 1<<40 || rec.Offset < 0 || rec.Offset > rec.Size || rec.Algorithm != resumeFingerprintAlgorithm || !validResumeID(rec.Fingerprint) || rec.Expires <= 0 || len(rec.Filename) > 255 || !dataFilenameAllowed(rec.Filename) || len(rec.Root) > 4096 || !safeResumeRelative(rec.Root) || len(rec.Directory) > 4096 || len(rec.RelativePath) > 4096 {
		return nil, errors.New("invalid upload record")
	}
	if rec.State != "active" && rec.State != "prepared" && rec.State != "complete" {
		return nil, errors.New("invalid upload state")
	}
	if (rec.Acknowledged && (rec.State != "complete" || rec.AcknowledgedAt <= 0)) || (!rec.Acknowledged && rec.AcknowledgedAt != 0) {
		return nil, errors.New("invalid upload acknowledgment")
	}
	if rec.Temporary != "" && rec.Temporary != ".gallery-resume-"+id {
		return nil, errors.New("invalid upload staging path")
	}
	if rec.Destination != "" && (!safeResumeRelative(rec.Destination) || rec.Destination == ".") {
		return nil, errors.New("invalid upload destination")
	}
	if rec.FileID != "" && !validResumeID(rec.FileID) {
		return nil, errors.New("invalid uploaded file identity")
	}
	return &rec, nil
}
func safeResumeRelative(value string) bool {
	return value != "" && !path.IsAbs(value) && !strings.ContainsAny(value, "\\\x00") && path.Clean(value) == value && value != ".." && !strings.HasPrefix(value, "../")
}
func writeResumeRecord(dir *os.Root, rec *resumeRecord) error {
	data, err := marshalPrivateRecord(rec)
	if err != nil {
		return err
	}
	f, name, err := operationTemp(dir, ".")
	if err != nil {
		return err
	}
	defer dir.Remove(name)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = dir.Rename(name, "record.json"); err != nil {
		return err
	}
	f, err = dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func resumeFile(dir *os.Root, name string, flags int) (*os.File, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("invalid upload data")
	}
	f, err := dir.OpenFile(name, flags, 0600)
	if err != nil {
		return nil, err
	}
	current, err := f.Stat()
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(info, current) {
		f.Close()
		return nil, errors.New("upload data changed")
	}
	return f, nil
}
func (s *Server) resumeLimit(r *http.Request) int64 {
	limit := s.operationLimit(r, "upload_max_filesize", 1<<30)
	return min(limit, s.operationLimit(r, "max_request_bytes", 1<<30), int64(1<<40))
}
func (s *Server) resumeChunkLimit(r *http.Request) int64 {
	return min(resumeChunkBytes, s.operationLimit(r, "max_request_bytes", 1<<30))
}
func (s *Server) validateResumeTarget(r *http.Request, rec *resumeRecord) error {
	if rec.Size > s.resumeLimit(r) {
		return resumeFail(413, "Upload exceeds current file limit")
	}
	dir, err := s.path(r, rec.Directory)
	if err != nil {
		return err
	}
	info, err := s.fs(r).Stat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("invalid upload directory")
	}
	relative := rec.RelativePath
	if !uploadRelativePathAllowed(relative, rec.Filename) {
		return errors.New("invalid relative upload path")
	}
	if relative != "" && relative != "null" && relative != rec.Filename {
		dir, err = s.destinationPath(r, path.Join(dir, path.Dir(relative)), true)
		if err != nil {
			return err
		}
	}
	_, err = s.destinationPath(r, path.Join(dir, rec.Filename), false)
	return err
}
func (s *Server) handleResumable(w http.ResponseWriter, r *http.Request, action string, p Params) {
	if st := state(r); st == nil || !st.Authenticated || !s.allowed(r, "upload") {
		fail(w, 403, "Resumable upload requires upload permission and login")
		return
	}
	var response map[string]any
	var err error
	if action == "upload_init" {
		response, err = s.resumeInit(r, p)
	} else {
		response, err = s.resumeExisting(w, r, action, p)
	}
	if err != nil {
		status := http.StatusBadRequest
		var failure *resumeError
		var timed net.Error
		var large *http.MaxBytesError
		switch {
		case errors.As(err, &failure):
			status = failure.status
		case errors.Is(err, os.ErrNotExist):
			status = http.StatusNotFound
		case errors.As(err, &timed) && timed.Timeout():
			status = http.StatusRequestTimeout
		case errors.As(err, &large):
			status = http.StatusRequestEntityTooLarge
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			status = http.StatusRequestTimeout
		}
		if status == 429 || status == 503 {
			w.Header().Set("Retry-After", "1")
		}
		if action == "upload_chunk" {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now())
			w.Header().Set("Connection", "close")
		}
		message := "Upload could not be processed"
		if failure != nil {
			message = failure.message
		}
		fail(w, status, message)
		return
	}
	writeJSON(w, 200, response)
}
func resumeResponse(rec *resumeRecord, chunk int64) map[string]any {
	out := map[string]any{"success": true, "id": rec.ID, "offset": rec.Offset, "size": rec.Size, "chunk_size": chunk, "expires_at": rec.Expires, "completed": rec.State == "complete", "fingerprint": rec.Fingerprint, "fingerprint_algorithm": rec.Algorithm, "acknowledged": rec.Acknowledged}
	if rec.State == "complete" {
		out["path"] = rec.Destination
		out["file_id"] = rec.FileID
		out["filename"] = path.Base(rec.Destination)
		out["url"] = galleryFileURL(rec.Destination)
	}
	return out
}

// scanResumeRecords bounds admission and cleanup to this application's private
// store. Invalid/foreign entries are not deleted. All limits are per process;
// sharing a writable data root between independent servers is unsupported.
func (s *Server) scanResumeRecords(store *os.Root, now time.Time) ([]*resumeRecord, error) {
	f, err := store.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(513)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > 512 {
		return nil, resumeFail(503, "Upload storage needs maintenance")
	}
	records := make([]*resumeRecord, 0, len(entries))
	for _, entry := range entries {
		if !validResumeID(entry.Name()) || !entry.IsDir() {
			continue
		}
		dir, err := openResumeRecord(store, entry.Name())
		if err != nil {
			return nil, err
		}
		rec, readErr := readResumeRecord(dir, entry.Name())
		if readErr != nil {
			// Admission is serialized. A missing initial manifest with only an
			// empty payload and atomic-write scratch files never acknowledged
			// an upload, and can safely be reaped after a process interruption.
			if errors.Is(readErr, os.ErrNotExist) && !s.resumable.busy[entry.Name()] {
				members, e := dir.Open(".")
				if e == nil {
					list, e := members.ReadDir(8)
					members.Close()
					safe := (e == nil || errors.Is(e, io.EOF)) && len(list) < 8
					for _, member := range list {
						info, ie := member.Info()
						safe = safe && ie == nil && info.Mode().IsRegular() &&
							((member.Name() == "data" && info.Size() == 0) || strings.HasPrefix(member.Name(), ".gallery-tmp-"))
					}
					if safe {
						for _, member := range list {
							if e = dir.Remove(member.Name()); e != nil {
								break
							}
						}
						dir.Close()
						if e != nil && !errors.Is(e, io.EOF) {
							return nil, e
						}
						if e = store.Remove(entry.Name()); e != nil {
							return nil, e
						}
						continue
					}
				}
			}
			dir.Close()
			return nil, resumeFail(503, "Incomplete upload storage needs maintenance")
		}
		if rec.Expires <= now.Unix() && !s.resumable.busy[rec.ID] {
			if err = s.removeResumeRecord(store, dir, rec); err != nil {
				dir.Close()
				return nil, err
			}
			dir.Close()
			continue
		}
		if rec.State == "complete" {
			if err = s.cleanupResumePayload(dir, rec); err != nil {
				dir.Close()
				return nil, err
			}
		}
		dir.Close()
		records = append(records, rec)
	}
	return records, nil
}
func (s *Server) removeResumeRecord(store, dir *os.Root, rec *resumeRecord) error {
	// Only unlink the exact protected staging name recorded for this upload.
	if rec.Temporary != "" {
		if err := s.root.Remove(path.Join(rec.Root, rec.Temporary)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, name := range []string{"data", "receipt", "record.json"} {
		if err := dir.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// Failed atomic manifest writes may leave only private temporary files.
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	entries, err := f.ReadDir(32)
	f.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), ".gallery-tmp-") {
			if err = dir.Remove(entry.Name()); err != nil {
				return err
			}
		}
	}
	return store.Remove(rec.ID)
}
func (s *Server) resumeInit(r *http.Request, p Params) (map[string]any, error) {
	filename := p.String("filename")
	fingerprint := p.String("fingerprint")
	size := intValue(p["size"])
	if value, ok := p["size"].(float64); ok && (math.Trunc(value) != value || value < 0 || value > 1<<40) {
		return nil, resumeFail(400, "Invalid upload size")
	}
	if _, exists := p["size"]; !exists || size < 0 || size > s.resumeLimit(r) {
		return nil, resumeFail(413, "Upload exceeds file limit")
	}
	if len(filename) > 255 || !dataFilenameAllowed(filename) || !validResumeID(fingerprint) || p.String("fingerprint_algorithm") != resumeFingerprintAlgorithm {
		return nil, resumeFail(400, "Invalid filename or upload fingerprint")
	}
	id := p.String("id")
	if _, supplied := p["id"]; !supplied {
		id = randomID()
	} else if !validResumeID(id) {
		return nil, resumeFail(400, "Invalid upload identifier")
	}
	root, err := s.accountRootPath(r)
	if err != nil {
		return nil, err
	}
	hours := s.operationLimit(r, "upload_resume_hours", 24)
	if hours > 168 {
		hours = 168
	}
	rec := &resumeRecord{Format: 1, ID: id, Owner: state(r).Username, Root: root, Directory: p.String("dir"), RelativePath: p.String("relativePath"), Filename: filename, Size: size, Fingerprint: fingerprint, Algorithm: resumeFingerprintAlgorithm, Expires: time.Now().Add(time.Duration(hours) * time.Hour).Unix(), State: "active"}
	if len(rec.Root) > 4096 || len(rec.Directory) > 4096 || len(rec.RelativePath) > 4096 {
		return nil, resumeFail(400, "Upload path is too long")
	}
	if err = s.validateResumeTarget(r, rec); err != nil {
		return nil, err
	}
	s.resumable.mu.Lock()
	defer s.resumable.mu.Unlock()
	store, err := s.openResumeStore()
	if err != nil {
		return nil, err
	}
	defer store.Close()
	records, err := s.scanResumeRecords(store, time.Now())
	if err != nil {
		return nil, err
	}
	var reserved int64
	active, account := 0, 0
	for _, other := range records {
		if other.ID == rec.ID {
			if other.Owner != rec.Owner || other.Root != rec.Root {
				return nil, resumeFail(404, "Upload not found")
			}
			if other.Directory != rec.Directory || other.RelativePath != rec.RelativePath || other.Filename != rec.Filename || other.Size != rec.Size || other.Fingerprint != rec.Fingerprint {
				return nil, resumeFail(409, "Upload identifier already belongs to a different file")
			}
			if s.resumable.busy[id] {
				return nil, resumeFail(409, "Upload is already processing a request")
			}
			return resumeResponse(other, s.resumeChunkLimit(r)), nil
		}
		if other.State == "complete" {
			continue
		}
		active++
		reserved += other.Size
		if usernameIdentity(other.Owner) == usernameIdentity(rec.Owner) {
			account++
		}
	}
	budget := s.operationLimit(r, "upload_resume_max_bytes", 4<<30)
	if size > budget || reserved > budget-size {
		return nil, resumeFail(503, "Resumable upload storage budget is full")
	}
	if active >= resumeMaximumActive || account >= resumeMaximumPerAccount {
		return nil, resumeFail(429, "Too many unfinished uploads")
	}
	// The browser explicitly acknowledges completion only after removing its
	// local retry record. Until then the receipt protects a lost response. Only
	// acknowledged receipts may be evicted early to make room for more files.
	if len(records) >= resumeMaximumReceipts {
		if err = s.evictAcknowledgedResumeRecords(store, records); err != nil {
			return nil, err
		}
	}
	if err = store.Mkdir(rec.ID, 0700); err != nil {
		return nil, err
	}
	dir, err := openResumeRecord(store, rec.ID)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := dir.OpenFile("data", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		_ = store.Remove(rec.ID)
		return nil, err
	}
	err = f.Close()
	if err == nil {
		err = writeResumeRecord(dir, rec)
	}
	if err == nil {
		err = syncResumeDirectory(store, ".")
	}
	if err != nil {
		_ = s.removeResumeRecord(store, dir, rec)
		return nil, err
	}
	return resumeResponse(rec, s.resumeChunkLimit(r)), nil
}

// Caller holds resumable.mu. Eviction unlinks only private records; the final
// user-visible file is deliberately never part of receipt cleanup.
func (s *Server) evictAcknowledgedResumeRecords(store *os.Root, records []*resumeRecord) error {
	candidates := make([]*resumeRecord, 0, len(records))
	for _, rec := range records {
		if rec.State == "complete" && rec.Acknowledged && !s.resumable.busy[rec.ID] {
			candidates = append(candidates, rec)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].AcknowledgedAt == candidates[j].AcknowledgedAt {
			return candidates[i].ID < candidates[j].ID
		}
		return candidates[i].AcknowledgedAt < candidates[j].AcknowledgedAt
	})
	required := len(records) - resumeMaximumReceipts + 1
	if len(candidates) < required {
		return resumeFail(429, "Upload completion receipts await acknowledgment or expiry")
	}
	for _, rec := range candidates[:required] {
		dir, err := openResumeRecord(store, rec.ID)
		if err != nil {
			return err
		}
		err = s.removeResumeRecord(store, dir, rec)
		dir.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) resumeExisting(w http.ResponseWriter, r *http.Request, action string, p Params) (map[string]any, error) {
	id := p.String("id")
	if !validResumeID(id) {
		return nil, resumeFail(400, "Invalid upload identifier")
	}
	s.resumable.mu.Lock()
	if s.resumable.busy[id] {
		s.resumable.mu.Unlock()
		return nil, resumeFail(409, "Upload is already processing a request")
	}
	if len(s.resumable.busy) >= resumeMaximumActive {
		s.resumable.mu.Unlock()
		return nil, resumeFail(429, "Upload requests are busy")
	}
	s.resumable.busy[id] = true
	s.resumable.mu.Unlock()
	defer func() { s.resumable.mu.Lock(); delete(s.resumable.busy, id); s.resumable.mu.Unlock() }()
	store, err := s.openResumeStore()
	if err != nil {
		return nil, err
	}
	defer store.Close()
	dir, err := openResumeRecord(store, id)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	rec, err := readResumeRecord(dir, id)
	if err != nil {
		return nil, err
	}
	root, err := s.accountRootPath(r)
	if err != nil {
		return nil, err
	}
	if rec.Owner != state(r).Username || rec.Root != root {
		return nil, resumeFail(404, "Upload not found")
	}
	if action == "upload_cancel" {
		s.resumable.mu.Lock()
		err = s.removeResumeRecord(store, dir, rec)
		s.resumable.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return map[string]any{"success": true, "cancelled": true}, nil
	}
	if rec.Expires <= time.Now().Unix() {
		return nil, resumeFail(410, "Upload has expired")
	}
	// A completion acknowledgment concerns an already committed receipt, so a
	// later moved directory or tighter size/filter setting must not prevent its
	// owner from releasing it. Authentication/root/upload permission still apply.
	if action != "upload_ack" {
		if err = s.validateResumeTarget(r, rec); err != nil {
			return nil, err
		}
	}
	if err = s.recoverResumeRecord(r, dir, rec); err != nil {
		return nil, err
	}
	switch action {
	case "upload_status":
	case "upload_ack":
		if rec.State != "complete" {
			return nil, resumeFail(409, "Only completed uploads can be acknowledged")
		}
		if !rec.Acknowledged {
			s.resumable.mu.Lock()
			rec.Acknowledged = true
			rec.AcknowledgedAt = time.Now().UnixNano()
			err = writeResumeRecord(dir, rec)
			s.resumable.mu.Unlock()
			if err != nil {
				return nil, err
			}
		}
	case "upload_chunk":
		if rec.State == "complete" {
			return nil, resumeFail(409, "Upload is already complete")
		}
		if err = s.receiveResumeChunk(w, r, dir, rec, p); err != nil {
			return nil, err
		}
	case "upload_complete":
		if rec.State != "complete" {
			if err = s.completeResume(r, dir, rec); err != nil {
				return nil, err
			}
		}

	default:
		return nil, resumeFail(400, "Unknown upload action")
	}
	return resumeResponse(rec, s.resumeChunkLimit(r)), nil
}

// No payload hard links are retained once the durable completion tombstone
// exists. Admission holds the same mutex, so reservation release is atomic with
// cleanup; a failed cleanup blocks new reservations until it can be retried.
func (s *Server) cleanupResumePayload(dir *os.Root, rec *resumeRecord) error {
	if rec.Temporary != "" {
		if err := s.root.Remove(path.Join(rec.Root, rec.Temporary)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, name := range []string{"data", "receipt"} {
		if err := dir.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
func (s *Server) finishResumeRecord(dir *os.Root, rec *resumeRecord) error {
	s.resumable.mu.Lock()
	defer s.resumable.mu.Unlock()
	rec.State = "complete"
	rec.Offset = rec.Size
	if err := writeResumeRecord(dir, rec); err != nil {
		return err
	}
	return s.cleanupResumePayload(dir, rec)
}
func syncResumeDirectory(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (s *Server) recoverResumeRecord(r *http.Request, dir *os.Root, rec *resumeRecord) error {
	if rec.State == "complete" {
		s.resumable.mu.Lock()
		defer s.resumable.mu.Unlock()
		return s.cleanupResumePayload(dir, rec)
	}
	if rec.State == "prepared" {
		receipt, err := dir.Lstat("receipt")
		if err != nil || !receipt.Mode().IsRegular() {
			return errors.New("missing upload completion receipt")
		}
		temp, te := s.fs(r).Lstat(rec.Temporary)
		destination, de := s.fs(r).Lstat(rec.Destination)
		committed := de == nil && destination.Mode().IsRegular() && os.SameFile(receipt, destination)
		if errors.Is(te, os.ErrNotExist) {
			committed = true
		} // Rename completed; never resurrect a later moved/deleted destination.
		if committed {
			// Preserve idempotency even if the committed destination has since
			// been renamed or deleted by its owner.
			return s.finishResumeRecord(dir, rec)
		}
		if te != nil || !temp.Mode().IsRegular() || !os.SameFile(receipt, temp) {
			return errors.New("upload staging identity changed")
		}
		rec.State = "active"
		rec.Destination = ""
		if err = writeResumeRecord(dir, rec); err != nil {
			return err
		}
		_ = s.fs(r).Remove(rec.Temporary)
		_ = dir.Remove("receipt")
	}
	f, err := resumeFile(dir, "data", os.O_RDWR)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() < rec.Offset {
		return errors.New("upload data is shorter than confirmed offset")
	}
	if info.Size() > rec.Offset {
		if err = f.Truncate(rec.Offset); err != nil {
			return err
		}
		if err = f.Sync(); err != nil {
			return err
		}
	}
	// A crash before preparing a commit may leave a staging link. It is private
	// and refers to the still-owned payload; removing it cannot delete user data.
	if rec.Temporary != "" {
		_ = s.fs(r).Remove(rec.Temporary)
	}
	_ = dir.Remove("receipt")
	return nil
}
func (s *Server) receiveResumeChunk(w http.ResponseWriter, r *http.Request, dir *os.Root, rec *resumeRecord, p Params) (err error) {
	contentType, _, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if parseErr != nil || contentType != "application/octet-stream" {
		return resumeFail(400, "Expected binary upload chunk")
	}
	offset, err := strconv.ParseInt(p.String("offset"), 10, 64)
	if err != nil || offset < 0 || offset != rec.Offset {
		return resumeFail(409, "Upload offset mismatch; refresh upload status")
	}
	limit := min(s.resumeChunkLimit(r), rec.Size-rec.Offset)
	if limit <= 0 {
		return resumeFail(409, "Upload data is complete")
	}
	if r.ContentLength > limit {
		return resumeFail(413, "Upload chunk exceeds limit")
	}
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		return resumeFail(429, "Too many simultaneous uploads")
	}
	controller := http.NewResponseController(w)
	idle := time.Duration(min(s.operationLimit(r, "upload_idle_timeout_seconds", 60), int64(3600))) * time.Second
	if err = controller.SetReadDeadline(time.Now().Add(idle)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	// In-memory transports have no deadlines; real HTTP transports do.
	var reader io.Reader = r.Body
	if err == nil {
		reader = &uploadIdleBody{ReadCloser: r.Body, controller: controller, idle: idle}
	}
	complete := false
	defer func() {
		if complete {
			_ = controller.SetReadDeadline(time.Time{})
		} else {
			_ = controller.SetReadDeadline(time.Now())
			w.Header().Set("Connection", "close")
		}
	}()
	f, err := resumeFile(dir, "data", os.O_RDWR)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	keepBytes := false
	defer func() {
		if err != nil && !keepBytes {
			_ = f.Truncate(offset)
			_ = f.Sync()
		}
	}()
	n, err := io.Copy(f, io.LimitReader(reader, limit))
	if err != nil {
		return err
	}
	var extra [1]byte
	count, tailErr := io.ReadFull(reader, extra[:])
	if count != 0 {
		return resumeFail(413, "Upload chunk exceeds limit")
	}
	if tailErr != nil && !errors.Is(tailErr, io.EOF) {
		return tailErr
	}
	if n == 0 {
		return resumeFail(400, "Empty upload chunk")
	}
	if err = r.Context().Err(); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	rec.Offset = offset + n
	if err = writeResumeRecord(dir, rec); err != nil {
		// Atomic rename may have succeeded even if its directory fsync failed.
		// Never truncate bytes already named by the visible manifest. Recovery
		// can safely discard them if an older manifest survives a later crash.
		visible, readErr := readResumeRecord(dir, rec.ID)
		keepBytes = readErr == nil && visible.Offset == rec.Offset
		if !keepBytes {
			rec.Offset = offset
		}
		return err
	}
	complete = true
	return nil
}

// The fingerprint is SHA-256 of the concatenated raw SHA-256 digests of fixed
// 8 MiB blocks. It matches the browser's bounded-memory identity computation;
// it is deliberately named differently from a standard whole-file SHA-256.
func resumeFingerprint(ctx context.Context, f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	combined := sha256.New()
	buf := make([]byte, resumeChunkBytes)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := io.ReadFull(f, buf)
		if n > 0 {
			sum := sha256.Sum256(buf[:n])
			_, _ = combined.Write(sum[:])
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(combined.Sum(nil)), nil
}
func (s *Server) completeResume(r *http.Request, dir *os.Root, rec *resumeRecord) error {
	if rec.Offset != rec.Size {
		return resumeFail(409, "Upload is not complete")
	}
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		return resumeFail(429, "Too many simultaneous uploads")
	}
	file, err := resumeFile(dir, "data", os.O_RDWR)
	if err != nil {
		return err
	}
	fingerprint, err := resumeFingerprint(r.Context(), file)
	if err == nil && fingerprint != rec.Fingerprint {
		err = resumeFail(422, "Upload content fingerprint does not match")
	}
	if err == nil {
		err = s.validateUploadType(r, file, rec.Filename)
	}
	if err == nil {
		err = file.Chmod(0644)
	}
	if err == nil {
		err = file.Sync()
	}
	if err == nil {
		rec.FileID, err = uploadFileID(s.fs(r).Name(), file)
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	rec.Temporary = ".gallery-resume-" + rec.ID
	if err = writeResumeRecord(dir, rec); err != nil {
		return err
	}
	if err = dir.Link("data", "receipt"); err != nil {
		return errors.New("cannot create durable upload receipt")
	}
	source := path.Join(resumeDirectory, rec.ID, "data")
	if err = s.root.Link(source, path.Join(rec.Root, rec.Temporary)); err != nil {
		_ = dir.Remove("receipt")
		return resumeFail(400, "Resumable upload requires source and destination on the same filesystem")
	}
	// Persist the staging link before the prepared manifest. A missing staging
	// link after a prepared record must mean the commit's rename took place.
	if err = syncResumeDirectory(s.fs(r), "."); err != nil {
		return err
	}

	params := Params{"dir": rec.Directory, "relativePath": rec.RelativePath}
	destination, err := s.commitUploadPrepared(r, params, rec.Filename, rec.Temporary, func(dest string) error {
		rec.State = "prepared"
		rec.Destination = dest
		return writeResumeRecord(dir, rec)
	})
	if err != nil {
		// If the hook ran, preserve its receipt and staging link for recovery.
		// Otherwise no rename was attempted and private links can be discarded.
		if rec.State != "prepared" {
			_ = s.fs(r).Remove(rec.Temporary)
			_ = dir.Remove("receipt")
		}
		recordAuditOperation(r, rec.Filename, rec.Destination, false, true)
		return err
	}
	// Persist both sides of the rename before releasing its recovery link.
	if err = syncResumeDirectory(s.fs(r), path.Dir(destination)); err != nil {
		return err
	}
	if path.Dir(destination) != "." {
		if err = syncResumeDirectory(s.fs(r), "."); err != nil {
			return err
		}
	}
	rec.Destination = destination
	if err = s.finishResumeRecord(dir, rec); err != nil {
		return err
	}

	recordAuditOperation(r, rec.Filename, destination, true, false)
	return nil
}

// cleanupResumableUploads can run without a browser request. It does not create
// storage on read-only installations or remove foreign/malformed payloads.
func (s *Server) cleanupResumableUploads() error {
	s.resumable.mu.Lock()
	defer s.resumable.mu.Unlock()
	info, err := s.root.Lstat(resumeDirectory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid resumable storage")
	}
	store, err := s.root.OpenRoot(resumeDirectory)
	if err != nil {
		return err
	}
	defer store.Close()
	_, err = s.scanResumeRecords(store, time.Now())
	return err
}

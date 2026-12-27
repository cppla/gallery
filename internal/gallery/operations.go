package gallery

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// All paths in this file are relative to an os.Root. Never pass an uploaded
// filename, archive member, or request path to an unrestricted os function.
func (s *Server) handleOperation(w http.ResponseWriter, r *http.Request, action string, p Params) {
	if action == "download_dir_zip" {
		s.downloadDirectory(w, r, p)
		return
	}
	if action == "download_selection_zip" {
		s.downloadSelection(w, r, p)
		return
	}
	// Receiving a request body must never hold the global filesystem lock.
	// Uploads stage first and acquire it only for their atomic commit.
	if action == "upload" {
		s.handleUpload(w, r, p)
		return
	}
	s.opMu.Lock()
	status, response := func() (int, any) {
		defer s.opMu.Unlock()
		return s.operationResult(r, action, p)
	}()
	// Serialize the completed response only after releasing the filesystem
	// lock. Slow readers must not block unrelated file management requests.
	writeJSON(w, status, response)
}

func operationFailure(status int, message string) (int, any) {
	return status, map[string]any{"success": false, "error": message}
}

func (s *Server) operationResult(r *http.Request, action string, p Params) (int, any) {
	if r.Context().Err() != nil {
		return operationFailure(http.StatusRequestTimeout, "Request canceled")
	}
	items, err := p.operationItems()
	if err != nil || len(items) == 0 || int64(len(items)) > s.operationLimit(r, "max_recursive_entries", 100000) {
		return operationFailure(http.StatusBadRequest, "Missing or invalid items")
	}
	paths := make([]string, 0, len(items))
	directoryByPath := make(map[string]bool, len(items))
	for _, item := range items {
		name, e := s.path(r, item.Path)
		if e != nil {
			return operationFailure(http.StatusForbidden, "Invalid item path")
		}
		info, e := s.fs(r).Stat(name)
		// Check every supplied version under the operation lock before changing
		// the first item in a batch. Older clients omit the version.
		if item.Version != "" && (e != nil || info.IsDir() != item.IsDir ||
			entryVersion(s.fs(r).Name(), name, info) != item.Version) {
			return http.StatusConflict, map[string]any{"success": false, "code": "item_changed", "error": "Selection changed; review the files before continuing"}
		}
		if e != nil || info.IsDir() != item.IsDir {
			return operationFailure(http.StatusBadRequest, "Item does not exist or has changed type")
		}
		if name == "." && action != "new_file" && action != "new_folder" && action != "get_downloadables" {
			return operationFailure(http.StatusForbidden, "Cannot modify the gallery root")
		}
		if _, seen := directoryByPath[name]; !seen {
			paths = append(paths, name)
			directoryByPath[name] = info.IsDir()
		}
	}
	first := paths[0]
	name := strings.TrimSpace(p.String("name"))
	var dest, priorVersion string
	if _, present := p["name"]; present && name != "" {
		if !operationNameAllowed(name) {
			return operationFailure(http.StatusBadRequest, "Invalid filename")
		}
		parent := path.Dir(first)
		if action == "new_folder" || action == "new_file" {
			parent = first
		}
		dest, err = s.path(r, path.Join(parent, name))
		if err == nil {
			err = operationMustNotExist(s.fs(r), dest)
		}
		if err != nil {
			return operationFailure(http.StatusBadRequest, "Invalid destination or name already exists")
		}
	}
	if action == "get_downloadables" {
		entries, e := s.operationForestPolicy(r, paths, false)
		if e != nil {
			return operationFailure(http.StatusBadRequest, operationError(e))
		}
		files := []map[string]any{}
		for _, entry := range entries {
			if entry.info.Mode().IsRegular() {
				files = append(files, map[string]any{"path": entry.name, "url_path": galleryFileURL(entry.name), "basename": path.Base(entry.name), "ext": strings.TrimPrefix(path.Ext(entry.name), "."), "filesize": entry.info.Size()})
			}
		}
		return http.StatusOK, files
	}
	var count int
	batchOperation, possiblePartialChange := false, false
	switch action {
	case "new_folder", "new_file":
		info, e := s.fs(r).Stat(first)
		if e != nil || !info.IsDir() {
			err = errors.New("Parent is not a directory")
			break
		}
		if dest == "" {
			base := "untitled-folder"
			if action == "new_file" {
				base = "untitled-file.txt"
			}
			dest, err = operationUnique(s.fs(r), path.Join(first, base), action == "new_folder")
		}
		if err == nil {
			if _, err = s.destinationPath(r, dest, action == "new_folder"); err == nil {
				if action == "new_folder" {
					err = s.fs(r).Mkdir(dest, 0755)
				} else {
					var f *os.File
					f, err = s.fs(r).OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
					if err == nil {
						possiblePartialChange = true // A close failure can leave the newly created file.
						err = f.Close()
					}
				}
			}
		}
	case "rename":
		if dest == "" {
			err = errors.New("Missing name")
			break
		}
		err = s.renameItem(r, first, dest)
	case "text_edit":
		text, ok := p["text"].(string)
		if !ok {
			err = errors.New("Missing text")
			break
		}
		if int64(len(text)) > s.textLimit(r) {
			err = errors.New("Text exceeds configured size limit")
			break
		}
		if !utf8.ValidString(text) {
			err = errTextEncoding
			break
		}
		info, e := s.fs(r).Lstat(first)
		if e != nil || !info.Mode().IsRegular() {
			err = errors.New("Text edit requires a regular file")
			break
		}
		current, _, e := readTextFile(r.Context(), s.fs(r), first, s.textLimit(r))
		if e != nil {
			err = e
			break
		}
		if _, conditional := p["text_version"]; conditional {
			// A lost acknowledgement may bring back the exact same edit.
			// Confirm it without replacing the file or changing its timestamp.
			if string(current) == text {
				recordAuditOperation(r, first, first, true, false)
				return http.StatusOK, map[string]any{"success": true, "text_version": textVersion(current)}
			}
			if p.String("text_version") != textVersion(current) {
				recordAuditOperation(r, first, first, false, false)
				return http.StatusConflict, map[string]any{"success": false, "code": "text_changed", "error": "Text changed since it was opened"}
			}
			priorVersion = entryVersion(s.fs(r).Name(), first, info)
		}
		err = operationAtomicWrite(r.Context(), s.fs(r), first, strings.NewReader(text), int64(len(text)), info.Mode().Perm())
	case "zip":
		if dest == "" {
			archiveName := "archive.zip"
			if len(paths) == 1 {
				archiveName = path.Base(first)
				if !strings.EqualFold(path.Ext(archiveName), ".zip") {
					archiveName += ".zip"
				}
			}
			dest, err = operationUnique(s.fs(r), path.Join(path.Dir(first), archiveName), false)
		}
		if err == nil {
			_, err = s.destinationPath(r, dest, false)
		}
		if err == nil {
			err = s.createArchive(r, paths, dest)
		}
	case "unzip":
		target := path.Dir(first)
		if _, ok := p["dir"]; ok {
			target = p.String("dir")
		}
		dest, err = s.path(r, target)
		if err == nil {
			// Extraction commits members individually after staging. A late
			// failure must not be logged as if nothing could have changed.
			possiblePartialChange = true
			err = s.extractArchive(r, first, dest)
		}
	case "delete", "copy", "move", "duplicate":
		keepBoth := false
		if action == "copy" || action == "move" {
			if conflict, present := p["conflict"]; present {
				if conflict != "keep_both" {
					return operationFailure(http.StatusBadRequest, "Invalid conflict policy")
				}
				keepBoth = true
			}
			if _, ok := p["dir"]; !ok {
				err = errors.New("Missing target directory")
				break
			}
			dest, err = s.path(r, p.String("dir"))
			if err != nil {
				break
			}
			info, e := s.fs(r).Stat(dest)
			if e != nil || !info.IsDir() {
				err = errors.New("Target is not a directory")
				break
			}
		}
		batchOperation = true
		failed := 0
		var savedFilename string
		var albumChanges, fileChanges map[string]string
		reportFiles, _ := p["report_file_changes"].(bool)
		useTrash := action == "delete" && s.boolOpt(r, "trash_enabled")
		for index, source := range paths {
			if r.Context().Err() != nil {
				err = r.Context().Err()
				recordAuditUnattempted(r, len(paths)-index)
				break
			}
			var e error
			target, mayHaveChanged := "", false
			if action == "delete" {
				mayHaveChanged = true // Recursive deletion is not transactional.
				if useTrash {
					e = s.trashItem(r, source)
					mayHaveChanged = false
				} else {
					e = s.removeTree(r, source)
				}
			} else {
				target = path.Join(dest, path.Base(source))
				if action == "duplicate" {
					target = dest
					if target == "" {
						info, statErr := s.fs(r).Lstat(source)
						if statErr != nil {
							e = statErr
						} else {
							target, e = operationUnique(s.fs(r), source, info.IsDir())
						}
					}
				}
				if e == nil {
					_, e = s.path(r, target)
				}
				if e == nil && (target == source || strings.HasPrefix(target, source+"/")) {
					e = errors.New("Cannot copy or move an item into itself")
				}
				if e == nil {
					e = operationCheckDestination(s.fs(r), source, target)
				}
				if e == nil && keepBoth {
					// Number the top-level album as a unit to preserve both trees.
					// opMu covers the name choice and the transfer for the entire batch.
					target, e = operationUnique(s.fs(r), target, directoryByPath[source])
				}
				if e == nil {
					if action == "move" {
						if e = s.checkRelocation(r, source, target); e == nil && !keepBoth {
							e = operationOlderDestination(s.fs(r), source, target)
						}
						if e == nil {
							mayHaveChanged = true // Link relocation may commit before source removal fails.
							e = s.moveItem(r, source, target, keepBoth)
						}
					} else {
						mayHaveChanged = true // A copy or fallback hard-link publication can partially commit.
						e = s.copyTree(r, source, target, keepBoth)
					}
				}
			}
			if e != nil {
				failed++
				err = e
			} else {
				count++
				if action == "delete" || action == "move" {
					// An empty destination means the item was deleted.
					if directoryByPath[source] {
						if albumChanges == nil {
							albumChanges = make(map[string]string)
						}
						albumChanges[source] = target
					} else if reportFiles {
						if fileChanges == nil {
							fileChanges = make(map[string]string)
						}
						fileChanges[source] = target
					}
				}
				if keepBoth && len(paths) == 1 {
					savedFilename = path.Base(target)
				}
			}
			recordAuditOperation(r, source, target, e == nil, e != nil && mayHaveChanged)
		}
		if count != 0 {
			result := map[string]any{"success": count, "fail": failed}
			if useTrash {
				result["trashed"] = count
			}
			if len(albumChanges) > 0 {
				result["album_changes"] = albumChanges
			}
			if len(fileChanges) > 0 {
				result["file_changes"] = fileChanges
			}
			if savedFilename != "" {
				result["filename"] = savedFilename
			}
			return http.StatusOK, result
		}
	default:
		err = errors.New("Unsupported file operation")
	}
	if !batchOperation {
		auditDestination := dest
		if action == "text_edit" {
			auditDestination = first
		}
		recordAuditOperation(r, first, auditDestination, err == nil, err != nil && possiblePartialChange)
	}
	if err != nil {
		return operationFailure(http.StatusBadRequest, operationError(err))
	}
	response := map[string]any{"success": true}
	if action == "text_edit" {
		if _, conditional := p["text_version"]; conditional {
			response["text_version"] = textVersion([]byte(p.String("text")))
			if st, err := s.fs(r).Stat(first); err == nil {
				response["previous_version"] = priorVersion
				response["version"] = entryVersion(s.fs(r).Name(), first, st)
			}
		}
	}
	if dest != "" {
		response["path"] = dest
		response["filename"] = path.Base(dest)
		if action == "rename" {
			if st, err := s.fs(r).Stat(dest); err == nil {
				response["version"] = entryVersion(s.fs(r).Name(), dest, st)
			}
		}
	}
	return http.StatusOK, response
}

func operationError(err error) string {
	// os.PathError exposes host implementation paths when relayed verbatim.
	var pe *os.PathError
	if errors.As(err, &pe) {
		return "File operation failed: " + pe.Err.Error()
	}
	return err.Error()
}

func (s *Server) operationLimit(r *http.Request, key string, fallback int64) int64 {
	value := s.opt(r, key)
	if canonical := map[string]string{"max_zip_entries": "max_extract_files", "max_zip_uncompressed": "max_extract_bytes", "max_text_edit_size": "max_text_bytes"}[key]; canonical != "" {
		// Canonical deployment limits take precedence over deprecated aliases,
		// including aliases retained by an older startup configuration.
		if configured := s.opt(r, canonical); configured != nil {
			value = configured
		}
	}
	v := intValue(value)
	if v <= 0 {
		return fallback
	}
	return v
}

func operationNameAllowed(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && !strings.ContainsAny(name, "<>:\"'/\\|?*#\x00\r\n") && !strings.Contains(name, "..") && !strings.HasSuffix(name, ".")
}

// Data names come from uploads or existing archive members, not the stricter
// new/rename dialog. Keep safe Linux filenames intact (including '#' and '..'
// within a component); rooted destination checks still enforce protected names
// and filters. Only an entire '..' component is parent traversal. API paths are
// JSON strings, so invalid UTF-8 names cannot be represented without corruption.
func dataFilenameAllowed(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) && !strings.ContainsAny(name, "/\\\x00\r\n")
}

// Folder uploads apply the same component rules as standalone uploads and ZIP
// extraction. No protocol may create names another cannot safely round-trip.
func uploadRelativePathAllowed(relative, filename string) bool {
	if !dataFilenameAllowed(filename) {
		return false
	}
	if relative == "" || relative == "null" || relative == filename {
		return true
	}
	if path.IsAbs(relative) || path.Clean(relative) != relative || path.Base(relative) != filename {
		return false
	}
	for _, part := range strings.Split(relative, "/") {
		if !dataFilenameAllowed(part) {
			return false
		}
	}
	return true
}

var errDestinationExists = errors.New("Destination already exists")
var errExclusiveRenameUnsupported = errors.New("Exclusive rename is unavailable")

func renameAbsent(root *os.Root, source, target string) error {
	return renameAbsentWithLinkFallback(root, source, target, true)
}

func operationMustNotExist(root *os.Root, name string) error {
	_, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		return errDestinationExists
	}
	return err
}

// Ordinary rename and archive creation also run on volumes without exclusive
// rename. Recheck the name immediately before the legacy rename on those volumes.
func renameNewPath(root *os.Root, source, target string) error {
	err := renameAbsentWithLinkFallback(root, source, target, false)
	if !errors.Is(err, errExclusiveRenameUnsupported) {
		return err
	}
	return renameAfterFinalCheck(root, source, target)
}

func renameAfterFinalCheck(root *os.Root, source, target string) error {
	if err := operationMustNotExist(root, target); err != nil {
		return err
	}
	return root.Rename(source, target)
}

func operationOlderDestination(root *os.Root, source, target string) error {
	dst, err := root.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	src, err := root.Lstat(source)
	if err != nil {
		return err
	}
	if !dst.ModTime().Before(src.ModTime()) {
		return errors.New("Destination exists and is not older than the source")
	}
	return nil
}

func operationCheckDestination(root *os.Root, source, target string) error {
	src, err := root.Stat(source)
	if err != nil {
		return err
	}
	for name := target; ; name = path.Dir(name) {
		if dst, e := root.Stat(name); e == nil && os.SameFile(src, dst) {
			return errors.New("Cannot copy or move an item into itself")
		}
		if name == "." || (!src.IsDir() && name == target) {
			break
		}
	}
	return nil
}

func operationUnique(root *os.Root, name string, directory bool) (string, error) {
	if err := operationMustNotExist(root, name); err == nil {
		return name, nil
	} else if _, e := root.Lstat(name); e != nil {
		return "", e
	}
	ext := path.Ext(name)
	if directory {
		ext = ""
	}
	base := strings.TrimSuffix(path.Base(name), ext)
	n := 2
	if i := strings.LastIndexByte(base, '-'); i > 0 {
		if number, e := strconv.Atoi(base[i+1:]); e == nil && number >= 1 && number < 1000000 {
			base, n = base[:i], number+1
		}
	}
	for ; n <= 1000000; n++ {
		suffix := "-" + strconv.Itoa(n) + ext
		candidate := path.Join(path.Dir(name), base+suffix)
		_, err := root.Lstat(candidate)
		if errors.Is(err, syscall.ENAMETOOLONG) && len(base)+len(suffix) > 255 {
			for len(base) > 0 && len(base)+len(suffix) > 255 {
				_, size := utf8.DecodeLastRuneInString(base)
				base = base[:len(base)-size]
			}
			if base == "" {
				return "", err
			}
			candidate = path.Join(path.Dir(name), base+suffix)
			_, err = root.Lstat(candidate)
		}
		if errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("Too many duplicate filenames")
}

func operationTemp(root *os.Root, dir string) (*os.File, string, error) {
	for range 10 {
		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			return nil, "", err
		}
		name := path.Join(dir, ".gallery-tmp-"+hex.EncodeToString(token[:]))
		file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return file, name, err
	}
	return nil, "", errors.New("Unable to create temporary file")
}

type operationContextReader struct {
	ctx context.Context
	src io.Reader
}

func (r operationContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

func operationCopy(ctx context.Context, dst io.Writer, src io.Reader, max int64) (int64, error) {
	if max < 0 || max == int64(^uint64(0)>>1) {
		return 0, errors.New("Invalid transfer limit")
	}
	n, err := io.Copy(dst, io.LimitReader(operationContextReader{ctx, src}, max+1))
	if err == nil && n > max {
		err = errors.New("File exceeds configured size limit")
	}
	return n, err
}

func operationAtomicWrite(ctx context.Context, root *os.Root, target string, source io.Reader, limit int64, mode os.FileMode, modified ...time.Time) error {
	f, temporary, err := operationTemp(root, path.Dir(target))
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	defer f.Close()
	if _, err = operationCopy(ctx, f, source, limit); err != nil {
		return err
	}
	if err = f.Chmod(mode & 0666); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if len(modified) != 0 {
		if err = operationSetTime(f, modified[0]); err != nil {
			return err
		}
	}
	if err = f.Close(); err != nil {
		return err
	}
	return root.Rename(temporary, target)
}

func operationSetTime(f *os.File, modified time.Time) error {
	// Set timestamps on the open descriptor. Path-based Chtimes could race
	// with a rename/symlink replacement of the temporary file.
	connection, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var stampErr error
	if err = connection.Control(func(fd uintptr) {
		stamp := syscall.NsecToTimeval(modified.UnixNano())
		stampErr = syscall.Futimes(int(fd), []syscall.Timeval{stamp, stamp})
	}); err != nil {
		return err
	}
	return stampErr
}

type operationEntry struct {
	name string
	info os.FileInfo
}

func (s *Server) operationTree(r *http.Request, start string) ([]operationEntry, error) {
	return s.operationTreePolicy(r, start, false)
}

func (s *Server) operationTreePolicy(r *http.Request, start string, strict bool) ([]operationEntry, error) {
	return s.operationForestPolicy(r, []string{start}, strict)
}

func (s *Server) operationForestPolicy(r *http.Request, starts []string, strict bool) ([]operationEntry, error) {
	limit := s.operationLimit(r, "max_recursive_entries", 100000)
	var result []operationEntry
	seen := map[string]bool{}
	var visit func(string, int) error
	visit = func(name string, depth int) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		name = path.Clean(name)
		if seen[name] {
			return nil
		}
		if int64(len(seen)) >= limit || depth > 128 {
			return errors.New("Directory exceeds configured traversal limit")
		}
		seen[name] = true
		checked, err := s.path(r, name)
		if err != nil {
			if !strict && depth != 0 {
				return nil
			}
			return errors.New("Directory contains a protected path")
		}
		info, err := s.fs(r).Lstat(checked)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			return errors.New("Special filesystem objects are not supported")
		}
		result = append(result, operationEntry{checked, info})
		if !info.IsDir() {
			return nil
		}
		f, err := s.fs(r).Open(checked)
		if err != nil {
			return err
		}
		defer f.Close()
		for {
			entries, readErr := f.ReadDir(128)
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				return readErr
			}
			for _, entry := range entries {
				if err = visit(path.Join(checked, entry.Name()), depth+1); err != nil {
					return err
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
		}
	}
	for _, start := range starts {
		if err := visit(start, 0); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// A directory relocation moves descendants without opening them. Validate
// both the entire source tree and the future paths before changing any name.
// New target paths need explicit filter checks because they do not exist yet.
func (s *Server) checkRelocation(r *http.Request, source, target string) error {
	entries, err := s.operationTreePolicy(r, source, true)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		dest := target + strings.TrimPrefix(entry.name, source)
		isDir := entry.info.IsDir()
		if entry.info.Mode()&os.ModeSymlink != 0 {
			if resolved, e := s.fs(r).Stat(entry.name); e == nil {
				isDir = resolved.IsDir()
			}
		}
		if _, err = s.destinationPath(r, dest, isDir); err != nil {
			return errors.New("Relocation would create an excluded path")
		}
	}
	return nil
}

func (s *Server) removeTree(r *http.Request, name string) error {
	if name == "." || name == "" {
		return errors.New("Cannot delete gallery root")
	}
	entries, err := s.operationTreePolicy(r, name, true)
	if err != nil {
		return err
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if err = s.fs(r).Remove(entries[i].name); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) renameItem(r *http.Request, source, target string) error {
	if err := s.checkRelocation(r, source, target); err != nil {
		return err
	}
	return renameNewPath(s.fs(r), source, target)
}

func (s *Server) copyTree(r *http.Request, source, target string, keepBoth bool) error {
	entries, err := s.operationTree(r, source)
	if err != nil {
		return err
	}
	_, initialErr := s.fs(r).Lstat(target)
	createdTarget := errors.Is(initialErr, os.ErrNotExist)
	if initialErr != nil && !createdTarget {
		return initialErr
	}
	// Preflight all target paths before creating any output.
	for _, entry := range entries {
		dest := target + strings.TrimPrefix(entry.name, source)
		isDir := entry.info.IsDir()
		if entry.info.Mode()&os.ModeSymlink != 0 {
			if resolved, e := s.fs(r).Stat(entry.name); e == nil {
				isDir = resolved.IsDir()
			}
		}
		if _, err = s.destinationPath(r, dest, isDir); err != nil {
			return errors.New("Copy would create a protected path")
		}
	}
	output := target
	if keepBoth {
		// A host process may create the selected name during a slow copy.
		// Publish the whole file or album only after its contents are complete.
		stage := path.Join(path.Dir(target), ".gallery-tmp-"+randomID())
		if err := s.fs(r).Mkdir(stage, 0700); err != nil {
			return err
		}
		defer s.fs(r).RemoveAll(stage)
		output = path.Join(stage, "item")
	}
	for _, entry := range entries {
		relative := strings.TrimPrefix(entry.name, source)
		dest := output + relative
		if entry.info.IsDir() {
			if existing, e := s.fs(r).Lstat(dest); e == nil {
				if !existing.IsDir() {
					err = errors.New("Cannot copy a directory over a file or symbolic link")
				}
			} else if errors.Is(e, os.ErrNotExist) {
				err = s.fs(r).Mkdir(dest, 0755)
			} else {
				err = e
			}
		} else if entry.info.Mode()&os.ModeSymlink != 0 {
			var link string
			link, err = s.relocatedLink(r, entry.name, target+relative)
			if err == nil {
				err = s.fs(r).Symlink(link, dest)
			}
		} else {
			if existing, e := s.fs(r).Lstat(dest); e == nil {
				if !existing.Mode().IsRegular() {
					err = errors.New("Cannot copy a file over a directory or symbolic link")
				} else if !existing.ModTime().Before(entry.info.ModTime()) {
					if entry.name == source {
						return errors.New("Destination exists and is not older than the source")
					}
					continue
				}
			} else if !errors.Is(e, os.ErrNotExist) {
				err = e
			}
			var f *os.File
			if err == nil {
				f, err = s.fs(r).Open(entry.name)
			}
			if err == nil {
				err = operationAtomicWrite(r.Context(), s.fs(r), dest, f, entry.info.Size(), entry.info.Mode().Perm(), entry.info.ModTime())
				f.Close()
			}
		}
		if err != nil {
			// Only a destination proven absent before this operation is removed.
			if createdTarget && !keepBoth {
				s.fs(r).RemoveAll(target)
			}
			return err
		}
	}
	if keepBoth {
		return renameAbsent(s.fs(r), output, target)
	}
	return nil
}

// Rebase against physical paths on both sides: either the source link target
// or the destination parent may itself contain relative links.
func (s *Server) relocatedLink(r *http.Request, source, target string) (string, error) {
	resolved, err := s.physicalPath(r, source)
	if err != nil {
		return "", err
	}
	if _, err = s.path(r, resolved); err != nil {
		return "", err
	}
	parent, err := s.physicalPath(r, path.Dir(target))
	if err != nil {
		return "", err
	}
	return filepath.Rel(parent, resolved)
}

func (s *Server) moveItem(r *http.Request, source, target string, keepBoth bool) error {
	info, err := s.fs(r).Lstat(source)
	if err != nil {
		return err
	}
	rename := s.fs(r).Rename
	if keepBoth {
		rename = func(old, new string) error { return renameAbsent(s.fs(r), old, new) }
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return rename(source, target)
	}
	rebased, err := s.relocatedLink(r, source, target)
	if err != nil {
		return err
	}
	f, temporary, err := operationTemp(s.fs(r), path.Dir(target))
	if err != nil {
		return err
	}
	f.Close()
	defer s.fs(r).Remove(temporary)
	if err = s.fs(r).Remove(temporary); err != nil {
		return err
	}
	if err = s.fs(r).Symlink(rebased, temporary); err != nil {
		return err
	}
	if err = rename(temporary, target); err != nil {
		return err
	}
	return s.fs(r).Remove(source)
}

// Reset the socket/stream deadline before each network read. A large upload
// may run for hours as long as it keeps sending data; an idle body is bounded.
type uploadIdleBody struct {
	io.ReadCloser
	controller *http.ResponseController
	idle       time.Duration
}

func (b *uploadIdleBody) Read(p []byte) (int, error) {
	if err := b.controller.SetReadDeadline(time.Now().Add(b.idle)); err != nil {
		return 0, err
	}
	return b.ReadCloser.Read(p)
}

const (
	uploadMaxFields     = 32
	uploadMaxFieldName  = 256
	uploadMaxFieldBytes = 1 << 20
)

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request, p Params) {
	controller := http.NewResponseController(w)
	bodyComplete := false
	commitStarted := false
	filename := ""
	reject := func(status int, message string) {
		if !bodyComplete {
			// Reject without draining an attacker-controlled request body.
			_ = controller.SetReadDeadline(time.Now())
			w.Header().Set("Connection", "close")
		}
		recordAuditOperation(r, filename, "", false, commitStarted)
		fail(w, status, message)
	}
	id := r.Header.Get("X-Gallery-Upload-ID")
	if id != "" && !validResumeID(id) {
		reject(http.StatusBadRequest, "Invalid upload identifier")
		return
	}
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		reject(http.StatusTooManyRequests, "Too many simultaneous uploads")
		return
	}
	idle := s.operationLimit(r, "upload_idle_timeout_seconds", 60)
	if idle > 3600 {
		idle = 3600
	}
	if err := controller.SetReadDeadline(time.Now().Add(time.Duration(idle) * time.Second)); err != nil {
		reject(http.StatusInternalServerError, "Upload transport does not support read deadlines")
		return
	}
	defer func() {
		if !bodyComplete {
			// Do not let net/http drain an incomplete body without a deadline.
			_ = controller.SetReadDeadline(time.Now())
		}
	}()
	r.Body = &uploadIdleBody{ReadCloser: r.Body, controller: controller, idle: time.Duration(idle) * time.Second}
	max := s.operationLimit(r, "upload_max_filesize", 1<<30)
	if max > 1<<40 {
		max = 1 << 40
	}
	r.Body = http.MaxBytesReader(w, r.Body, max+(2<<20))
	reader, err := r.MultipartReader()
	if err != nil {
		reject(http.StatusBadRequest, "Expected multipart upload")
		return
	}
	// Creating or removing a staging entry changes the root directory while
	// a concurrent commit may be checking its names. Serialize those two
	// directory changes, but never hold the lock while receiving the body.
	s.opMu.Lock()
	file, temporary, err := operationTemp(s.fs(r), ".")
	s.opMu.Unlock()
	if err != nil {
		reject(http.StatusInternalServerError, "Unable to create upload temporary file")
		return
	}
	defer func() {
		if temporary == "" {
			return // commitMultipart took ownership of the closed staging file.
		}
		file.Close()
		s.opMu.Lock()
		s.fs(r).Remove(temporary)
		s.opMu.Unlock()
	}()
	digest := sha256.New()
	var dst io.Writer = file
	if id != "" {
		dst = io.MultiWriter(file, digest)
	}
	fileCount, fieldCount, fieldBytes := 0, 0, 0
	for {
		part, e := reader.NextPart()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			err = e
			break
		}
		kind, disposition, e := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		if e != nil {
			err = e
			break
		}
		fieldName := disposition["name"]
		if kind != "form-data" || fieldName == "" || len(fieldName) > uploadMaxFieldName {
			err = errors.New("Invalid upload form field name")
			break
		}
		if rawName, hasFile := disposition["filename"]; hasFile {
			fileCount++
			if !utf8.ValidString(rawName) {
				err = errors.New("Uploaded filenames must use UTF-8")
				break
			}
			if fieldName != "file" || fileCount != 1 || !dataFilenameAllowed(rawName) {
				err = errors.New("Expected one file with a valid filename")
				break
			}
			filename = strings.Clone(rawName)
			_, err = operationCopy(r.Context(), dst, part, max)
		} else {
			fieldCount++
			fieldBytes += len(fieldName)
			if fieldCount > uploadMaxFields || fieldBytes > uploadMaxFieldBytes {
				err = errors.New("Upload form fields exceed limit")
				break
			}
			var data []byte
			data, err = io.ReadAll(io.LimitReader(part, int64(uploadMaxFieldBytes-fieldBytes)+1))
			fieldBytes += len(data)
			if fieldBytes > uploadMaxFieldBytes {
				err = errors.New("Upload form fields are too large")
			}
			if err == nil {
				// MIME parameter strings may refer into the full header. Retain
				// only the bounded name, not an otherwise unused large header.
				p[strings.Clone(fieldName)] = string(data)
			}
		}
		if err != nil {
			break
		}
		if err = part.Close(); err != nil {
			break
		}
	}
	// Consume the request epilogue as well, so a truncated or over-limit body
	// cannot commit a file merely because the multipart boundary was present.
	if err == nil && fileCount == 1 {
		_, err = io.Copy(io.Discard, r.Body)
	}
	if err != nil || fileCount != 1 {
		if err == nil {
			err = errors.New("Missing upload file")
		}
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			reject(http.StatusRequestTimeout, "Upload body timed out")
		} else {
			reject(http.StatusBadRequest, operationError(err))
		}
		return
	}
	if err = controller.SetReadDeadline(time.Time{}); err != nil {
		reject(http.StatusInternalServerError, "Unable to clear upload deadline")
		return
	}
	bodyComplete = true
	// Browsers escape quotes in the multipart filename, but keep the original
	// name in the relativePath field. Literal %22 sequences must stay intact.
	if original := path.Base(p.String("relativePath")); strings.Contains(original, `"`) && strings.ReplaceAll(original, `"`, "%22") == filename {
		filename = original
	}
	if err = s.validateUploadType(r, file, filename); err == nil {
		err = file.Chmod(0644)
	}
	if err == nil {
		err = file.Sync()
	}
	var fileID string
	if err == nil {
		fileID, err = uploadFileID(s.fs(r).Name(), file)
	}
	if err == nil {
		err = file.Close()
	}
	if err != nil {
		reject(http.StatusBadRequest, operationError(err))
		return
	}
	// The file commit is atomic, but folder uploads may create parent
	// directories first. A late failure cannot promise a completely unchanged tree.
	commitStarted = true
	receipt, err := s.commitMultipart(r, p, filename, temporary, id, fileID, digest.Sum(nil))
	temporary = ""
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusRequestTimeout
		} else if errors.Is(err, errUploadIDConflict) {
			commitStarted = false
			status = http.StatusConflict
		}
		reject(status, operationError(err))
		return
	}
	// Only the committed destination is authoritative. The client filename
	// can differ after collision handling or folder-upload path resolution.
	dest := receipt.path
	recordAuditOperation(r, filename, dest, true, false)
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "filename": path.Base(dest), "url": galleryFileURL(dest), "path": dest, "file_id": receipt.fileID})
}

// Validation is repeated after receipt, while mutations are serialized. The
// lock protects only validation and commit, never a network response.
func (s *Server) commitUploadPrepared(r *http.Request, p Params, filename, temporary string, prepare func(string) error) (string, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.commitUploadLocked(r, p, filename, temporary, prepare)
}

func (s *Server) commitUploadLocked(r *http.Request, p Params, filename, temporary string, prepare func(string) error) (string, error) {
	if err := r.Context().Err(); err != nil {
		return "", err
	}
	dir, err := s.path(r, p.String("dir"))
	if err == nil {
		var info os.FileInfo
		info, err = s.fs(r).Stat(dir)
		if err == nil && !info.IsDir() {
			err = errors.New("Target is not a directory")
		}
	}
	relative := p.String("relativePath")
	if err == nil && !uploadRelativePathAllowed(relative, filename) {
		err = errors.New("Invalid relative upload path")
	}
	if err == nil && relative != "" && relative != "null" && relative != filename {
		dir, err = s.destinationPath(r, path.Join(dir, path.Dir(relative)), true)
	}
	if err == nil {
		_, err = s.destinationPath(r, path.Join(dir, filename), false)
	}
	if err != nil {
		return "", err
	}
	if err = s.fs(r).MkdirAll(dir, 0755); err != nil {
		return "", errors.New("Cannot create upload directory")
	}
	dest := path.Join(dir, filename)
	switch s.strOpt(r, "upload_exists") {
	case "overwrite":
		if info, e := s.fs(r).Lstat(dest); e == nil && !info.Mode().IsRegular() {
			err = errors.New("Cannot overwrite a directory or symbolic link")
		} else if e != nil && !errors.Is(e, os.ErrNotExist) {
			err = e
		}
	case "fail":
		err = operationMustNotExist(s.fs(r), dest)
	default:
		dest, err = operationUnique(s.fs(r), dest, false)
	}
	if err == nil {
		_, err = s.destinationPath(r, dest, false)
	}
	if err == nil {
		if prepare != nil {
			err = prepare(dest)
		}
		if err == nil {
			err = s.fs(r).Rename(temporary, dest)
		}
	}
	if err != nil {
		return "", err
	}
	return dest, nil
}

func (s *Server) validateUploadType(r *http.Request, file *os.File, filename string) error {
	allowed := s.strOpt(r, "upload_allowed_file_types")
	if strings.TrimSpace(allowed) == "" {
		return nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	header := make([]byte, 512)
	n, err := file.Read(header)
	if err != nil && err != io.EOF {
		return err
	}
	mimeType := http.DetectContentType(header[:n])
	if base, _, e := mime.ParseMediaType(mimeType); e == nil {
		mimeType = base
	}
	ext := strings.ToLower(path.Ext(filename))
	matched := false
	for _, rule := range strings.Split(strings.ToLower(allowed), ",") {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			continue
		}
		if ext == "."+strings.TrimPrefix(rule, ".") {
			matched = true
		}
		if match, e := path.Match(rule, mimeType); e == nil && match {
			matched = true
		}
	}
	if !matched {
		return errors.New("Uploaded file type is not allowed")
	}
	if ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".gif" {
		file.Seek(0, io.SeekStart)
		if _, _, err := image.DecodeConfig(file); err != nil {
			return errors.New("Uploaded image is not a valid image")
		}
	}
	return nil
}

func (s *Server) archiveEntries(r *http.Request, sources []string) ([]operationEntry, error) {
	entries, err := s.operationForestPolicy(r, sources, false)
	if err != nil {
		return nil, err
	}
	if int64(len(entries)) > s.operationLimit(r, "max_zip_entries", 10000) {
		return nil, errors.New("Archive has too many entries")
	}
	var total int64
	for _, entry := range entries {
		if entry.info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("Archives cannot contain symbolic links")
		}
		if entry.info.Mode().IsRegular() {
			if entry.info.Size() < 0 || total > s.operationLimit(r, "max_zip_uncompressed", 4<<30)-entry.info.Size() {
				return nil, errors.New("Archive exceeds uncompressed size limit")
			}
			total += entry.info.Size()
		}
	}
	return entries, nil
}

func operationCommonParent(sources []string) string {
	base := path.Dir(sources[0])
	for _, source := range sources[1:] {
		// Every selected item must be below the archive's base. If the base
		// itself is selected, retain that directory by moving to its parent.
		for base != "." && !strings.HasPrefix(source, base+"/") {
			base = path.Dir(base)
		}
	}
	return base
}

func (s *Server) writeArchive(r *http.Request, dst io.Writer, sources []string, entries []operationEntry) error {
	writer := zip.NewWriter(dst)
	base := operationCommonParent(sources)
	for _, entry := range entries {
		if err := r.Context().Err(); err != nil {
			writer.Close()
			return err
		}
		name := entry.name
		if base != "." {
			name = strings.TrimPrefix(name, base+"/")
		}
		if name == "." {
			continue
		}
		header, err := zip.FileInfoHeader(entry.info)
		if err != nil {
			writer.Close()
			return err
		}
		header.Name = name
		header.Method = zip.Deflate
		if entry.info.IsDir() {
			header.Name += "/"
			header.Method = zip.Store
		}
		out, err := writer.CreateHeader(header)
		if err != nil {
			writer.Close()
			return err
		}
		if entry.info.Mode().IsRegular() {
			f, err := s.fs(r).Open(entry.name)
			if err != nil {
				writer.Close()
				return err
			}
			_, err = operationCopy(r.Context(), out, f, entry.info.Size())
			f.Close()
			if err != nil {
				writer.Close()
				return err
			}
		}
	}
	return writer.Close()
}

func (s *Server) createArchive(r *http.Request, sources []string, target string) error {
	if _, err := s.destinationPath(r, target, false); err != nil {
		return err
	}
	entries, err := s.archiveEntries(r, sources)
	if err != nil {
		return err
	}
	f, temporary, err := operationTemp(s.fs(r), path.Dir(target))
	if err != nil {
		return err
	}
	defer s.fs(r).Remove(temporary)
	defer f.Close()
	if err = s.writeArchive(r, f, sources, entries); err != nil {
		return err
	}
	if err = f.Chmod(0644); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	// Linking publishes the finished ZIP without replacing a name, including
	// on mounts that support hard links but lack exclusive rename. The deferred
	// remove owns cleanup of the private temporary name.
	if err = s.fs(r).Link(temporary, target); err == nil {
		return nil
	} else if errors.Is(err, os.ErrExist) {
		return errDestinationExists
	}
	return renameNewPath(s.fs(r), temporary, target)
}

func (s *Server) downloadDirectory(w http.ResponseWriter, r *http.Request, p Params) {
	if s.strOpt(r, "download_dir") != "zip" {
		fail(w, http.StatusForbidden, "Directory ZIP download is disabled")
		return
	}
	dir, err := s.path(r, p.String("dir"))
	if err != nil {
		fail(w, http.StatusForbidden, "Invalid directory")
		return
	}
	info, err := s.fs(r).Stat(dir)
	if err != nil || !info.IsDir() {
		fail(w, http.StatusBadRequest, "Not a directory")
		return
	}
	name := path.Base(dir)
	if name == "." {
		name = "gallery"
	}
	s.downloadArchive(w, r, []string{dir}, name)
}

// Stop decoding at the selection limit even if a large POST form contains
// many tiny entries. A nil result means an empty or invalid manifest.
func downloadSelectionItems(raw string) []Item {
	decoder := json.NewDecoder(strings.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('[') {
		return nil
	}
	var items []Item
	for decoder.More() {
		var item Item
		if len(items) >= 1000 || decoder.Decode(&item) != nil {
			return nil
		}
		items = append(items, item)
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim(']') {
		return nil
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil
	}
	return items
}

func (s *Server) downloadSelection(w http.ResponseWriter, r *http.Request, p Params) {
	var items []Item
	if _, ticket := p["ticket"]; ticket && r.Method != http.MethodPost {
		items = s.zipTickets.lookup(s.selectionOwner(r), p.String("ticket"), time.Now(), r.Method == http.MethodGet)
		if items == nil {
			fail(w, http.StatusNotFound, "Download selection expired or unavailable")
			return
		}
	} else {
		raw := p.String("items")
		if r.Method == http.MethodPost || len(raw) <= 64<<10 {
			items = downloadSelectionItems(raw)
		}
	}
	if len(items) == 0 {
		fail(w, http.StatusBadRequest, "Invalid or excessive download selection")
		return
	}
	sources := make([]string, 0, len(items))
	for _, item := range items {
		name, err := s.path(r, item.Path)
		if err != nil {
			fail(w, http.StatusForbidden, "Invalid download path")
			return
		}
		info, err := s.fs(r).Stat(name)
		if err != nil || info.IsDir() != item.IsDir {
			fail(w, http.StatusBadRequest, "Download item does not exist or has changed type")
			return
		}
		sources = append(sources, name)
	}
	if r.Method == http.MethodPost && p.String("prepare") == "1" {
		id := s.zipTickets.prepare(s.selectionOwner(r), items, time.Now())
		if id == "" {
			downloadResourceError(w, errDownloadResourcesBusy)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"url": "/api/download_selection_zip?ticket=" + id})
		return
	}
	s.downloadArchive(w, r, sources, "selection")
}

func (s *Server) downloadArchive(w http.ResponseWriter, r *http.Request, sources []string, name string) {
	lease, err := s.downloads.acquire(r.Context())
	if err != nil {
		downloadResourceError(w, err)
		return
	}
	var f *os.File
	defer func() { lease.cleanup(f) }()
	if err := lockDownloadOperation(r.Context(), &s.opMu); err != nil {
		downloadResourceError(w, err)
		return
	}
	locked := true
	unlock := func() {
		if locked {
			s.opMu.Unlock()
			locked = false
		}
	}
	defer unlock()
	entries, err := s.archiveEntries(r, sources)
	if err != nil {
		unlock()
		fail(w, http.StatusBadRequest, operationError(err))
		return
	}
	// This is application-owned temporary output, never a request-supplied path.
	f, err = os.CreateTemp(s.stateDir, "gallery-download-*.zip")
	if err != nil {
		unlock()
		fail(w, http.StatusInternalServerError, "Cannot create ZIP temporary file")
		return
	}
	budgeted := &downloadBudgetWriter{ctx: r.Context(), lease: lease, dst: f}
	if err = s.writeArchive(r, budgeted, sources, entries); err != nil {
		unlock()
		downloadResourceError(w, err)
		return
	}
	// Slow download clients must not block unrelated file management requests.
	unlock()
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	serveDownloadContent(w, r, f, name, s.downloads.limits.writeIdle)
}

func (s *Server) extractArchive(r *http.Request, source, dir string) error {
	f, err := s.fs(r).Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("Invalid ZIP file")
	}
	reader, err := openBoundedZIP(r.Context(), f, info.Size(), s.operationLimit(r, "max_zip_entries", 10000))
	if err != nil {
		return err
	}
	if int64(len(reader.File)) > s.operationLimit(r, "max_zip_entries", 10000) {
		return errors.New("Archive has too many entries")
	}
	info, err = s.fs(r).Stat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("Extraction target is not a directory")
	}
	var total uint64
	limit := uint64(s.operationLimit(r, "max_zip_uncompressed", 4<<30))
	targets := map[string]bool{}
	// Validate every member before writing anything; a safe first member does
	// not make a subsequent Zip Slip or symlink member acceptable.
	for _, member := range reader.File {
		name := strings.TrimSuffix(member.Name, "/")
		if !utf8.ValidString(name) {
			return errors.New("Archive filenames must use UTF-8")
		}
		if name == "" || name == "." || path.IsAbs(name) || strings.ContainsAny(name, "\\\x00") || path.Clean(name) != name {
			return errors.New("Unsafe archive entry path")
		}
		for _, segment := range strings.Split(name, "/") {
			if !dataFilenameAllowed(segment) {
				return errors.New("Unsafe archive entry name")
			}
		}
		if !member.Mode().IsRegular() && !member.Mode().IsDir() {
			return errors.New("Archive contains a symbolic link or special object")
		}
		target, err := s.destinationPath(r, path.Join(dir, name), member.Mode().IsDir())
		if err != nil {
			return errors.New("Archive would write a protected path")
		}
		if _, exists := targets[target]; exists {
			return errors.New("Archive contains duplicate paths")
		}
		targets[target] = member.Mode().IsDir()
		if old, e := s.fs(r).Lstat(target); e == nil {
			if old.Mode()&os.ModeSymlink != 0 || old.IsDir() != member.Mode().IsDir() || (!old.IsDir() && !old.Mode().IsRegular()) {
				return errors.New("Archive destination has an incompatible type")
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if member.UncompressedSize64 > limit-total {
			return errors.New("Archive exceeds uncompressed size limit")
		}
		total += member.UncompressedSize64
	}
	for name := range targets {
		for parent := path.Dir(name); parent != "." && parent != dir; parent = path.Dir(parent) {
			if isDir, exists := targets[parent]; exists && !isDir {
				return errors.New("Archive contains a file used as a directory")
			}
		}
	}
	// Stage all decompression and CRC checks before replacing any existing data.
	stage := path.Join(dir, ".gallery-tmp-"+randomID())
	if err = s.fs(r).Mkdir(stage, 0700); err != nil {
		// A read-only destination may have writable child albums. In this
		// case keep using the library root for staging, as older versions did.
		if dir == "." || !(errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS)) {
			return err
		}
		stage = path.Base(stage)
		if err = s.fs(r).Mkdir(stage, 0700); err != nil {
			return err
		}
	}
	defer s.fs(r).RemoveAll(stage)
	for _, member := range reader.File {
		name := strings.TrimSuffix(member.Name, "/")
		target := path.Join(stage, name)
		if member.Mode().IsDir() {
			if err = s.fs(r).MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}
		if err = s.fs(r).MkdirAll(path.Dir(target), 0755); err != nil {
			return err
		}
		in, err := member.Open()
		if err != nil {
			return err
		}
		out, err := s.fs(r).OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			in.Close()
			return err
		}
		n, copyErr := operationCopy(r.Context(), out, in, int64(member.UncompressedSize64))
		if copyErr == nil && !member.Modified.IsZero() {
			copyErr = operationSetTime(out, member.Modified)
		}
		closeErr := out.Close()
		in.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if uint64(n) != member.UncompressedSize64 {
			return errors.New("Archive member size does not match its header")
		}
	}
	for _, member := range reader.File {
		name := strings.TrimSuffix(member.Name, "/")
		target, err := s.destinationPath(r, path.Join(dir, name), member.Mode().IsDir())
		if err != nil {
			return errors.New("Archive destination changed during extraction")
		}
		if member.Mode().IsDir() {
			err = s.fs(r).MkdirAll(target, 0755)
		} else {
			if err = s.fs(r).MkdirAll(path.Dir(target), 0755); err == nil {
				err = publishArchiveMember(r.Context(), s.fs(r), path.Join(stage, name), target)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func publishArchiveMember(ctx context.Context, root *os.Root, staged, target string) error {
	if err := root.Rename(staged, target); !errors.Is(err, syscall.EXDEV) {
		return err
	}
	// A member can land on a nested mount. Copy the verified bytes into a
	// temporary file on that mount before replacing the destination.
	f, err := root.Open(staged)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return operationAtomicWrite(ctx, root, target, f, info.Size(), info.Mode().Perm(), info.ModTime())
}

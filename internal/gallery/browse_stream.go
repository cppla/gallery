package gallery

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

const (
	directoryBatchSize     = 128
	directoryEventMaxBytes = 2 << 20
	directoryWriteIdle     = 30 * time.Second
)

var errDirectoryEventTooLarge = errors.New("directory entry exceeds stream event limit")

type directoryBatchReader interface {
	ReadDir(int) ([]os.DirEntry, error)
}

// Entries are marshaled once, then assembled into bounded JSON events. Counting
// encoded bytes includes JSON's HTML escaping and newline/framing overhead.
type directoryEventBatch struct {
	prefix, suffix string
	maxBytes       int
	data           []byte
	count          int
	send           func([]byte) error
}

func (b *directoryEventBatch) add(encoded []byte) error {
	if len(b.prefix)+len(encoded)+len(b.suffix) > b.maxBytes {
		if err := b.flush(); err != nil {
			return err
		}
		return errDirectoryEventTooLarge
	}
	if b.count > 0 && (b.count >= directoryBatchSize || len(b.data)+1+len(encoded)+len(b.suffix) > b.maxBytes) {
		if err := b.flush(); err != nil {
			return err
		}
	}
	if b.count == 0 {
		b.data = append(b.data[:0], b.prefix...)
	} else {
		b.data = append(b.data, ',')
	}
	b.data = append(b.data, encoded...)
	b.count++
	return nil
}

func (b *directoryEventBatch) flush() error {
	if b.count == 0 {
		return nil
	}
	b.data = append(b.data, b.suffix...)
	err := b.send(b.data)
	b.data, b.count = b.data[:0], 0
	return err
}

func directoryJSONLine(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(data)+1 > directoryEventMaxBytes {
		return nil, errDirectoryEventTooLarge
	}
	return append(data, '\n'), nil
}

func (s *Server) streamDirectory(w http.ResponseWriter, r *http.Request, raw, knownVersion string) {
	name, f, directory, err := s.openDirectory(r, raw)
	if err != nil {
		browseError(w, err)
		return
	}
	defer f.Close()
	// Check access and open the current directory before acknowledging a cached listing.
	if knownVersion != "" && directory["directory_version"] == knownVersion {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.writeDirectoryStream(w, r, name, directory, f)
}

// Only one batch of directory entries and output is retained at a time. The
// browser sorts the growing result; the stream follows filesystem enumeration
// order and never runs image identification while producing directory entries.
func (s *Server) writeDirectoryStream(w http.ResponseWriter, r *http.Request, name string, directory map[string]any, reader directoryBatchReader) {
	responseComplete := false
	defer func() {
		if !responseComplete {
			recordAuditIncompleteResponse(r)
		}
	}()
	if r.Context().Err() != nil {
		return
	}
	entries, readErr := reader.ReadDir(directoryBatchSize)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		browseError(w, readErr)
		responseComplete = true // A normal initial JSON error is a complete response.
		return
	}
	if r.Context().Err() != nil {
		return
	}
	initial, err := directoryJSONLine(map[string]any{"type": "directory", "directory": directory})
	if err != nil {
		browseError(w, err)
		responseComplete = true
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	defer controller.SetWriteDeadline(time.Time{})
	send := func(data []byte) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		if len(data) > directoryEventMaxBytes {
			return errDirectoryEventTooLarge
		}
		// Slow readers may retain one directory descriptor, but cannot block a
		// batch write forever. Reset on exit so keep-alive requests are unaffected.
		if err := controller.SetWriteDeadline(time.Now().Add(directoryWriteIdle)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if n, err := w.Write(data); err != nil {
			return err
		} else if n != len(data) {
			return io.ErrShortWrite
		}
		return controller.Flush()
	}
	sendJSON := func(value any) error {
		data, err := directoryJSONLine(value)
		if err != nil {
			return err
		}
		return send(data)
	}
	entryError := func(err error) {
		// A broken/cancelled connection cannot receive another frame. Only a
		// locally rejected entry gets a protocol error instead of being truncated.
		if errors.Is(err, errDirectoryEventTooLarge) {
			_ = sendJSON(map[string]any{"type": "error", "error": "Directory entry is too large"})
		}
	}
	if send(initial) != nil {
		return
	}
	files := directoryEventBatch{prefix: `{"type":"files","files":[`, suffix: "]}\n", maxBytes: directoryEventMaxBytes, send: send}
	previews := directoryEventBatch{prefix: `{"type":"previews","previews":{`, suffix: "}}\n", maxBytes: directoryEventMaxBytes, send: send}
	count, images := 0, 0
	var size int64
	for {
		for _, entry := range entries {
			if r.Context().Err() != nil {
				return
			}
			filename := entry.Name()
			valid, err := s.path(r, path.Join(name, filename))
			if err != nil {
				continue
			}
			st, err := s.fs(r).Stat(valid)
			if err != nil || (!st.IsDir() && !st.Mode().IsRegular()) {
				continue
			}
			if isCustomPreview(filename, st) {
				if target := s.previewTarget(r, name, filename); target != "" {
					encoded, _ := json.Marshal(map[string]string{target: galleryURL(path.Join(name, filename))})
					if err := previews.add(encoded[1 : len(encoded)-1]); err != nil {
						entryError(err)
						return
					}
				}
				continue
			}
			item := s.fileData(r, valid, st, false)
			encoded, err := json.Marshal(item)
			if err != nil {
				_ = sendJSON(map[string]any{"type": "error", "error": "Could not encode directory entry"})
				return
			}
			if err := files.add(encoded); err != nil {
				entryError(err)
				return
			}
			if !st.IsDir() {
				count++
				size += st.Size()
			}
			if item["icon"] == "image" {
				images++
			}
		}
		if files.flush() != nil {
			return
		}
		if previews.flush() != nil {
			return
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			_, message := browseErrorResponse(readErr)
			_ = sendJSON(map[string]any{"type": "error", "error": message})
			return
		}
		if r.Context().Err() != nil {
			return
		}
		entries, readErr = reader.ReadDir(directoryBatchSize)
	}
	responseComplete = sendJSON(map[string]any{"type": "done", "files_count": count, "images_count": images, "dirsize": size}) == nil
}

// A preview mapping must not reveal the basename of a filtered or protected
// target. Match the legacy list: only mappings for visible directory entries
// are emitted, while the preview URL itself retains normal file authorization.
func (s *Server) previewTarget(r *http.Request, directory, filename string) string {
	if !isPreviewImage(filename) {
		return ""
	}
	target := strings.TrimSuffix(strings.TrimPrefix(filename, "preview-"), path.Ext(filename))
	if target == "" || target == "." || target == ".." {
		return ""
	}
	valid, err := s.path(r, path.Join(directory, target))
	if err != nil {
		return ""
	}
	st, err := s.fs(r).Stat(valid)
	if err != nil || (!st.IsDir() && !st.Mode().IsRegular()) || isCustomPreview(target, st) {
		return ""
	}
	return target
}

func (s *Server) handleFileMetadata(w http.ResponseWriter, r *http.Request, raw string) {
	name, err := s.path(r, raw)
	if err != nil {
		browseError(w, err)
		return
	}
	st, err := s.fs(r).Stat(name)
	if err != nil {
		browseError(w, err)
		return
	}
	if !st.Mode().IsRegular() {
		fail(w, http.StatusBadRequest, "Not a regular file")
		return
	}
	if r.Context().Err() != nil {
		return
	}
	item := s.fileData(r, name, st, true)
	if r.Context().Err() != nil {
		return
	}
	metadata := map[string]any{"path": item["path"], "mime": item["mime"], "filesize": item["filesize"], "mtime": item["mtime"]}
	for _, key := range []string{"image", "panorama_resized", "image_version"} {
		if value, ok := item[key]; ok {
			metadata[key] = value
		}
	}
	writeJSON(w, http.StatusOK, metadata)
}

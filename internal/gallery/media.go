package gallery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"math"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request, action string, p Params) {
	if action == "preview" {
		s.folderPreview(w, r, p)
		return
	}
	name, err := s.path(r, p.String("file"))
	if err != nil {
		browseError(w, err)
		return
	}
	kind := ""
	for _, k := range []string{"video_preview", "video_thumb", "pdf_thumb", "resize", "convert"} {
		if k == "video_preview" && action != "file" {
			continue
		}
		if v := p.String(k); v != "" && v != "0" && v != "false" {
			kind = k
			break
		}
	}
	if kind != "" {
		st, err := s.fs(r).Stat(name)
		if err != nil || !st.Mode().IsRegular() {
			fail(w, 404, "File not found")
			return
		}
		s.serveThumbnail(w, r, name, st, kind, p)
		return
	}
	f, err := s.fs(r).Open(name)
	if err != nil {
		browseError(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		fail(w, 404, "File not found")
		return
	}
	if expected := p.String("uploaded_file_id"); r.Method == http.MethodHead && expected != "" {
		if expected != uploadedFileIdentity(s.fs(r).Name(), st) {
			fail(w, http.StatusConflict, "Uploaded file has changed")
			return
		}
		// The listing used to open the viewer must still refer to this file.
		w.Header().Set("X-Gallery-Entry-Version", entryVersion(s.fs(r).Name(), name, st))
	}
	ct := fileMIME(f, name)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	// Invalidate validators from before the inline-content allowlist so that
	// previously cached active documents receive a fresh, isolated response.
	setMediaValidator(w, mediaETag(s.fs(r).Name(), name, st, "original-v2"))
	if action == "download" || fileNeedsDownload(name, ct) {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(name)}))
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	// mtime can be preserved by ZIP extraction and file replacement. Its
	// second-resolution HTTP date is not a reliable representation validator.
	http.ServeContent(w, r, path.Base(name), time.Time{}, f)
}

func fileNeedsDownload(name, ct string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".xhtml", ".svg", ".xml", ".js", ".mjs", ".php", ".php3", ".php4", ".php5", ".php7", ".php8", ".phtml", ".phar", ".shtml":
		return true
	}
	ct, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return true
	}
	// File extensions and system MIME mappings are not a complete inventory of
	// active documents. In particular, XML with an unknown extension can execute
	// XHTML scripts as text/xml. Only explicitly passive formats may be inline;
	// never allow entire image/*, text/* or +xml families.
	switch ct {
	case "text/plain", "text/csv", "application/json", "application/pdf",
		"image/jpeg", "image/png", "image/apng", "image/gif", "image/webp",
		"image/avif", "image/bmp", "image/x-ms-bmp", "image/tiff",
		"image/x-icon", "image/vnd.microsoft.icon", "image/heic", "image/heif",
		"image/jxl", "image/jp2", "image/jpx",
		"audio/mpeg", "audio/mp3", "audio/mp4", "audio/aac", "audio/x-aac",
		"audio/ogg", "audio/opus", "audio/webm", "audio/flac", "audio/x-flac",
		"audio/wav", "audio/wave", "audio/x-wav", "audio/vnd.wave",
		"audio/aiff", "audio/x-aiff", "audio/x-m4a", "audio/x-ms-wma",
		"video/mp4", "video/mpeg", "video/ogg", "video/webm", "video/quicktime",
		"video/x-m4v", "video/x-msvideo", "video/x-ms-wmv", "video/x-matroska",
		"video/mp2t", "video/3gpp", "video/3gpp2", "application/ogg",
		"application/vnd.apple.mpegurl", "application/x-mpegurl", "audio/x-mpegurl":
		return false
	default:
		return true
	}
}

func mediaETag(root, name string, st fs.FileInfo, variant string) string {
	version, ok := mediaFileVersion(st)
	if !ok {
		// Without a stable identity/change marker, do not retain derived data
		// or emit a validator that could match a replaced file.
		return ""
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("media-v3\x00%s\x00%s\x00%d\x00%d\x00%s\x00%s", root, name, st.ModTime().UnixNano(), st.Size(), version, variant)))
	return `"` + hex.EncodeToString(h[:]) + `"`
}

func setMediaValidator(w http.ResponseWriter, etag string) {
	if etag == "" {
		w.Header().Del("ETag")
		w.Header().Set("Cache-Control", "no-store")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	w.Header().Set("ETag", etag)
}

func (s *Server) mediaLimit(r *http.Request) int64 {
	n := s.intOpt(r, "media_max_filesize")
	if n <= 0 {
		return 2 << 30
	}
	return n
}

func (s *Server) thumbnailWidth(r *http.Request, p Params, kind string) (int, error) {
	n := int(s.intOpt(r, "image_resize_dimensions_retina"))
	if n <= 0 {
		n = int(s.intOpt(r, "image_resize_dimensions"))
	}
	if n <= 0 {
		n = 480
	}
	if v := p.String("resize"); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil {
			return 0, errors.New("Invalid resize dimension")
		}
		n = parsed
	}
	if n < 1 || n > 8192 {
		return 0, errors.New("Resize dimension must be between 1 and 8192")
	}
	allowed := s.strOpt(r, "image_resize_dimensions_allowed")
	if values, ok := s.opt(r, "image_resize_dimensions_allowed").([]any); ok {
		for _, v := range values {
			allowed += fmt.Sprint(v) + ","
		}
	}
	if allowed != "*" {
		ok := int64(n) == s.intOpt(r, "image_resize_dimensions") || int64(n) == s.intOpt(r, "image_resize_dimensions_retina")
		if kind == "resize" && int64(n) == s.intOpt(r, "image_resize_dimensions_viewer") {
			ok = true
		}
		for _, item := range strings.Split(allowed, ",") {
			if v, e := strconv.Atoi(strings.TrimSpace(item)); e == nil && v == n {
				ok = true
			}
		}
		if !ok {
			return 0, errors.New("Resize dimension is not allowed")
		}
	}
	return n, nil
}

type thumbnailOptions struct {
	kind           string
	width, quality int
	sceneKey       string
	stream         *videoStream
}

var errPreviewChanged = errors.New("Media changed; reload the preview")

func (s *Server) serveThumbnail(w http.ResponseWriter, r *http.Request, name string, st fs.FileInfo, kind string, p Params) {
	if !s.boolOpt(r, "load_images") || !s.boolOpt(r, "image_resize_enabled") {
		fail(w, 403, "Image previews are disabled")
		return
	}
	var err error
	width := videoPreviewWidth
	if kind != "video_preview" {
		width, err = s.thumbnailWidth(r, p, kind)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
	}
	if st.Size() > s.mediaLimit(r) {
		fail(w, 413, "Media file exceeds processing limit")
		return
	}
	quality := int(s.intOpt(r, "image_resize_quality"))
	if quality <= 0 || quality > 100 {
		quality = 85
	}
	variant := fmt.Sprintf("%s/%d/%d/%d/%t/%t", kind, width, quality, s.intOpt(r, "cache_key"), s.boolOpt(r, "image_resize_use_imagemagick"), s.boolOpt(r, "image_resize_sharpen"))
	ext := ".jpg"
	switch kind {
	case "video_thumb":
		// Discard only the old first-frame posters, including folder covers.
		variant += "/scene-v1"
	case "video_preview":
		// One size and encoding per source regardless of caller-supplied resize.
		variant = fmt.Sprintf("video-preview-v1/%d/%d", quality, s.intOpt(r, "cache_key"))
		ext = ".mp4"
	}
	// Older previews of these JPEG files ignored EXIF orientation.
	if isJPEGFilenameAlias(strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")) {
		variant += "/jpeg-exif"
	}
	etag := mediaETag(s.fs(r).Name(), name, st, variant)
	cacheEnabled := etag != "" && s.boolOpt(r, "image_resize_cache") && s.cacheStore.enabled()
	cache := filepath.Join(s.cacheDir, "images", strings.Trim(etag, `"`)+ext)
	video := kind == "video_thumb" || kind == "video_preview"
	sceneKey := ""
	jobKey := "thumbnail:" + etag
	if !cacheEnabled {
		jobKey += ":" + randomID()
	} else if video {
		// The poster and clip use different files but share one scene search.
		// A hover while a poster is loading should not start a second decoder.
		sceneKey = mediaETag(s.fs(r).Name(), name, st, fmt.Sprintf("scene-v1/%d/%d", quality, s.intOpt(r, "cache_key")))
		jobKey = "video:" + sceneKey
	}
	if cacheEnabled {
		// Cached content is still derived from this source. Stat alone does not
		// prove it remains readable after a chmod or ACL change. Close the short
		// authorization probe before queueing or sending even a conditional reply.
		if _, err = s.path(r, name); err != nil {
			browseError(w, err)
			return
		}
		source, openErr := s.fs(r).Open(name)
		if openErr != nil {
			browseError(w, openErr)
			return
		}
		current, statErr := source.Stat()
		source.Close()
		if statErr != nil || !sameMediaVersion(st, current) {
			fail(w, http.StatusConflict, "Media changed; reload the preview")
			return
		}
		if s.serveCachedThumbnail(w, r, cache, etag, sceneKey, nil) {
			return
		}
	}
	release, err := s.acquireMedia(r.Context(), jobKey)
	if err != nil {
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	defer release()
	// No source descriptor is held while queued. Revalidate its authorization,
	// identity and version before using the original cache key after waiting.
	if _, err = s.path(r, name); err != nil {
		release()
		browseError(w, err)
		return
	}
	f, err := s.fs(r).Open(name)
	if err != nil {
		release()
		browseError(w, err)
		return
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !sameMediaVersion(st, current) {
		f.Close()
		release()
		fail(w, http.StatusConflict, "Media changed while waiting; reload the preview")
		return
	}
	if cacheEnabled {
		// The previous holder of this key may have populated the cache. Release
		// both the source and decoder lease before sending to a slow client.
		if s.serveCachedThumbnail(w, r, cache, etag, sceneKey, func() { f.Close(); release() }) {
			return
		}
	}
	generate := func(req *http.Request, stream *videoStream) ([]byte, error) {
		opts := thumbnailOptions{kind: kind, width: width, quality: quality, sceneKey: sceneKey, stream: stream}
		data, err := s.makeThumbnail(req, name, f, opts)
		f.Close()
		if err != nil {
			return nil, err
		}
		if video {
			// A descriptor can outlive a move or an in-place update. Never
			// cache the old frames or give them a stale validator.
			after, statErr := s.fs(req).Stat(name)
			if statErr != nil || !sameMediaVersion(current, after) {
				return nil, errPreviewChanged
			}
		}
		if cacheEnabled {
			cacheEnabled = s.cacheStore.write(cache, data) == nil
		}
		return data, nil
	}
	if kind == "video_preview" && progressiveVideoRequest(r) {
		streamVideoPreview(w, r, release, generate)
		return
	}
	data, err := generate(r, nil)
	if err != nil {
		release()
		previewError(w, err)
		return
	}
	if cacheEnabled && s.serveCachedThumbnail(w, r, cache, etag, sceneKey, func() { data = nil; release() }) {
		return
	}
	release()
	if ext == ".mp4" && etag != "" {
		// An uncached transcode may choose a different scene or encoder on the
		// next request. Range validators must identify the actual response.
		etag = fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	}
	servePreview(w, r, bytes.NewReader(data), etag, ext)
}

func previewError(w http.ResponseWriter, err error) {
	status := http.StatusUnprocessableEntity
	switch {
	case errors.Is(err, exec.ErrNotFound):
		status = http.StatusServiceUnavailable
	case errors.Is(err, errPreviewChanged):
		status = http.StatusConflict
	}
	fail(w, status, err.Error())
}

func sameMediaVersion(before, after fs.FileInfo) bool {
	if before == nil || after == nil || !after.Mode().IsRegular() || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return false
	}
	previous, previousOK := mediaFileVersion(before)
	current, currentOK := mediaFileVersion(after)
	return previousOK == currentOK && (!previousOK || previous == current)
}

func (s *Server) serveCachedThumbnail(w http.ResponseWriter, r *http.Request, cache, etag, sceneKey string, beforeServe func()) bool {
	f, release, err := s.cacheStore.open(cache)
	if err != nil {
		return false
	}
	defer release()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return false
	}
	if beforeServe != nil {
		beforeServe()
	}
	ext := filepath.Ext(cache)
	if ext == ".mp4" {
		if progressiveVideoRequest(r) {
			// With a 206 response Chrome can wait for the index at the end
			// of a fragmented MP4 before showing even the first frame.
			// Return the same complete 200 stream on cold and warm hovers.
			setVideoStreamHeaders(w)
			w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
			_, _ = io.Copy(w, f)
			return true
		}
		// Regeneration after eviction must also invalidate old If-Range tags.
		etag = mediaETag(s.cacheDir, etag, st, "encoded-clip")
	} else if scene, ok := s.cacheStore.videoScene(sceneKey); ok && scene.length > 0 {
		// Chrome reports only the buffered length of a growing fragmented MP4.
		w.Header().Set("X-Gallery-Preview-Seconds", strconv.FormatFloat(scene.length, 'f', 3, 64))
	}
	servePreview(w, r, f, etag, ext)
	return true
}

func servePreview(w http.ResponseWriter, r *http.Request, data io.ReadSeeker, etag, ext string) {
	contentType := "image/jpeg"
	if ext == ".mp4" {
		contentType = "video/mp4"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	setMediaValidator(w, etag)
	http.ServeContent(w, r, "preview"+ext, time.Time{}, data)
}

func serveJPEG(w http.ResponseWriter, r *http.Request, data io.ReadSeeker, etag string) {
	servePreview(w, r, data, etag, ".jpg")
}

func (s *Server) makeThumbnail(r *http.Request, name string, f *os.File, opts thumbnailOptions) ([]byte, error) {
	kind, width, quality := opts.kind, opts.width, opts.quality
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	if kind == "resize" && !s.boolOpt(r, "image_resize_use_imagemagick") {
		// Inspect and decode the same private bytes. An in-place host filesystem
		// write must not replace a checked header while a decoder is allocating.
		snapshot, err := s.snapshotImage(r, f)
		if err != nil {
			return nil, err
		}
		defer os.Remove(snapshot.Name())
		defer snapshot.Close()
		f = snapshot
		cfg, _, err := image.DecodeConfig(io.LimitReader(f, 16<<20))
		if err == nil {
			orientation := readPhotoMetadata(f, ext).orientation
			sw, sh := cfg.Width, cfg.Height
			if orientation >= 5 && orientation <= 8 {
				sw, sh = sh, sw
			}
			w, h := thumbnailDimensions(sw, sh, width)
			if err := s.validateNativeImageMemory(r, sw, sh, w, h); err != nil {
				return nil, err
			}
			f.Seek(0, io.SeekStart)
			img, _, err := image.Decode(f)
			if err == nil {
				if img.Bounds().Dx() != cfg.Width || img.Bounds().Dy() != cfg.Height {
					return nil, errors.New("Decoded image dimensions differ from its header")
				}
				var src image.Image = orientedImage{img, orientation}
				dst := image.NewRGBA(image.Rect(0, 0, w, h))
				draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
				draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
				if s.boolOpt(r, "image_resize_sharpen") {
					dst = sharpenPreview(dst)
				}
				// Reserve the encoded output once, so bytes.Buffer growth cannot
				// transiently allocate another unaccounted full-size output buffer.
				out := boundedJPEGBuffer{data: make([]byte, 0, w*h*8+(32<<10))}
				if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}); err != nil {
					return nil, err
				}
				return out.data, nil
			}
		}
	}
	if kind == "pdf_thumb" && ext != "pdf" {
		return nil, errors.New("PDF preview requires a PDF file")
	}
	if (kind == "resize" || kind == "convert") && (!imageExtension(ext) || ext == "svg") {
		return nil, errors.New("Unsupported raster image")
	}
	return s.externalThumbnail(r, name, f, opts)
}

func thumbnailDimensions(w, h, width int) (int, int) {
	if w <= 0 || h <= 0 || width <= 0 {
		return 0, 0
	}
	scale := math.Min(1, math.Min(float64(width)/float64(w), float64(width)/float64(h)))
	return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
}

type boundedJPEGBuffer struct{ data []byte }

func (b *boundedJPEGBuffer) Write(p []byte) (int, error) {
	if len(p) > cap(b.data)-len(b.data) {
		return 0, errors.New("Generated preview exceeds memory budget")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

func (s *Server) snapshotImage(r *http.Request, source *os.File) (*os.File, error) {
	f, err := os.CreateTemp(s.stateDir, ".image-*")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if _, err = source.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	limit := s.mediaLimit(r)
	// Copy at most the configured amount, then check for one extra byte without
	// adding to an untrusted int64 configuration value.
	n, err := io.Copy(f, io.LimitReader(contextFileReader{r.Context(), source}, limit))
	if err != nil {
		return nil, err
	}
	var extra [1]byte
	if n == limit {
		if count, err := source.Read(extra[:]); count != 0 || (err != nil && !errors.Is(err, io.EOF)) {
			return nil, errors.New("Media file exceeds processing limit")
		}
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	ok = true
	return f, nil
}

func (s *Server) imageMemoryBudget(r *http.Request) (int64, error) {
	mem := s.intOpt(r, "image_resize_memory_limit")
	if mem == 0 {
		mem = 256
	}
	if mem < 0 || mem > math.MaxInt64/(1<<20) {
		return 0, errors.New("Invalid image memory limit")
	}
	return mem * (1 << 20), nil
}

func (s *Server) validatePixels(r *http.Request, w, h int) error {
	maxPixels := s.intOpt(r, "image_resize_max_pixels")
	if maxPixels <= 0 {
		maxPixels = 60000000
	}
	if w <= 0 || h <= 0 || int64(w) > maxPixels/int64(h) {
		return errors.New("Image dimensions exceed processing limit")
	}
	budget, err := s.imageMemoryBudget(r)
	if err != nil {
		return err
	}
	// A native 16-bit RGBA/NRGBA pixel occupies eight bytes, not four.
	if int64(w)*int64(h) > budget/8 {
		return errors.New("Image exceeds configured memory limit")
	}
	return nil
}

// The budget covers the large source, resize, kernel, sharpen and output
// buffers. It is deliberately conservative and is not a process RSS limit:
// codec internals, Go runtime overhead and concurrent jobs also consume memory.
func (s *Server) validateNativeImageMemory(r *http.Request, sw, sh, dw, dh int) error {
	if err := s.validatePixels(r, sw, sh); err != nil {
		return err
	}
	budget, err := s.imageMemoryBudget(r)
	if err != nil {
		return err
	}
	// x/image/draw represents dimensions and temporary-buffer indices as int32.
	if dw <= 0 || dh <= 0 || int64(dw) > math.MaxInt32/int64(sh) ||
		int64(sw) > (math.MaxInt32-2*int64(dw))/4 || int64(sh) > (math.MaxInt32-2*int64(dh))/4 {
		return errors.New("Image dimensions exceed scaler limits")
	}
	remaining := budget
	spend := func(count, size int64) bool {
		if count < 0 || size <= 0 || count > remaining/size {
			return false
		}
		remaining -= count * size
		return true
	}
	// EXIF orientation uses a view, so there is no rotated source allocation.
	// CatmullRom's temporary buffer holds [4]float64 per (dst width, src row).
	// Each source entry occupies 24 bytes and each contribution 16 bytes;
	// support=2 bounds contributions by 4*source + 2*destination per axis.
	if !spend(int64(sw)*int64(sh), 8) ||
		!spend(int64(dw)*int64(sh), 32) ||
		!spend(int64(dw)+int64(dh), 24) ||
		!spend(4*(int64(sw)+int64(sh))+2*(int64(dw)+int64(dh)), 16) ||
		!spend(int64(dw)*int64(dh), 4) ||
		(s.boolOpt(r, "image_resize_sharpen") && !spend(int64(dw)*int64(dh), 4)) ||
		!spend(int64(dw)*int64(dh), 8) || !spend(64<<10, 1) {
		return errors.New("Image exceeds configured memory limit")
	}
	return nil
}

func (s *Server) externalThumbnail(r *http.Request, name string, f *os.File, opts thumbnailOptions) ([]byte, error) {
	kind, width, quality := opts.kind, opts.width, opts.quality
	// Never pass user-controlled paths to external codecs. Video tools can seek
	// directly on an inherited descriptor. Other codecs use a private snapshot.
	dir, err := os.MkdirTemp(s.stateDir, "media-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	timeout := s.intOpt(r, "media_timeout_seconds")
	if timeout <= 0 || timeout > 120 {
		timeout = 45
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeout)*time.Second)
	defer cancel()
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	if kind == "video_thumb" || kind == "video_preview" {
		return s.videoPreview(ctx, r, dir, ext, f, opts)
	}
	in := filepath.Join(dir, "input."+ext)
	out := filepath.Join(dir, "output.jpg")
	copyFile, err := os.OpenFile(in, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	f.Seek(0, io.SeekStart)
	n, err := io.Copy(copyFile, io.LimitReader(contextFileReader{ctx, f}, s.mediaLimit(r)+1))
	closeErr := copyFile.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if n > s.mediaLimit(r) {
		return nil, errors.New("Media file exceeds processing limit")
	}
	var cmd *exec.Cmd
	switch kind {
	case "pdf_thumb":
		cmd = exec.CommandContext(ctx, "pdftoppm", "-f", "1", "-singlefile", "-scale-to", strconv.Itoa(width), "-jpeg", "-jpegopt", fmt.Sprintf("quality=%d", quality), in, filepath.Join(dir, "output"))
	case "resize", "convert":
		coder := rasterCoder(ext)
		if coder == "" {
			return nil, errors.New("Unsupported image format")
		}
		app := s.strOpt(r, "imagemagick_path")
		if app == "" {
			app = "convert"
		}
		budget, err := s.imageMemoryBudget(r)
		if err != nil {
			return nil, err
		}
		mem := budget / (1 << 20)
		// ImageMagick's memory and mmap pixel caches are separate resources.
		// Disable mmap instead of granting a second memory-sized allowance.
		probe := exec.CommandContext(ctx, app, "-limit", "memory", fmt.Sprintf("%dMiB", mem), "-limit", "map", "0", "-limit", "disk", "512MiB", "-ping", coder+":"+in+"[0]", "-format", "%w %h", "info:")
		probe.Dir = dir
		probe.Env = append(os.Environ(), "MAGICK_TEMPORARY_PATH="+dir, "OMP_NUM_THREADS=1")
		var dimensions, probeError cappedBuffer
		probe.Stdout = &dimensions
		probe.Stderr = &probeError
		if err := probe.Run(); err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return nil, fmt.Errorf("Preview tool is not installed: %w", exec.ErrNotFound)
			}
			return nil, errors.New("Could not read raster image dimensions")
		}
		var iw, ih int
		if _, err := fmt.Sscanf(dimensions.String(), "%d %d", &iw, &ih); err != nil {
			return nil, errors.New("Invalid raster image dimensions")
		}
		if err := s.validatePixels(r, iw, ih); err != nil {
			return nil, err
		}
		args := []string{"-limit", "memory", fmt.Sprintf("%dMiB", mem), "-limit", "map", "0", "-limit", "disk", "512MiB", "-limit", "time", "25", coder + ":" + in + "[0]", "-auto-orient", "-background", "white", "-alpha", "remove"}
		if kind == "resize" {
			args = append(args, "-thumbnail", fmt.Sprintf("%dx%d>", width, width))
		}
		if s.boolOpt(r, "image_resize_sharpen") {
			args = append(args, "-adaptive-sharpen", "0x0.75")
		}
		args = append(args, "-quality", strconv.Itoa(quality), out)
		cmd = exec.CommandContext(ctx, app, args...)
	default:
		return nil, errors.New("Unsupported preview type")
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MAGICK_TEMPORARY_PATH="+dir, "OMP_NUM_THREADS=1")
	var stderr cappedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("Preview tool is not installed: %w", exec.ErrNotFound)
		}
		if ctx.Err() != nil {
			return nil, errors.New("Media preview timed out")
		}
		return nil, errors.New("Media decoder could not generate a preview")
	}
	st, err := os.Stat(out)
	if err != nil || st.Size() == 0 {
		return nil, errors.New("Media preview is empty")
	}
	if st.Size() > 32<<20 {
		return nil, errors.New("Generated preview exceeds size limit")
	}
	return os.ReadFile(out)
}

type cappedBuffer struct{ bytes.Buffer }

type contextFileReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextFileReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func sharpenPreview(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	b := src.Bounds()
	for y := 1; y < b.Dy()-1; y++ {
		for x := 1; x < b.Dx()-1; x++ {
			o := src.PixOffset(x, y)
			for c := 0; c < 3; c++ {
				center := int(src.Pix[o+c])
				neighbors := int(src.Pix[o-4+c]) + int(src.Pix[o+4+c]) + int(src.Pix[o-src.Stride+c]) + int(src.Pix[o+src.Stride+c])
				v := center + (4*center-neighbors)/8
				dst.Pix[o+c] = uint8(max(0, min(255, v)))
			}
		}
	}
	return dst
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.Len() < 8192 {
		_, _ = b.Buffer.Write(p[:min(n, 8192-b.Len())])
	}
	return n, nil
}

const folderPreviewBatchSize = 128

type folderPreviewSource struct {
	name string
	kind string
	info fs.FileInfo
}

type folderPreviewDirectory interface {
	ReadDir(int) ([]fs.DirEntry, error)
}

// Choose the preferred source before enumerating fallback candidates. Keep the
// directory's native order, and stop reading as soon as a candidate is found.
// match still performs the normal rooted path and permission checks; those
// checks may independently inspect directory names on some filesystems.
func selectFolderPreview(ctx context.Context, directory folderPreviewDirectory, preferred string, match func(string) *folderPreviewSource) (*folderPreviewSource, error) {
	try := func(name string) (*folderPreviewSource, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		source := match(name)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return source, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if preferred != "" && path.Base(preferred) == preferred {
		source, err := try(preferred)
		if source != nil || err != nil {
			return source, err
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := directory.ReadDir(folderPreviewBatchSize)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if entry.IsDir() || entry.Name() == preferred || strings.HasPrefix(entry.Name(), "_files") {
				continue
			}
			source, err := try(entry.Name())
			if source != nil || err != nil {
				return source, err
			}
		}
		if errors.Is(err, io.EOF) || len(entries) == 0 {
			return nil, ctx.Err()
		}
	}
}

func (s *Server) folderPreview(w http.ResponseWriter, r *http.Request, p Params) {
	if !s.boolOpt(r, "folder_preview_image") || !s.boolOpt(r, "load_images") || !s.boolOpt(r, "image_resize_enabled") {
		fail(w, 403, "Folder previews are disabled")
		return
	}
	dir, err := s.path(r, p.String("dir"))
	if err != nil {
		browseError(w, err)
		return
	}
	f, err := s.fs(r).Open(dir)
	if err != nil {
		browseError(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		browseError(w, err)
		return
	}
	if !info.IsDir() {
		browseError(w, errors.New("not a directory"))
		return
	}
	maxSize := s.mediaLimit(r)
	source, err := selectFolderPreview(r.Context(), f, s.strOpt(r, "folder_preview_default"), func(name string) *folderPreviewSource {
		ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
		kind := ""
		if imageExtension(ext) && ext != "svg" {
			kind = "resize"
		} else if ext == "pdf" {
			kind = "pdf_thumb"
		} else if videoFormats[ext] != "" && ext != "ogg" {
			kind = "video_thumb"
		}
		if kind == "" {
			return nil
		}
		full, err := s.path(r, path.Join(dir, name))
		if err != nil {
			return nil
		}
		st, err := s.fs(r).Stat(full)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > maxSize {
			return nil
		}
		return &folderPreviewSource{name: full, kind: kind, info: st}
	})
	// Do not retain a directory descriptor while queueing or sending a preview.
	f.Close()
	if err != nil {
		browseError(w, err)
		return
	}
	if source != nil {
		width := s.intOpt(r, "image_resize_dimensions")
		if width <= 0 {
			width = 320
		}
		args := Params{"resize": strconv.FormatInt(width, 10)}
		s.serveThumbnail(w, r, source.name, source.info, source.kind, args)
		return
	}
	var placeholder bytes.Buffer
	_ = jpeg.Encode(&placeholder, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil)
	w.Header().Set("X-Gallery-Empty-Preview", "1")
	serveJPEG(w, r, bytes.NewReader(placeholder.Bytes()), `"empty-folder"`)
}

// orientedImage corrects EXIF orientation without allocating another full-size
// image before downsampling.
type orientedImage struct {
	src         image.Image
	orientation int
}

func (o orientedImage) ColorModel() color.Model { return o.src.ColorModel() }
func (o orientedImage) Bounds() image.Rectangle {
	b := o.src.Bounds()
	if o.orientation >= 5 && o.orientation <= 8 {
		return image.Rect(0, 0, b.Dy(), b.Dx())
	}
	return image.Rect(0, 0, b.Dx(), b.Dy())
}
func (o orientedImage) At(x, y int) color.Color {
	b := o.src.Bounds()
	w, h := b.Dx(), b.Dy()
	switch o.orientation {
	case 2:
		x = w - 1 - x
	case 3:
		x, y = w-1-x, h-1-y
	case 4:
		y = h - 1 - y
	case 5:
		x, y = y, x
	case 6:
		x, y = y, h-1-x
	case 7:
		x, y = w-1-y, h-1-x
	case 8:
		x, y = w-1-y, x
	}
	return o.src.At(b.Min.X+x, b.Min.Y+y)
}

func (s *Server) imageMetadata(r *http.Request, name string, st fs.FileInfo) map[string]any {
	key := strings.Trim(mediaETag(s.fs(r).Name(), name, st, "metadata-v2"), `"`)
	cacheEnabled := key != "" && s.boolOpt(r, "cache") && s.cacheStore.enabled()
	cache := filepath.Join(s.cacheDir, "metadata", key+".json")
	if _, err := s.path(r, name); err != nil {
		return nil
	}
	f, err := s.fs(r).Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !sameMediaVersion(st, current) {
		return nil
	}
	// EXIF and other cached metadata require the same current source read
	// permission as a fresh extraction. Returning closes f before the response.
	if cacheEnabled {
		if b, err := s.cacheStore.read(cache); err == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				return m
			}
		}
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	if ext == "svg" {
		return nil
	}
	cfg, format, err := image.DecodeConfig(io.LimitReader(f, 16<<20))
	bits, channels := 0, 0
	if err == nil {
		bits, channels = nativeImageCharacteristics(f, format, cfg)
	}
	if err != nil || ext == "dng" {
		// Native header reads do not wait behind decoders. Only external
		// identification needs a lease, and it releases its source while queued.
		f.Close()
		jobKey := "metadata:" + key
		if !cacheEnabled {
			jobKey += ":" + randomID()
		}
		release, acquireErr := s.acquireMedia(r.Context(), jobKey)
		if acquireErr != nil {
			return nil
		}
		defer release()
		if _, e := s.path(r, name); e != nil {
			return nil
		}
		fresh, e := s.fs(r).Open(name)
		if e != nil {
			return nil
		}
		defer fresh.Close()
		current, e := fresh.Stat()
		if e != nil || !sameMediaVersion(st, current) {
			return nil
		}
		f = fresh
		if cacheEnabled {
			if b, e := s.cacheStore.read(cache); e == nil {
				var m map[string]any
				if json.Unmarshal(b, &m) == nil {
					return m
				}
			}
		}
		w, h, depth, e := s.identifyDimensions(r, f, name)
		if e != nil {
			if err != nil {
				return nil
			}
		} else {
			cfg.Width, cfg.Height, format, bits = w, h, ext, depth
			channels = 0
		}
	}
	m := map[string]any{"width": cfg.Width, "height": cfg.Height, "mime": "image/" + format}
	if bits > 0 {
		m["bits"] = bits
	}
	if channels > 0 {
		m["channels"] = channels
	}
	photo := readPhotoMetadata(f, ext)
	if len(photo.exif) > 0 {
		m["exif"] = photo.exif
	}
	if len(photo.iptc) > 0 {
		m["iptc"] = photo.iptc
	}
	if photo.orientation >= 5 && photo.orientation <= 8 {
		m["width"], m["height"] = cfg.Height, cfg.Width
	}
	if cfg.Width > 2048 && cfg.Width == cfg.Height*2 {
		sizes := []int{}
		for _, size := range []int{8192, 4096, 2048} {
			if size >= cfg.Width {
				continue
			}
			if _, err := s.fs(r).Stat(path.Join(path.Dir(name), fmt.Sprintf("_files_%d_%s", size, path.Base(name)))); err == nil {
				sizes = append(sizes, size)
			}
		}
		if len(sizes) > 0 {
			m["panorama_resized"] = sizes
		}
	}
	if cacheEnabled {
		if b, err := json.Marshal(m); err == nil {
			_ = s.cacheStore.write(cache, b)
		}
	}
	return m
}

// DecodeConfig provides dimensions, but a decoded color model does not always
// preserve stored sample precision (for example 1-bit PNG expands to Gray8).
// Report only characteristics we can establish from the supported header;
// unknown formats must not inherit fictitious 8-bit, three-channel metadata.
func nativeImageCharacteristics(f *os.File, format string, cfg image.Config) (bits, channels int) {
	switch format {
	case "png":
		var header [26]byte
		if _, err := f.ReadAt(header[:], 0); err != nil ||
			!bytes.Equal(header[:8], []byte("\x89PNG\r\n\x1a\n")) ||
			binary.BigEndian.Uint32(header[8:12]) != 13 || string(header[12:16]) != "IHDR" {
			return 0, 0
		}
		bits = int(header[24])
		switch header[25] {
		case 0: // grayscale
			channels = 1
		case 2: // RGB
			channels = 3
		case 4: // grayscale and alpha
			channels = 2
		case 6: // RGB and alpha
			channels = 4
		}
		// Indexed PNG's sample depth is known, but its palette index should
		// not be represented as either one color channel or assumed RGB.
		return bits, channels
	case "jpeg":
		// The native JPEG decoder accepts eight-bit samples, and identifies
		// grayscale, YCbCr and CMYK in DecodeConfig without decoding pixels.
		switch cfg.ColorModel {
		case color.GrayModel:
			return 8, 1
		case color.YCbCrModel:
			return 8, 3
		case color.CMYKModel:
			return 8, 4
		}
	}
	return 0, 0
}

func rasterCoder(ext string) string {
	if isJPEGFilenameAlias(ext) {
		return "jpeg"
	}
	return map[string]string{"jpg": "jpeg", "jpeg": "jpeg", "png": "png", "gif": "gif", "webp": "webp", "bmp": "bmp", "tif": "tiff", "tiff": "tiff", "heic": "heic", "heif": "heic", "avif": "avif", "psd": "psd", "dng": "dng", "ico": "ico", "jp2": "jp2"}[ext]
}

// The caller holds a media lease and has reopened the checked source.
func (s *Server) identifyDimensions(r *http.Request, f *os.File, name string) (int, int, int, error) {
	coder := rasterCoder(strings.TrimPrefix(strings.ToLower(path.Ext(name)), "."))
	if coder == "" {
		return 0, 0, 0, errors.New("unsupported format")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp(s.stateDir, "identify-*")
	if err != nil {
		return 0, 0, 0, err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "input")
	out, err := os.OpenFile(in, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 0, 0, 0, err
	}
	f.Seek(0, io.SeekStart)
	n, err := io.Copy(out, io.LimitReader(contextFileReader{ctx, f}, 128<<20+1))
	out.Close()
	if err != nil || n > 128<<20 {
		return 0, 0, 0, errors.New("image metadata input limit")
	}
	cmd := exec.CommandContext(ctx, "identify", "-limit", "memory", "128MiB", "-limit", "map", "128MiB", "-limit", "disk", "256MiB", "-limit", "time", "8", "-ping", "-format", "%w %h %z", coder+":"+in+"[0]")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MAGICK_TEMPORARY_PATH="+dir, "OMP_NUM_THREADS=1")
	var stdout, stderr cappedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		return 0, 0, 0, err
	}
	var w, h, bits int
	if _, err = fmt.Sscanf(stdout.String(), "%d %d %d", &w, &h, &bits); err != nil || w <= 0 || h <= 0 {
		return 0, 0, 0, errors.New("invalid image dimensions")
	}
	return w, h, bits, nil
}

type photoMetadata struct {
	orientation int
	exif        map[string]any
	iptc        map[string]any
}

func readPhotoMetadata(f *os.File, ext string) photoMetadata {
	md := photoMetadata{orientation: 1, exif: map[string]any{}, iptc: map[string]any{}}
	if ext == "tif" || ext == "tiff" || ext == "dng" {
		b := make([]byte, 1<<20)
		n, _ := f.ReadAt(b, 0)
		parseTIFF(b[:n], &md)
		return md
	}
	if ext != "jpg" && ext != "jpeg" && !isJPEGFilenameAlias(ext) {
		return md
	}
	var pos int64 = 2
	sig := make([]byte, 2)
	if _, err := f.ReadAt(sig, 0); err != nil || sig[0] != 0xff || sig[1] != 0xd8 {
		return md
	}
	for i := 0; i < 512 && pos < 16<<20; i++ {
		h := make([]byte, 4)
		if _, err := f.ReadAt(h, pos); err != nil || h[0] != 0xff {
			break
		}
		if h[1] == 0xda || h[1] == 0xd9 {
			break
		}
		length := int(binary.BigEndian.Uint16(h[2:]))
		if length < 2 {
			break
		}
		if h[1] == 0xe1 || h[1] == 0xed {
			b := make([]byte, length-2)
			if _, err := f.ReadAt(b, pos+4); err == nil {
				if h[1] == 0xe1 && bytes.HasPrefix(b, []byte("Exif\x00\x00")) {
					parseTIFF(b[6:], &md)
				}
				if h[1] == 0xed {
					parseIPTC(b, &md)
				}
			}
		}
		pos += int64(length) + 2
	}
	return md
}

func parseTIFF(b []byte, md *photoMetadata) {
	if len(b) < 8 {
		return
	}
	var order binary.ByteOrder
	if string(b[:2]) == "II" {
		order = binary.LittleEndian
	} else if string(b[:2]) == "MM" {
		order = binary.BigEndian
	} else {
		return
	}
	if order.Uint16(b[2:4]) != 42 {
		return
	}
	var gps = map[uint16][]float64{}
	var refs = map[uint16]string{}
	visited := map[uint32]bool{}
	var ifd func(uint32, bool, int)
	ifd = func(off uint32, isGPS bool, depth int) {
		if depth > 4 || visited[off] || uint64(off)+2 > uint64(len(b)) {
			return
		}
		visited[off] = true
		n := int(order.Uint16(b[off : off+2]))
		if n > 1024 {
			return
		}
		for i := 0; i < n; i++ {
			start := uint64(off) + 2 + uint64(i)*12
			if start+12 > uint64(len(b)) {
				break
			}
			e := b[start : start+12]
			tag, typ, count := order.Uint16(e[:2]), order.Uint16(e[2:4]), order.Uint32(e[4:8])
			unit := map[uint16]uint64{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8}[typ]
			size := unit * uint64(count)
			if unit == 0 || count > 10000 || size > 65536 {
				continue
			}
			data := e[8:12]
			if size > 4 {
				o := uint64(order.Uint32(e[8:12]))
				if o+size > uint64(len(b)) {
					continue
				}
				data = b[o : o+size]
			} else {
				data = data[:size]
			}
			value := func() float64 {
				if len(data) == 0 {
					return 0
				}
				switch typ {
				case 3:
					if len(data) >= 2 {
						return float64(order.Uint16(data))
					}
				case 4:
					if len(data) >= 4 {
						return float64(order.Uint32(data))
					}
				case 5:
					if len(data) >= 8 && order.Uint32(data[4:]) != 0 {
						return float64(order.Uint32(data)) / float64(order.Uint32(data[4:]))
					}
				}
				return float64(data[0])
			}
			text := strings.TrimSpace(strings.TrimRight(string(data), "\x00"))
			if isGPS {
				if tag == 1 || tag == 3 {
					refs[tag] = text
				}
				if (tag == 2 || tag == 4) && typ == 5 && count >= 3 {
					v := []float64{}
					for j := 0; j < 3; j++ {
						x := data[j*8:]
						den := order.Uint32(x[4:])
						if den == 0 {
							break
						}
						v = append(v, float64(order.Uint32(x))/float64(den))
					}
					gps[tag] = v
				}
				continue
			}
			switch tag {
			case 0x8769, 0x8825:
				if len(data) >= 4 {
					ifd(order.Uint32(data), tag == 0x8825, depth+1)
				}
			case 0x0112:
				o := int(value())
				if o >= 1 && o <= 8 {
					md.orientation = o
					md.exif["Orientation"] = o
				}
			case 0x0110:
				if text != "" {
					md.exif["Model"] = text
				}
			case 0x9003:
				if text != "" {
					md.exif["DateTimeOriginal"] = text
				}
			case 0x8827:
				md.exif["ISOSpeedRatings"] = value()
			case 0x829d:
				md.exif["ApertureFNumber"] = fmt.Sprintf("f/%.1f", value())
			case 0x920a:
				md.exif["FocalLength"] = fmt.Sprintf("%.1f mm", value())
			case 0x829a:
				if typ == 5 && len(data) >= 8 {
					md.exif["ExposureTime"] = fmt.Sprintf("%d/%d", order.Uint32(data), order.Uint32(data[4:]))
				}
			}
		}
	}
	ifd(order.Uint32(b[4:8]), false, 0)
	if len(gps[2]) == 3 && len(gps[4]) == 3 {
		coords := []float64{}
		for _, tag := range []uint16{2, 4} {
			v := gps[tag]
			n := v[0] + v[1]/60 + v[2]/3600
			if refs[tag-1] == "S" || refs[tag-1] == "W" {
				n = -n
			}
			coords = append(coords, n)
		}
		md.exif["gps"] = coords
	}
}

func parseIPTC(b []byte, md *photoMetadata) {
	tags := map[byte]string{5: "title", 105: "headline", 120: "description", 80: "creator", 110: "credit", 116: "copyright", 25: "keywords", 90: "city", 92: "sub-location", 95: "province-state"}
	values := map[string][]string{}
	for i := 0; i+5 <= len(b); i++ {
		if b[i] != 0x1c || b[i+1] != 2 {
			continue
		}
		n := int(binary.BigEndian.Uint16(b[i+3 : i+5]))
		if n > 32767 || i+5+n > len(b) {
			continue
		}
		if key := tags[b[i+2]]; key != "" {
			v := strings.TrimSpace(strings.ToValidUTF8(string(b[i+5:i+5+n]), "�"))
			r := []rune(v)
			if len(r) > 1000 {
				v = string(r[:1000])
			}
			if v != "" {
				values[key] = append(values[key], v)
			}
		}
		i += 4 + n
	}
	for key, v := range values {
		if len(v) == 1 {
			md.iptc[key] = v[0]
		} else {
			md.iptc[key] = v
		}
	}
}

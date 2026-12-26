package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const videoPreviewWidth = 384

// Force a local demuxer for both tools. Neither the source filename nor any
// user-supplied URL is passed to the subprocess.
var videoFormats = map[string]string{
	"mp4": "mov", "m4v": "mov", "m4p": "mov", "mov": "mov",
	"webm": "matroska", "mkv": "matroska", "avi": "avi",
	"ogv": "ogg", "ogg": "ogg", "wmv": "asf", "mpg": "mpeg", "mpeg": "mpeg",
	"ts": "mpegts", "m2ts": "mpegts",
}

type videoScene struct {
	at, length float64
	keyframe   bool
}

type videoSource struct {
	file                       *os.File
	input, format, ffmpeg, dir string
}

func (v videoSource) run(ctx context.Context, app string, output io.Writer, args ...string) error {
	if _, err := v.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, app, args...)
	cmd.Dir, cmd.Stdin, cmd.Stdout = v.dir, v.file, output
	cmd.Env = append(os.Environ(), "OMP_NUM_THREADS=1")
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("Media preview timed out")
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("Preview tool is not installed: %w", exec.ErrNotFound)
		}
		return errors.New("Media decoder could not generate a preview")
	}
	return nil
}

type videoInfo struct {
	duration float64
	bt709    bool
}

// ffprobe is optional. Use stream timing rather than a longer audio track.
func (v videoSource) probe(ctx context.Context) (videoInfo, error) {
	probe := filepath.Join(filepath.Dir(v.ffmpeg), "ffprobe")
	budget := 5 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/4)
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var out cappedBuffer
	err := v.run(ctx, probe, &out, "-v", "error", "-protocol_whitelist", "file,pipe",
		"-f", v.format, "-select_streams", "V:0", "-show_entries", "stream=duration,color_space:stream_tags=duration:format=duration",
		"-of", "json", "-i", v.input)
	type timing struct{ Duration string }
	var result struct {
		Streams []struct {
			Duration   string
			ColorSpace string `json:"color_space"`
			Tags       timing
		}
		Format timing
	}
	if err != nil || json.Unmarshal(out.Bytes(), &result) != nil {
		return videoInfo{}, nil
	}
	if len(result.Streams) == 0 {
		return videoInfo{}, errors.New("No playable video stream")
	}
	stream := result.Streams[0]
	info := videoInfo{bt709: stream.ColorSpace == "bt709"}
	for _, value := range []string{stream.Duration, result.Format.Duration} {
		if d, err := strconv.ParseFloat(value, 64); err == nil && d > 0 && !math.IsInf(d, 0) {
			info.duration = d
			break
		}
	}
	// Matroska may report the container duration for every stream. Its
	// per-track DURATION tag still identifies the end of the video.
	if tag := strings.Split(stream.Tags.Duration, ":"); v.format == "matroska" && len(tag) == 3 {
		d, err := time.ParseDuration(tag[0] + "h" + tag[1] + "m" + tag[2] + "s")
		if err == nil && d > 0 && (info.duration == 0 || d.Seconds() < info.duration) {
			info.duration = d.Seconds()
		}
	}
	return info, nil
}

func (v videoSource) encode(ctx context.Context, scene videoScene, out string, stream *videoStream, args ...string) ([]byte, error) {
	at := scene.at
	// Seek before decoding. A seekable descriptor also handles large MP4s whose
	// index is at the end of the file. /dev/fd on macOS shares the file offset.
	options := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "file,pipe",
		"-abort_on", "empty_output", "-f", v.format, "-threads", "2", "-filter_threads", "1"}
	// A short transport stream may have no random-access point after its
	// initial timestamp. Decode a bounded lead-in for these sources only.
	seekAfterInput := v.format == "mpegts" && at <= 5
	pos := strconv.FormatFloat(at, 'f', 3, 64)
	if at > 0 && !seekAfterInput {
		options = append(options, "-ss", pos)
	}
	if scene.keyframe {
		options = append(options, "-noaccurate_seek")
	}
	options = append(options, "-i", v.input)
	if at > 0 && seekAfterInput {
		options = append(options, "-ss", pos)
	}
	options = append(options, "-map", "0:V:0", "-an", "-sn", "-dn",
		"-map_metadata", "-1", "-map_chapters", "-1", "-threads", "1")
	options = append(options, args...)
	if stream != nil {
		// Leave the poster in place until the browser decodes the first
		// fragment. A finished fragmented MP4 can also be served with Range.
		options = append(options, "-tune", "zerolatency", "-g", "12", "-f", "mp4",
			"-movflags", "+empty_moov+frag_keyframe+default_base_moof",
			"-frag_duration", "500000", "-flush_packets", "1", "pipe:1")
		if err := v.run(ctx, v.ffmpeg, stream, options...); err != nil {
			return nil, err
		}
		if len(stream.data) == 0 {
			return nil, errors.New("Media preview is empty")
		}
		return stream.data, nil
	}
	options = append(options, "-y", out)
	if err := v.run(ctx, v.ffmpeg, nil, options...); err != nil {
		return nil, err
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

// JPEG has square pixels. Crop neither anamorphic film nor rotated phone video:
// use the display aspect ratio, rounding to even dimensions for YUV 4:2:0.
func videoScale(width int, clip bool) string {
	unit := 1
	if clip {
		unit = 2
	}
	return fmt.Sprintf("scale='max(1,round(%[1]d*min(1,dar)))*%[2]d':'max(1,round(%[1]d*min(1,1/dar)))*%[2]d',setsar=1", width/unit, unit)
}

// A small corner logo on a black title card shouldn't count as a scene.
// Sample the interior. Reward pixels away from both black and white, with
// diminishing returns so a few bright pixels don't mask a mostly dark frame.
func videoFrameScore(data []byte) (int, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 1024 || cfg.Height > 1024 {
		return 0, errors.New("Invalid video poster")
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, errors.New("Invalid video poster")
	}
	score := 0
	for y := 1; y <= 12; y++ {
		for x := 1; x <= 16; x++ {
			r, g, b, _ := img.At(cfg.Width*x/17, cfg.Height*y/13).RGBA()
			score += int(min(64, max(r, g, b)>>8, 255-(min(r, g, b)>>8)))
		}
	}
	return score / (12 * 16), nil
}

func (v videoSource) poster(ctx context.Context, width, quality int) ([]byte, videoScene, error) {
	info, err := v.probe(ctx)
	if err != nil {
		return nil, videoScene{}, err
	}
	positions := []videoScene{{at: 5}, {at: 1}, {at: 0.1}, {}}
	duration := info.duration
	if duration > 0 {
		positions = nil
		// On a long indexed file a nearby keyframe can save seconds of 4K
		// decoding. If it's a title card, still try the exact scene.
		if duration >= 30 && (v.format == "mov" || v.format == "matroska") {
			positions = append(positions, videoScene{at: duration * 0.28, keyframe: true})
		}
		for _, fraction := range []float64{0.28, 0.55, 0.78, 0.92, 0} {
			positions = append(positions, videoScene{at: duration * fraction})
		}
	}
	// Keep scoring bounded even if the administrator allows 8K thumbnails.
	frame := func(scene videoScene, size int) ([]byte, error) {
		scale := "setpts=PTS-STARTPTS," + videoScale(size, false)
		if info.bt709 {
			// JPEG readers assume a BT.601 matrix. Convert after resizing,
			// otherwise HD video can look different from its poster.
			scale += ",format=rgb24,scale=iw:ih:out_color_matrix=bt601:out_range=full,format=yuvj420p"
		}
		return v.encode(ctx, scene, filepath.Join(v.dir, "poster.jpg"), nil, "-frames:v", "1",
			"-vf", scale, "-q:v", strconv.Itoa(2+(100-quality)/5))
	}
	var best []byte
	var selected videoScene
	var lastErr error
	bestScore := -1
	for _, scene := range positions {
		data, err := frame(scene, min(width, 1024))
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, exec.ErrNotFound) {
				return nil, videoScene{}, err
			}
			lastErr = err
			continue
		}
		score, err := videoFrameScore(data)
		if err != nil {
			lastErr = err
			continue
		}
		if score > bestScore {
			best, selected, bestScore = data, scene, score
		}
		if score >= 24 {
			break
		}
	}
	if best == nil {
		return nil, videoScene{}, lastErr
	}
	selected.length = min(20, max(0, duration-selected.at))
	if width > 1024 {
		data, err := frame(selected, width)
		return data, selected, err
	}
	return best, selected, nil
}

// Retain only timestamps, indexed by source version. A cold start or eviction
// simply repeats the search. No second set of files to manage on disk.
func (m *mediaCacheStore) videoScene(key string) (videoScene, bool) {
	if key == "" {
		return videoScene{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	scene, ok := m.videoScenes[key]
	return scene, ok
}

func (m *mediaCacheStore) rememberVideoScene(key string, scene videoScene) {
	if key == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.videoScenes == nil || len(m.videoScenes) >= 1024 {
		m.videoScenes = make(map[string]videoScene)
	}
	m.videoScenes[key] = scene
}

func (s *Server) videoPreview(ctx context.Context, r *http.Request, dir, ext string, f *os.File, opts thumbnailOptions) ([]byte, error) {
	clip := opts.kind == "video_preview"
	v := videoSource{file: f, input: "/dev/fd/0", dir: dir, format: videoFormats[ext], ffmpeg: s.strOpt(r, "ffmpeg_path")}
	if v.format == "" {
		return nil, errors.New("Unsupported video container; remote URL thumbnails are disabled")
	}
	if v.ffmpeg == "" {
		v.ffmpeg = "ffmpeg"
	} else if strings.ContainsRune(v.ffmpeg, filepath.Separator) && !filepath.IsAbs(v.ffmpeg) {
		absolute, err := filepath.Abs(v.ffmpeg)
		if err != nil {
			return nil, err
		}
		v.ffmpeg = absolute
	}
	if _, err := os.Stat("/dev/fd"); err != nil {
		// On platforms without a descriptor filesystem retain the bounded private copy.
		snapshot, err := s.snapshotImage(r.WithContext(ctx), f)
		if err != nil {
			return nil, err
		}
		defer os.Remove(snapshot.Name())
		defer snapshot.Close()
		v.file, v.input = snapshot, snapshot.Name()
	}
	scene, found := s.cacheStore.videoScene(opts.sceneKey)
	if !clip || !found {
		poster, best, err := v.poster(ctx, opts.width, opts.quality)
		if err != nil {
			return nil, err
		}
		scene = best
		s.cacheStore.rememberVideoScene(opts.sceneKey, scene)
		if !clip {
			return poster, nil
		}
	}
	// Match the selected scene. Use an independent, bounded, silent MP4;
	// hovering must not buffer the original or play its audio.
	scale := "setpts=PTS-STARTPTS,fps=12:round=up," + videoScale(opts.width, true)
	args := []string{"-t", "20", "-frames:v", "240", "-vf", scale,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "27", "-pix_fmt", "yuv420p",
		"-maxrate", "450k", "-bufsize", "900k"}
	if opts.stream == nil {
		args = append(args, "-movflags", "+faststart")
	}
	return v.encode(ctx, scene, filepath.Join(dir, "preview.mp4"), opts.stream, args...)
}

// FFmpeg appends to a bounded buffer for the cache. Publish immutable prefixes,
// coalescing notifications so that a slow client can never stall the encoder.
type videoStream struct {
	data  []byte
	ready chan []byte
}

// Only the hover player opts in. WebKit probes two bytes first, and all
// bounded ranges, seeks and validators require normal HTTP file handling.
func progressiveVideoRequest(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("Range") == "bytes=0-" &&
		r.Header.Get("If-Range") == "" && r.Header.Get("If-None-Match") == "" &&
		r.Header.Get("If-Match") == "" && r.Header.Get("If-Modified-Since") == "" &&
		r.Header.Get("If-Unmodified-Since") == "" && r.URL.Query().Get("stream") == "1"
}

func setVideoStreamHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
}

func (s *videoStream) Write(p []byte) (int, error) {
	if len(s.data)+len(p) > 4<<20 {
		return 0, errors.New("Generated preview exceeds size limit")
	}
	s.data = append(s.data, p...)
	if len(s.data) >= 1024 {
		select {
		case s.ready <- s.data:
		default:
		}
	}
	return len(p), nil
}

func streamVideoPreview(w http.ResponseWriter, r *http.Request, release func(), generate func(*http.Request, *videoStream) ([]byte, error)) {
	ctx, cancel := context.WithCancel(r.Context())
	stream := &videoStream{ready: make(chan []byte, 1)}
	done := make(chan struct{})
	var data []byte
	var err error
	go func() {
		defer close(done)
		defer release()
		data, err = generate(r.WithContext(ctx), stream)
	}()
	defer func() {
		cancel()
		<-done
	}()
	controller := http.NewResponseController(w)
	sent := 0
	for {
		var prefix []byte
		finished := false
		select {
		case <-ctx.Done():
			return
		case prefix = <-stream.ready:
		case <-done:
			if err != nil {
				if sent == 0 {
					previewError(w, err)
				}
				return
			}
			prefix, finished = data, true
		}
		if sent == 0 {
			setVideoStreamHeaders(w)
		}
		if _, writeErr := w.Write(prefix[sent:]); writeErr != nil || finished {
			return
		}
		sent = len(prefix)
		if flushErr := controller.Flush(); flushErr != nil && !errors.Is(flushErr, http.ErrNotSupported) {
			return
		}
	}
}

package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	testVideoFile    = "/api/file?file=scene.mp4"
	testVideoPoster  = testVideoFile + "&video_thumb=1&resize=320"
	testVideoPreview = testVideoFile + "&video_preview=1"
	testVideoYellow  = "color=c=yellow:s=160x90:r=5"
)

// MPEG-4 video and a silent AAC track on the longer clips make returning
// the original instead of a preview detectable.
func makeVideoPreviewFixture(t *testing.T, root, source string, seconds float64) string {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", source}
	if seconds >= 1 {
		args = append(args, "-f", "lavfi", "-i", "anullsrc=r=8000:cl=mono", "-c:a", "aac")
	}
	args = append(args, "-t", strconv.FormatFloat(seconds, 'f', -1, 64), "-threads", "1", "-c:v", "mpeg4", "-q:v", "5", filepath.Join(root, "scene.mp4"))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("create video: %v: %s", err, output)
	}
	return ffmpeg
}

func checkYellowVideoPoster(t *testing.T, f *coreFixture, target, oldTag string) {
	t.Helper()
	headers := map[string]string{}
	if oldTag != "" {
		headers["If-None-Match"] = oldTag
	}
	status, data, h := f.request("GET", target, nil, headers)
	tag := h.Get("ETag")
	if status != 200 || h.Get("Content-Type") != "image/jpeg" || (oldTag != "" && (tag == "" || tag == oldTag)) {
		t.Fatalf("%s: stale or invalid poster: HTTP %d, headers %v", target, status, h)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	w, height := img.Bounds().Dx(), img.Bounds().Dy()
	r, g, _, _ := img.At(w/2, height/2).RGBA()
	if r < 0x8000 || g < 0x8000 || w != 320 || height != 180 {
		t.Errorf("%s: expected a yellow 16:9 frame, got %dx%d red=%d green=%d", target, w, height, r, g)
	}
}

func checkSilentVideoPreview(t *testing.T, body []byte, maxSeconds float64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	// Fragmented MP4 needs a seekable input for the full duration.
	file := filepath.Join(t.TempDir(), "preview.mp4")
	if err := os.WriteFile(file, body, 0600); err != nil {
		t.Fatal(err)
	}
	probe := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "stream=codec_name:format=format_name,duration", "-of", "json", file)
	output, err := probe.Output()
	if err != nil {
		t.Fatalf("probe preview: %v", err)
	}
	var media struct {
		Streams []struct {
			Codec string `json:"codec_name"`
		}
		Format struct {
			Name     string  `json:"format_name"`
			Duration float64 `json:"duration,string"`
		}
	}
	if err := json.Unmarshal(output, &media); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(media.Format.Name, "mp4") || media.Format.Duration <= 0 || media.Format.Duration > maxSeconds ||
		len(media.Streams) != 1 || media.Streams[0].Codec != "h264" {
		t.Fatalf("expected a silent H.264 preview up to %g seconds: %s", maxSeconds, output)
	}
}

func TestVideoPreviewPosterSkipsBlackIntro(t *testing.T) {
	cfg := coreConfig(t)
	// The first candidate is still black. 180x144 with non-square pixels
	// should produce the same 16:9 poster as our square-pixel fixtures.
	makeVideoPreviewFixture(t, cfg.Root, "color=c=yellow:s=180x144:r=5,setsar=64/45,fade=t=in:st=2:d=0.2", 6)
	f := newCoreFixture(t, cfg)
	st, err := f.app.root.Stat("scene.mp4")
	if err != nil {
		t.Fatal(err)
	}
	// Seed both a legacy validator and an actual first-frame cache entry.
	old := mediaETag(f.app.root.Name(), "scene.mp4", st, "video_thumb/320/85/0/false/true")
	if old == "" {
		t.Skip("platform has no reusable file version metadata")
	}
	var black bytes.Buffer
	if err := jpeg.Encode(&black, image.NewGray(image.Rect(0, 0, 320, 180)), nil); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(f.app.cacheDir, "images", strings.Trim(old, `"`)+".jpg")
	if err := f.app.cacheStore.write(name, black.Bytes()); err != nil {
		t.Fatal(err)
	}
	checkYellowVideoPoster(t, f, testVideoPoster, old)
	checkYellowVideoPoster(t, f, "/api/preview", old)
}

func TestVideoPreviewHTTP(t *testing.T) {
	cfg := coreConfig(t)
	makeVideoPreviewFixture(t, cfg.Root, testVideoYellow+",fade=t=in:st=2:d=0.2", 32) // More than 20 seconds remain after the chosen frame.
	f := newCoreFixture(t, cfg)
	status, original, h := f.request("GET", testVideoFile, nil, nil)
	originalTag := h.Get("ETag")
	if status != 200 || originalTag == "" {
		t.Fatalf("original: HTTP %d, headers %v", status, h)
	}
	status, preview, h := f.request("GET", testVideoPreview, nil, map[string]string{"If-None-Match": originalTag})
	tag := h.Get("ETag")
	if status != 200 || h.Get("Content-Type") != "video/mp4" || len(preview) < 32 || bytes.Equal(preview, original) ||
		!strings.HasPrefix(tag, `"`) || tag == originalTag || !strings.Contains(h.Get("Cache-Control"), "private") {
		t.Fatalf("preview: HTTP %d, %d bytes, headers %v", status, len(preview), h)
	}
	checkSilentVideoPreview(t, preview, 20)
	// All following reads must work from the existing cache even if the
	// encoder becomes unavailable, including a seek in the middle of the file.
	f.app.mu.Lock()
	f.app.cfg.Options["ffmpeg_path"] = filepath.Join(cfg.StateDir, "missing-ffmpeg")
	f.app.mu.Unlock()
	status, body, h := f.request("GET", testVideoPreview, nil, map[string]string{"If-None-Match": tag})
	if status != http.StatusNotModified || len(body) != 0 || h.Get("ETag") != tag {
		t.Fatalf("conditional preview: HTTP %d, headers %v", status, h)
	}
	status, body, h = f.request("HEAD", testVideoPreview, nil, nil)
	if status != 200 || len(body) != 0 || h.Get("Content-Length") != strconv.Itoa(len(preview)) || h.Get("ETag") != tag {
		t.Fatalf("preview HEAD: HTTP %d, headers %v", status, h)
	}
	mid := len(preview) / 2
	window := fmt.Sprintf("%d-%d", mid, mid+15)
	status, body, h = f.request("GET", testVideoPreview, nil, map[string]string{"Range": "bytes=" + window, "If-Range": tag})
	if status != 206 || !bytes.Equal(body, preview[mid:mid+16]) || h.Get("Content-Range") != fmt.Sprintf("bytes %s/%d", window, len(preview)) || h.Get("ETag") != tag {
		t.Fatalf("preview seek: HTTP %d, headers %v", status, h)
	}
	status, body, _ = f.request("GET", testVideoPreview, nil, map[string]string{"Range": "bytes=" + window, "If-Range": originalTag})
	if status != 200 || !bytes.Equal(body, preview) {
		t.Fatal("an original-file validator must not resume a partial preview")
	}
	status, body, h = f.request("GET", testVideoFile, nil, map[string]string{"If-None-Match": tag})
	if status != 200 || !bytes.Equal(body, original) || h.Get("ETag") != originalTag {
		t.Fatal("preview replaced the original or shared its validator")
	}
	status, body, h = f.request("GET", "/api/download?file=scene.mp4&video_preview=1", nil, nil)
	if status != 200 || !bytes.Equal(body, original) || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
		t.Fatal("a preview flag must not change the downloaded file")
	}
	f.app.mu.Lock()
	f.app.cfg.Options["allow_file"] = false
	f.app.mu.Unlock()
	status, _, _ = f.request("GET", testVideoPreview, nil, map[string]string{"If-None-Match": tag})
	if status != http.StatusForbidden {
		t.Fatalf("cached preview after read permission changed: HTTP %d", status)
	}
}

func TestVideoPreviewProgressive(t *testing.T) {
	cfg := coreConfig(t)
	ffmpeg := makeVideoPreviewFixture(t, cfg.Root, testVideoYellow+",fade=t=in:st=11:d=0.2", 48)
	// Count decoder runs without depending on a particular FFmpeg log format.
	dir := t.TempDir()
	tool := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho x >> \"$CALLS\"\nexec \"$TEST_FFMPEG\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	probe, _ := exec.LookPath("ffprobe")
	if err := os.Symlink(probe, filepath.Join(dir, "ffprobe")); err != nil {
		t.Skip(err)
	}
	t.Setenv("TEST_FFMPEG", ffmpeg)
	t.Setenv("CALLS", filepath.Join(dir, "calls"))
	cfg.Options["ffmpeg_path"] = tool
	f := newCoreFixture(t, cfg)
	checkYellowVideoPoster(t, f, testVideoPoster, "")
	status, _, h := f.request("HEAD", testVideoPoster, nil, nil)
	if status != 200 || h.Get("X-Gallery-Preview-Seconds") != "20.000" {
		t.Fatalf("missing length hint for growing MP4: HTTP %d, headers %v", status, h)
	}
	const target = testVideoPreview + "&stream=1"
	status, clip, h := f.request("GET", target, nil, map[string]string{"Range": "bytes=0-"})
	if status != 200 || h.Get("Content-Type") != "video/mp4" || !strings.Contains(h.Get("Cache-Control"), "no-store") ||
		h.Get("ETag") != "" || bytes.Count(clip, []byte("moof")) < 2 {
		t.Fatalf("first hover: HTTP %d, headers %v, bytes %d", status, h, len(clip))
	}
	checkSilentVideoPreview(t, clip, 20)
	status, body, h := f.request("GET", target, nil, map[string]string{"Range": "bytes=0-"})
	if status != 200 || !bytes.Equal(body, clip) || h.Get("Content-Range") != "" || h.Get("Accept-Ranges") != "" ||
		h.Get("Content-Length") != strconv.Itoa(len(clip)) || !strings.Contains(h.Get("Cache-Control"), "no-store") {
		t.Fatalf("warm hover must still start progressively: HTTP %d, headers %v", status, h)
	}
	status, body, h = f.request("GET", target, nil, map[string]string{"Range": "bytes=0-1"})
	if status != 206 || !bytes.Equal(body, clip[:2]) || h.Get("ETag") == "" {
		t.Fatal("a bounded probe must use the finished MP4")
	}
	status, body, _ = f.request("GET", target, nil, map[string]string{"Range": "bytes=0-", "If-Range": h.Get("ETag")})
	if status != 206 || !bytes.Equal(body, clip) {
		t.Fatal("an explicit validator must keep normal range semantics")
	}
	status, body, _ = f.request("GET", testVideoPreview, nil, nil)
	if status != 200 || !bytes.Equal(body, clip) {
		t.Fatal("a warm request did not reuse the complete preview")
	}
	if calls, err := os.ReadFile(os.Getenv("CALLS")); err != nil || string(calls) != "x\nx\n" {
		t.Fatalf("expected one poster and one clip without a second scene search: %q, %v", calls, err)
	}
}

func TestVideoPreviewReplacedDuringDecode(t *testing.T) {
	// Fake the decoder so the replacement is deterministic. The open source
	// descriptor still refers to the old file after the rename.
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires a POSIX shell")
	}
	cfg := coreConfig(t)
	coreWrite(t, cfg.Root, "scene.mp4", "original")
	coreWrite(t, cfg.Root, "next.mp4", "replaced")
	dir := t.TempDir()
	gray := image.NewGray(image.Rect(0, 0, 32, 18))
	for i := range gray.Pix {
		gray.Pix[i] = 128
	}
	var poster bytes.Buffer
	if err := jpeg.Encode(&poster, gray, nil); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_POSTER", filepath.Join(dir, "old.jpg"))
	t.Setenv("TEST_VIDEO_ROOT", cfg.Root)
	if err := os.WriteFile(os.Getenv("TEST_POSTER"), poster.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\nset -e\nmv \"$TEST_VIDEO_ROOT/next.mp4\" \"$TEST_VIDEO_ROOT/scene.mp4\"\ncp \"$TEST_POSTER\" poster.jpg\n"
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cfg.Options["ffmpeg_path"] = tool
	f := newCoreFixture(t, cfg)
	status, _, h := f.request("GET", testVideoPoster, nil, nil)
	if status != http.StatusConflict || h.Get("ETag") != "" || f.app.cacheStore.stats().Files != 0 {
		t.Fatalf("replaced while decoding: HTTP %d, headers %v, cache %+v", status, h, f.app.cacheStore.stats())
	}
}

func TestVideoPreviewMatroskaTrackLength(t *testing.T) {
	cfg := coreConfig(t)
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// The container lasts 16 seconds but there are only 3 seconds of video.
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", testVideoYellow+":d=3", "-f", "lavfi", "-i", "anullsrc=r=8000:cl=mono",
		"-t", "16", "-c:v", "mpeg4", "-threads", "1", "-c:a", "aac", filepath.Join(cfg.Root, "short.mkv"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create Matroska fixture: %v: %s", err, output)
	}
	f := newCoreFixture(t, cfg)
	status, _, h := f.request("GET", "/api/file?file=short.mkv&video_thumb=1&resize=320", nil, nil)
	seconds, err := strconv.ParseFloat(h.Get("X-Gallery-Preview-Seconds"), 64)
	if status != 200 || err != nil || seconds < 1.9 || seconds > 2.5 {
		t.Fatalf("expected video track length, excluding the audio tail: HTTP %d, headers %v", status, h)
	}
}

func TestVideoPreviewStreamLifecycle(t *testing.T) {
	for _, cancelHover := range []bool{true, false} {
		t.Run(fmt.Sprint("cancel=", cancelHover), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				w := &blockedMediaResponse{ResponseRecorder: httptest.NewRecorder(), started: make(chan struct{}), resume: make(chan struct{})}
				released, done := make(chan struct{}), make(chan struct{})
				r := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
				go func() {
					defer close(done)
					streamVideoPreview(w, r, func() { close(released) }, func(req *http.Request, dst *videoStream) ([]byte, error) {
						_, _ = dst.Write(bytes.Repeat([]byte{'a'}, 2048))
						<-w.started // Client sees the first fragment before encoding ends.
						if cancelHover {
							<-req.Context().Done()
							return nil, req.Context().Err()
						}
						for range 100 {
							_, _ = dst.Write([]byte{'b'})
						}
						return dst.data, nil
					})
				}()
				<-w.started
				if cancelHover {
					cancel()
				}
				<-released // A blocked TCP write must not hold a media slot.
				close(w.resume)
				<-done
				if !cancelHover && (w.Body.Len() != 2148 || !bytes.Equal(w.Body.Bytes()[2048:], bytes.Repeat([]byte{'b'}, 100))) {
					t.Fatal("a slow client lost or repeated part of the stream")
				}
			})
		})
	}
}

func TestVideoPreviewUncachedShortClips(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		seconds      float64
	}{
		{"single-frame", testVideoYellow, 0.2},
		{"two-frames", "color=c=yellow:s=160x90:r=30,drawbox=t=fill:color=black:enable='eq(n,0)'", 2.0 / 30},
		{"black-intro", "color=c=yellow:s=160x90:r=25,fade=t=in:st=0.04:d=0.04", 0.4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := coreConfig(t)
			cfg.Options["image_resize_cache"] = false
			makeVideoPreviewFixture(t, cfg.Root, tc.source, tc.seconds)
			f := newCoreFixture(t, cfg)
			checkYellowVideoPoster(t, f, testVideoPoster, "")
			status, data, h := f.request("GET", testVideoPreview, nil, nil)
			if status != 200 || h.Get("Content-Type") != "video/mp4" || f.app.cacheStore.stats().Files != 0 {
				t.Fatalf("uncached preview: HTTP %d, headers %v, cache %+v", status, h, f.app.cacheStore.stats())
			}
			checkSilentVideoPreview(t, data, 0.5)
		})
	}
}

func TestVideoPreviewUncachedWithoutProbe(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["image_resize_cache"] = false
	ffmpeg := makeVideoPreviewFixture(t, cfg.Root, testVideoYellow+",fade=t=out:st=4:d=0.2", 6)
	f := newCoreFixture(t, cfg)
	status, first, h := f.request("GET", testVideoPreview, nil, nil)
	old := h.Get("ETag")
	if status != 200 || !strings.HasPrefix(old, `"`) {
		t.Fatalf("first preview: HTTP %d, headers %v", status, h)
	}
	// With no adjacent ffprobe the five-second sample lands in the black
	// outro. Falling back to an earlier frame changes the clip's start.
	standalone := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.Symlink(ffmpeg, standalone); err != nil {
		t.Skipf("cannot isolate ffmpeg: %v", err)
	}
	f.app.mu.Lock()
	f.app.cfg.Options["ffmpeg_path"] = standalone
	f.app.mu.Unlock()
	checkYellowVideoPoster(t, f, testVideoPoster, "")
	status, next, h := f.request("GET", testVideoPreview, nil, map[string]string{"Range": "bytes=8-31", "If-Range": old})
	if tag := h.Get("ETag"); status != 200 || tag == old || !strings.HasPrefix(tag, `"`) || bytes.Equal(next, first) {
		t.Fatalf("changed preview must restart with a new validator: HTTP %d, headers %v", status, h)
	}
	checkSilentVideoPreview(t, next, 6.1)
}

func TestVideoPreviewLimits(t *testing.T) {
	for _, tc := range []struct {
		key   string
		value any
		want  int
	}{
		{"load_images", false, 403},
		{"image_resize_enabled", false, 403},
		{"allow_file", false, 403},
		{"media_max_filesize", int64(1), 413},
	} {
		t.Run(tc.key, func(t *testing.T) {
			cfg := coreConfig(t)
			cfg.Options[tc.key] = tc.value
			// These checks must take place before trying to decode anything.
			coreWrite(t, cfg.Root, "scene.mp4", "placeholder")
			f := newCoreFixture(t, cfg)
			for _, target := range []string{testVideoPoster, testVideoPreview} {
				status, _, _ := f.request("GET", target, nil, nil)
				if status != tc.want {
					t.Errorf("%s: HTTP %d, want %d", target, status, tc.want)
				}
			}
		})
	}
}

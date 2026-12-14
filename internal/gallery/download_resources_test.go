package gallery

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func downloadTestResources(t *testing.T, dir string, concurrent int, budget int64, idle time.Duration) *downloadResources {
	t.Helper()
	b, err := newDownloadResourcesWithLimits(dir, downloadResourceLimits{concurrent: concurrent, bytes: budget, writeIdle: idle})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func downloadTestSnapshot(b *downloadResources) (int, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active, b.used
}

func assertDownloadsClean(t *testing.T, s *Server) {
	t.Helper()
	active, used := downloadTestSnapshot(s.downloads)
	files, err := filepath.Glob(filepath.Join(s.stateDir, "gallery-download-*.zip"))
	if err != nil || active != 0 || used != 0 || len(files) != 0 {
		t.Fatalf("download cleanup: active=%d bytes=%d files=%d error=%v", active, used, len(files), err)
	}
}

func TestZIPDownloadBudgetArithmeticAndStartupFiles(t *testing.T) {
	for _, tc := range []struct{ input, want int64 }{{1, 64 << 20}, {2 << 30, 4 << 30}, {math.MaxInt64, math.MaxInt64}, {0, 8 << 30}} {
		if got := downloadTemporaryBudget(tc.input); got != tc.want {
			t.Fatalf("budget(%d)=%d, want %d", tc.input, got, tc.want)
		}
	}
	dir := t.TempDir()
	stale := filepath.Join(dir, "gallery-download-stale.zip")
	if err := os.WriteFile(stale, bytes.Repeat([]byte{'x'}, 100), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other-cache"), bytes.Repeat([]byte{'x'}, 100), 0600); err != nil {
		t.Fatal(err)
	}
	b := downloadTestResources(t, dir, 1, 100, time.Second)
	if _, err := b.acquire(context.Background()); !errors.Is(err, errDownloadResourcesBusy) {
		t.Fatalf("unaccounted startup archive: %v", err)
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	l, err := b.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	l.cleanup(nil)
	if active, used := downloadTestSnapshot(b); active != 0 || used != 0 {
		t.Fatalf("removed startup archive remains charged: %d %d", active, used)
	}
}

func TestZIPDownloadCumulativeBudgetAndFailedCleanup(t *testing.T) {
	dir := t.TempDir()
	b := downloadTestResources(t, dir, 2, 100, time.Second)
	l1, err := b.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	l2, err := b.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.acquire(context.Background()); !errors.Is(err, errDownloadResourcesBusy) {
		t.Fatalf("slot budget: %v", err)
	}
	f1, err := os.CreateTemp(dir, "gallery-download-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	f2, err := os.CreateTemp(dir, "gallery-download-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	w1 := &downloadBudgetWriter{ctx: context.Background(), lease: l1, dst: f1}
	w2 := &downloadBudgetWriter{ctx: context.Background(), lease: l2, dst: f2}
	if _, err := w1.Write(bytes.Repeat([]byte{'x'}, 60)); err != nil {
		t.Fatal(err)
	}
	if _, err := w2.Write(bytes.Repeat([]byte{'x'}, 40)); err != nil {
		t.Fatal(err)
	}
	if n, err := w2.Write([]byte{'x'}); n != 0 || !errors.Is(err, errDownloadResourcesBusy) {
		t.Fatalf("aggregate budget exceeded: %d %v", n, err)
	}
	if info, err := f2.Stat(); err != nil || info.Size() != 40 {
		t.Fatalf("over-budget byte reached disk: %v %v", info, err)
	}
	b.remove = func(string) error { return os.ErrPermission }
	l1.cleanup(f1)
	if active, used := downloadTestSnapshot(b); active != 1 || used != 100 {
		t.Fatalf("failed cleanup released storage: %d %d", active, used)
	}
	b.remove = os.Remove
	l2.cleanup(f2)
	if active, used := downloadTestSnapshot(b); active != 0 || used != 60 {
		t.Fatalf("successful cleanup: %d %d", active, used)
	}
	if err := os.Remove(f1.Name()); err != nil {
		t.Fatal(err)
	}
	l3, err := b.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	l3.cleanup(nil)
	if _, used := downloadTestSnapshot(b); used != 0 {
		t.Fatalf("externally removed closed orphan charged: %d", used)
	}
}

type downloadPartialWriter struct{}

func (downloadPartialWriter) Write(p []byte) (int, error) { return min(len(p), 3), io.ErrShortWrite }

func TestZIPDownloadPartialWriteAccountingAndCancellation(t *testing.T) {
	b := downloadTestResources(t, t.TempDir(), 1, 100, time.Second)
	l, err := b.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &downloadBudgetWriter{ctx: ctx, lease: l, dst: downloadPartialWriter{}}
	if n, err := w.Write([]byte("12345678")); n != 3 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("partial write: %d %v", n, err)
	}
	if _, used := downloadTestSnapshot(b); used != 3 {
		t.Fatalf("charged unwritten bytes: %d", used)
	}
	cancel()
	if n, err := w.Write([]byte("more")); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write: %d %v", n, err)
	}
	l.cleanup(nil)
}

func TestZIPDownloadUnlinkedActiveFileRemainsCharged(t *testing.T) {
	dir := t.TempDir()
	b := downloadTestResources(t, dir, 2, 100, time.Second)
	first, err := b.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.CreateTemp(dir, "gallery-download-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	w := &downloadBudgetWriter{ctx: context.Background(), lease: first, dst: file}
	if _, err := w.Write(make([]byte, 60)); err != nil {
		t.Fatal(err)
	}
	// Unlinking does not reclaim an open file's storage on the supported Unix
	// hosts. Acquiring another request must not treat it as a removed orphan.
	if err := os.Remove(file.Name()); err != nil {
		t.Fatal(err)
	}
	second, err := b.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if second.reserve(41) {
		t.Fatal("active unlinked file released its 60-byte charge")
	}
	if _, used := downloadTestSnapshot(b); used != 60 {
		t.Fatalf("active unlinked file accounting=%d", used)
	}
	second.cleanup(nil)
	first.cleanup(file)
	if active, used := downloadTestSnapshot(b); active != 0 || used != 0 {
		t.Fatalf("closed unlinked output not released: active=%d bytes=%d", active, used)
	}
}

func downloadHTTPFixture(t *testing.T, budget int64, slots int, idle time.Duration) *coreFixture {
	t.Helper()
	c := coreConfig(t)
	c.Options["username"], c.Options["password"] = "download-admin", "download-admin-password"
	c.Users["reader"] = map[string]any{"password": "download-reader-password", "allow_download": true, "allow_mass_download": true}
	coreWrite(t, c.Root, "folder/data.txt", "generated ZIP content")
	f := newCoreFixture(t, c)
	f.app.downloads = downloadTestResources(t, c.StateDir, slots, budget, idle)
	return f
}

func downloadRequest(t *testing.T, ctx context.Context, method, target string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.SetBasicAuth("reader", "download-reader-password")
	return r
}

func TestZIPDownloadSlotCoversWaitingAndResponse(t *testing.T) {
	t.Run("response", func(t *testing.T) {
		f := downloadHTTPFixture(t, 1<<20, 1, time.Second)
		w := &stalledOperationResponse{header: http.Header{}, entered: make(chan struct{}), release: make(chan struct{})}
		done := make(chan struct{})
		go func() {
			defer close(done)
			f.app.ServeHTTP(w, downloadRequest(t, context.Background(), "GET", f.server.URL+"/api/download_dir_zip?dir=folder"))
		}()
		select {
		case <-w.entered:
		case <-time.After(3 * time.Second):
			close(w.release)
			t.Fatal("ZIP response did not start")
		}
		active, used := downloadTestSnapshot(f.app.downloads)
		second := httptest.NewRecorder()
		f.app.ServeHTTP(second, downloadRequest(t, context.Background(), "GET", f.server.URL+"/api/download_dir_zip?dir=folder"))
		unlocked := f.app.opMu.TryLock()
		if unlocked {
			f.app.opMu.Unlock()
		}
		close(w.release)
		<-done
		if active != 1 || used <= 0 || second.Code != 503 || second.Header().Get("Retry-After") != "1" || !unlocked {
			t.Fatalf("active=%d bytes=%d excess=%d unlocked=%t", active, used, second.Code, unlocked)
		}
		assertDownloadsClean(t, f.app)
	})
	t.Run("cancel waiting for operation lock", func(t *testing.T) {
		f := downloadHTTPFixture(t, 1<<20, 1, time.Second)
		f.app.opMu.Lock()
		defer f.app.opMu.Unlock()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		w := httptest.NewRecorder()
		done := make(chan struct{})
		r := downloadRequest(t, ctx, "GET", f.server.URL+"/api/download_dir_zip?dir=folder")
		go func() { defer close(done); f.app.ServeHTTP(w, r) }()
		deadline := time.Now().Add(2 * time.Second)
		for {
			active, _ := downloadTestSnapshot(f.app.downloads)
			if active == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("request did not acquire slot")
			}
			time.Sleep(time.Millisecond)
		}
		second := httptest.NewRecorder()
		f.app.ServeHTTP(second, downloadRequest(t, context.Background(), "GET", f.server.URL+"/api/download_dir_zip?dir=folder"))
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("canceled request kept waiting on operation lock")
		}
		if w.Code != 408 || second.Code != 503 {
			t.Fatalf("canceled=%d excess=%d", w.Code, second.Code)
		}
		assertDownloadsClean(t, f.app)
	})
}

func TestZIPDownloadBudgetFailureCleansPartialArchive(t *testing.T) {
	f := downloadHTTPFixture(t, 1024, 1, time.Second)
	payload := make([]byte, 32<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.cfg.Root, "folder/data.txt"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.app.ServeHTTP(w, downloadRequest(t, context.Background(), "GET", f.server.URL+"/api/download_dir_zip?dir=folder"))
	if w.Code != 503 || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("budget response=%d %s", w.Code, w.Body.String())
	}
	assertDownloadsClean(t, f.app)
	coreWrite(t, f.cfg.Root, "folder/data.txt", "small fixture")
	w = httptest.NewRecorder()
	f.app.ServeHTTP(w, downloadRequest(t, context.Background(), "GET", f.server.URL+"/api/download_dir_zip?dir=folder"))
	if w.Code != 200 {
		t.Fatalf("released budget unavailable: %d %s", w.Code, w.Body.String())
	}
	assertDownloadsClean(t, f.app)
}

func TestZIPDownloadRangeHEADAndConnectionReuse(t *testing.T) {
	f := downloadHTTPFixture(t, 1<<20, 2, 80*time.Millisecond)
	client := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	var full []byte
	for _, method := range []string{"GET", "HEAD", "GET"} {
		r := downloadRequest(t, context.Background(), method, f.server.URL+"/api/download_dir_zip?dir=folder")
		if full != nil && method == "GET" {
			r.Header.Set("Range", "bytes=0-15")
		}
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case full == nil:
			if response.StatusCode != 200 {
				t.Fatal(response.Status)
			}
			full = body
			z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
			if err != nil || len(z.File) != 2 {
				t.Fatalf("valid ZIP: entries=%v error=%v", z, err)
			}
		case method == "HEAD":
			if response.StatusCode != 200 || len(body) != 0 || response.ContentLength != int64(len(full)) {
				t.Fatalf("HEAD status=%d body=%d length=%d", response.StatusCode, len(body), response.ContentLength)
			}
		default:
			if response.StatusCode != 206 || !bytes.Equal(body, full[:16]) {
				t.Fatalf("Range status=%d body=%d", response.StatusCode, len(body))
			}
		}
	}
	time.Sleep(160 * time.Millisecond)
	reused := false
	r, _ := http.NewRequest("GET", f.server.URL+"/healthz", nil)
	r = r.WithContext(httptrace.WithClientTrace(r.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }}))
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || !reused {
		t.Fatalf("ZIP deadline leaked into keep-alive: reused=%t status=%d error=%v", reused, response.StatusCode, err)
	}
	assertDownloadsClean(t, f.app)
}

func TestZIPDownloadIdleClientReleasesOutput(t *testing.T) {
	f := downloadHTTPFixture(t, 16<<20, 1, 150*time.Millisecond)
	payload := make([]byte, 8<<20)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.cfg.Root, "folder/data.txt"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { defer close(finished); f.app.ServeHTTP(w, r) }))
	defer srv.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.(*net.TCPConn).SetReadBuffer(1024)
	conn.SetDeadline(time.Now().Add(4 * time.Second))
	r := downloadRequest(t, context.Background(), "GET", srv.URL+"/api/download_dir_zip?dir=folder")
	if err = r.Write(conn); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), r)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("idle ZIP output did not expire")
	}
	assertDownloadsClean(t, f.app)
}

func TestZIPDownloadHTTP2IdleStreamReleasesOutput(t *testing.T) {
	f := downloadHTTPFixture(t, 16<<20, 1, 150*time.Millisecond)
	payload := make([]byte, 8<<20)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.cfg.Root, "folder/data.txt"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/download_dir_zip" {
			defer close(finished)
		}
		f.app.ServeHTTP(w, r)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 4 * time.Second
	response, err := client.Do(downloadRequest(t, context.Background(), "GET", srv.URL+"/api/download_dir_zip?dir=folder"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.ProtoMajor != 2 || response.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP/2 ZIP response, got %s", response.Status)
	}
	// Leave the stream body unread so its bounded HTTP/2 receive window fills.
	// Only this stream should expire; the connection can still serve health.
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("idle HTTP/2 ZIP stream did not expire")
	}
	assertDownloadsClean(t, f.app)
	health, err := client.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(io.Discard, health.Body)
	health.Body.Close()
	if err != nil || health.StatusCode != http.StatusOK {
		t.Fatalf("HTTP/2 health after ZIP timeout: status=%d error=%v", health.StatusCode, err)
	}
}

type downloadDeadlineWriter struct {
	http.ResponseWriter
	deadline           time.Time
	delay              time.Duration
	writes, flushes    int
	writeErr, flushErr error
}

func (w *downloadDeadlineWriter) SetWriteDeadline(at time.Time) error { w.deadline = at; return nil }
func (w *downloadDeadlineWriter) Write(p []byte) (int, error) {
	w.writes++
	time.Sleep(w.delay)
	if !w.deadline.IsZero() && time.Now().After(w.deadline) {
		return 0, context.DeadlineExceeded
	}
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return w.ResponseWriter.Write(p)
}
func (w *downloadDeadlineWriter) FlushError() error { w.flushes++; return w.flushErr }

func TestZIPDownloadProgressAndWriteFailures(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err = file.Write(make([]byte, 256<<10)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method       string
		delay              time.Duration
		writeErr, flushErr error
		incomplete         bool
	}{
		{"progress beyond one idle interval", "GET", 20 * time.Millisecond, nil, nil, false},
		{"write failure", "GET", 0, io.ErrClosedPipe, nil, true},
		{"HEAD flush failure", "HEAD", 0, nil, io.ErrClosedPipe, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, record := beginRequestAudit(httptest.NewRequest(tc.method, "http://example.test/archive", nil))
			w := &downloadDeadlineWriter{ResponseWriter: httptest.NewRecorder(), delay: tc.delay, writeErr: tc.writeErr, flushErr: tc.flushErr}
			started := time.Now()
			serveDownloadContent(w, r, file, "archive", 60*time.Millisecond)
			if record.responseIncomplete != tc.incomplete {
				t.Fatalf("incomplete=%t want=%t", record.responseIncomplete, tc.incomplete)
			}
			if !tc.incomplete && (!w.deadline.IsZero() || w.writes < 3 || time.Since(started) < 100*time.Millisecond || w.flushes != 1) {
				t.Fatalf("progress/deadline writes=%d flushes=%d deadline=%v elapsed=%s", w.writes, w.flushes, w.deadline, time.Since(started))
			}
			if tc.incomplete && (w.deadline.IsZero() || w.deadline.After(time.Now())) {
				t.Fatal("failure cleared its expired deadline")
			}
			if tc.writeErr != nil && w.flushes != 0 {
				t.Fatal("write failure was followed by another blocking flush")
			}
		})
	}
}

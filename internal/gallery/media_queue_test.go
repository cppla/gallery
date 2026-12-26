package gallery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func waitMediaQueue(t *testing.T, scheduler *mediaScheduler, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		scheduler.mu.Lock()
		waiting := len(scheduler.waiting)
		scheduler.mu.Unlock()
		if waiting == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("media waiting=%d, want %d", waiting, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestMediaQueueOldestRunnableFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newMediaScheduler(2, 4, time.Minute)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		type result struct {
			name    string
			release func()
			err     error
		}
		done := make(chan result, 8)
		queue := func(name, key string) {
			go func() {
				release, err := s.acquire(ctx, key)
				done <- result{name, release, err}
			}()
			synctest.Wait() // The request has acquired a lease or joined the queue.
		}
		next := func(name string) func() {
			t.Helper()
			synctest.Wait()
			select {
			case got := <-done:
				if got.err != nil || got.name != name {
					t.Fatalf("next lease = %s (%v), want %s", got.name, got.err, name)
				}
				return got.release
			default:
				t.Fatalf("no lease handed to %s", name)
				return nil
			}
		}
		queue("A", "a")
		queue("B", "b")
		a, b := next("A"), next("B")
		queue("A1", "a")
		queue("A2", "a")
		queue("C", "c")
		queue("D", "d")
		b()
		queue("E", "e") // A new arrival cannot take the released slot ahead of C.
		c := next("C")
		a()
		a1 := next("A1")
		c()
		d := next("D") // A2 cannot run alongside A1.
		a1()
		a2 := next("A2")
		a1() // A second release must not drop the new lease for the same key.
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("released an active lease twice")
		}
		d()
		e := next("E")
		a2()
		e()
	})
}

func TestMediaQueueCancellationDuringHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newMediaScheduler(1, 2, time.Minute)
		s.active["held"] = true
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		errs := make(chan error, 1)
		go func() {
			_, err := s.acquire(ctx, "cancelled")
			errs <- err
		}()
		synctest.Wait()
		got := make(chan func(), 1)
		go func() {
			release, _ := s.acquire(context.Background(), "next")
			got <- release
		}()
		synctest.Wait()
		// Cancel while the waiter cannot remove itself, forcing the grant to
		// race with cancellation. The slot must still pass to the next request.
		s.mu.Lock()
		cancel()
		s.releaseLocked("held")
		s.mu.Unlock()
		if err := <-errs; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled waiter: %v", err)
		}
		release := <-got
		if release == nil {
			t.Fatal("cancelled waiter retained a decoder lease")
		}
		release()
		if len(s.waiting) != 0 || len(s.active) != 0 {
			t.Fatal("queue did not drain")
		}
	})
}

func mediaQueueConfig(t *testing.T) Config {
	t.Helper()
	c := coreConfig(t)
	c.Options["username"], c.Options["password"] = "queue-admin", "queue-admin-password"
	c.Users["queue-reader"] = map[string]any{"password": "queue-reader-password", "allow_all": false}
	coreWrite(t, c.Root, "clip.mp4", "generated fixture for the controlled decoder")
	return c
}

func mediaQueueHTTP(t *testing.T, ctx context.Context, base, route string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(ctx, "GET", base+route, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.SetBasicAuth("queue-reader", "queue-reader-password")
	return r
}

func TestMediaQueueSameKeyUsesOneDecoder(t *testing.T) {
	for _, cacheEnabled := range []bool{true, false} {
		t.Run(fmt.Sprint("cache=", cacheEnabled), func(t *testing.T) {
			c := mediaQueueConfig(t)
			c.Options["image_resize_cache"] = cacheEnabled
			var data bytes.Buffer
			// A black frame would intentionally ask the decoder for another scene.
			frame := image.NewGray(image.Rect(0, 0, 2, 2))
			for i := range frame.Pix {
				frame.Pix[i] = 128
			}
			if err := jpeg.Encode(&data, frame, nil); err != nil {
				t.Fatal(err)
			}
			fixture := filepath.Join(c.StateDir, "fixture.jpg")
			if err := os.WriteFile(fixture, data.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			count := filepath.Join(c.StateDir, "calls")
			tool := filepath.Join(c.StateDir, "fake-ffmpeg")
			quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
			script := fmt.Sprintf("#!/bin/sh\nprintf x >> %s\nsleep 0.15\nfor output do :; done\ncp %s \"$output\"\n", quote(count), quote(fixture))
			if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			c.Options["ffmpeg_path"] = tool
			f := newCoreFixture(t, c)
			const requests = 8
			var wg sync.WaitGroup
			start := make(chan struct{})
			errs := make(chan error, requests)
			for i := 0; i < requests; i++ {
				r := mediaQueueHTTP(t, context.Background(), f.server.URL, "/api/file?file=clip.mp4&video_thumb=1")
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					resp, err := f.client.Do(r)
					if err != nil {
						errs <- err
						return
					}
					body, err := io.ReadAll(resp.Body)
					resp.Body.Close()
					if err == nil && (resp.StatusCode != 200 || !bytes.Equal(body, data.Bytes())) {
						err = fmt.Errorf("HTTP %d, unexpected preview", resp.StatusCode)
					}
					errs <- err
				}()
			}
			close(start)
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Fatal(err)
				}
			}
			calls, err := os.ReadFile(count)
			want := requests
			if cacheEnabled {
				want = 1
			}
			if err != nil || len(calls) != want {
				t.Fatalf("decoder runs=%d, want %d: %v", len(calls), want, err)
			}
		})
	}
}

func TestMediaQueueCapacityCancellationAndTimeout(t *testing.T) {
	c := mediaQueueConfig(t)
	makeTestPNG(t, filepath.Join(c.Root, "image.png"), 20, 10)
	f := newCoreFixture(t, c)
	f.app.media = newMediaScheduler(1, 1, time.Second)
	release, err := f.app.acquireMedia(context.Background(), "occupied")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queued := mediaQueueHTTP(t, ctx, f.server.URL, "/api/file?file=image.png&resize=320")
	done := make(chan error, 1)
	go func() {
		resp, err := f.client.Do(queued)
		if resp != nil {
			resp.Body.Close()
		}
		done <- err
	}()
	waitMediaQueue(t, f.app.media, 1)
	r := mediaQueueHTTP(t, context.Background(), f.server.URL, "/api/file?file=image.png&resize=320")
	resp, err := f.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("full queue: HTTP %d, retry=%q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request: %v", err)
	}
	waitMediaQueue(t, f.app.media, 0)
	f.app.media.mu.Lock()
	f.app.media.wait = 25 * time.Millisecond
	f.app.media.mu.Unlock()
	r = mediaQueueHTTP(t, context.Background(), f.server.URL, "/api/file?file=image.png&resize=320")
	resp, err = f.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("timed-out queue: HTTP %d", resp.StatusCode)
	}
	waitMediaQueue(t, f.app.media, 0)
	release()
	r = mediaQueueHTTP(t, context.Background(), f.server.URL, "/api/file?file=image.png&resize=320")
	resp, err = f.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("capacity did not recover: HTTP %d", resp.StatusCode)
	}
}

func TestMediaQueueRevalidatesReplacedSource(t *testing.T) {
	c := mediaQueueConfig(t)
	makeTestPNG(t, filepath.Join(c.Root, "image.png"), 20, 10)
	f := newCoreFixture(t, c)
	f.app.media = newMediaScheduler(1, 1, time.Second)
	release, err := f.app.acquireMedia(context.Background(), "occupied")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	r := mediaQueueHTTP(t, context.Background(), f.server.URL, "/api/file?file=image.png&resize=320")
	done := make(chan int, 1)
	go func() {
		resp, err := f.client.Do(r)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	waitMediaQueue(t, f.app.media, 1)
	makeTestPNG(t, filepath.Join(c.Root, "replacement.png"), 30, 15)
	if err := os.Rename(filepath.Join(c.Root, "replacement.png"), filepath.Join(c.Root, "image.png")); err != nil {
		t.Fatal(err)
	}
	release()
	if status := <-done; status != 409 {
		t.Fatalf("changed source served under stale cache key: HTTP %d", status)
	}
	files, _ := os.ReadDir(filepath.Join(c.StateDir, "cache", "images"))
	if len(files) != 0 {
		t.Fatal("changed source populated a stale cache key")
	}
}

func TestMediaQueueDoesNotBlockNativeMetadata(t *testing.T) {
	c := mediaQueueConfig(t)
	makeTestPNG(t, filepath.Join(c.Root, "image.png"), 20, 10)
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.media = newMediaScheduler(1, 1, time.Second)
	release, err := s.acquireMedia(context.Background(), "occupied")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st, err := s.root.Stat("image.png")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	r := httptest.NewRequest("GET", "/", nil).WithContext(ctx)
	metadata := s.imageMetadata(r, "image.png", st)
	if intValue(metadata["width"]) != 20 || intValue(metadata["height"]) != 10 {
		t.Fatalf("ordinary header metadata waited behind decoder: %v", metadata)
	}
}

type blockedMediaResponse struct {
	*httptest.ResponseRecorder
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (w *blockedMediaResponse) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.resume
	return w.ResponseRecorder.Write(p)
}

func TestMediaQueueReleasesDecoderBeforeResponse(t *testing.T) {
	c := mediaQueueConfig(t)
	makeTestPNG(t, filepath.Join(c.Root, "first.png"), 20, 10)
	makeTestPNG(t, filepath.Join(c.Root, "second.png"), 30, 15)
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.media = newMediaScheduler(1, 1, time.Second)
	w := &blockedMediaResponse{ResponseRecorder: httptest.NewRecorder(), started: make(chan struct{}), resume: make(chan struct{})}
	r := mediaQueueHTTP(t, context.Background(), "http://gallery.test", "/api/file?file=first.png&resize=320")
	done := make(chan struct{})
	go func() { s.ServeHTTP(w, r); close(done) }()
	defer func() { close(w.resume); <-done }()
	select {
	case <-w.started:
	case <-time.After(3 * time.Second):
		t.Fatal("first preview did not reach response delivery")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	second := httptest.NewRecorder()
	s.ServeHTTP(second, mediaQueueHTTP(t, ctx, "http://gallery.test", "/api/file?file=second.png&resize=320"))
	if second.Code != 200 {
		t.Fatalf("slow client retained the decoder lease: HTTP %d %s", second.Code, second.Body.String())
	}
}

func TestMediaQueueBoundedDescriptors(t *testing.T) {
	if os.Getenv("GALLERY_MEDIA_FD_TEST_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMediaQueueBoundedDescriptors$")
		cmd.Env = append(os.Environ(), "GALLERY_MEDIA_FD_TEST_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated descriptor regression: %v\n%s", err, out)
		}
		return
	}
	c := mediaQueueConfig(t)
	c.Users["queue-reader"]["root"] = "scope"
	coreWrite(t, c.Root, "scope/clip.mp4", "generated scoped fixture")
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.media = newMediaScheduler(1, mediaQueueCapacity, mediaQueueWait)
	release, err := s.acquireMedia(context.Background(), "occupied")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	limit.Cur = min(limit.Cur, 128)
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for i := 0; i < mediaQueueCapacity; i++ {
		r := mediaQueueHTTP(t, ctx, "http://gallery.test", "/api/file?file=clip.mp4&video_thumb=1")
		wg.Add(1)
		go func() { defer wg.Done(); s.ServeHTTP(httptest.NewRecorder(), r) }()
		waitMediaQueue(t, s.media, i+1)
	}
	for i := mediaQueueCapacity; i < 180; i++ {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, mediaQueueHTTP(t, ctx, "http://gallery.test", "/api/file?file=clip.mp4&video_thumb=1"))
		if w.Code != 503 || w.Header().Get("Retry-After") != "1" {
			t.Fatalf("excess request %d: HTTP %d", i, w.Code)
		}
	}
	f, err := os.Open(filepath.Join(c.Root, "clip.mp4"))
	if err != nil {
		t.Fatalf("queued previews exhausted descriptors: %v", err)
	}
	f.Close()
	r := httptest.NewRequest("POST", "/api/files", strings.NewReader("{}"))
	r.SetBasicAuth("queue-admin", "queue-admin-password")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("administrator browsing failed while queue is full: HTTP %d %s", w.Code, w.Body.String())
	}
	cancel()
	wg.Wait()
	waitMediaQueue(t, s.media, 0)
}

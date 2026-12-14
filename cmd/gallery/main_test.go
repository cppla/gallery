package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

type shutdownListener struct {
	net.Listener
	closed chan struct{}
	once   sync.Once
}

func (l *shutdownListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(func() { close(l.closed) })
	return err
}

func newShutdownFixture(t *testing.T, handler http.Handler, grace time.Duration) (*http.Server, *shutdownListener, chan os.Signal, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &shutdownListener{Listener: listener, closed: make(chan struct{})}
	srv := &http.Server{Handler: handler}
	t.Cleanup(func() { _ = srv.Close(); _ = l.Close() })
	stop := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() { done <- serveUntilStopped(srv, l, stop, grace) }()
	return srv, l, stop, done
}

func waitShutdownEvent(t *testing.T, ch <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for " + label)
	}
}

func waitShutdownResult(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
		return nil
	}
}

func TestShutdownWaitsForActiveResponse(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	handlerDone := make(chan struct{})
	_, listener, stop, stopped := newShutdownFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		w.Header().Set("Content-Length", "12")
		_, _ = io.WriteString(w, "before")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "-after")
	}), 2*time.Second)
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	stop <- syscall.SIGTERM
	waitShutdownEvent(t, listener.closed, "listener shutdown")
	select {
	case err := <-stopped:
		t.Fatalf("returned before the active handler finished: %v", err)
	default:
	}
	unblock()
	data, err := io.ReadAll(response.Body)
	if err != nil || string(data) != "before-after" {
		t.Fatalf("response interrupted: %q, %v", data, err)
	}
	if err := waitShutdownResult(t, stopped); err != nil {
		t.Fatal(err)
	}
	select {
	case <-handlerDone:
	default:
		t.Fatal("application cleanup could run before the handler ended")
	}
}

func TestShutdownDrainsOnlyResponsesActiveAtSignal(t *testing.T) {
	for _, active := range []bool{true, false} {
		name := "idle"
		if active {
			name = "active"
		}
		t.Run(name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			l := &drainListener{Listener: listener}
			peer, err := net.DialTimeout("tcp", l.Addr().String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			conn, err := l.Accept()
			if err != nil {
				t.Fatal(err)
			}
			l.track(conn, http.StateActive)
			if !active {
				l.track(conn, http.StateIdle)
			}
			deadline := time.Now().Add(2 * time.Second)
			l.deadline.Store(&deadline)
			if active {
				l.track(conn, http.StateIdle)
			}
			closed := make(chan error, 1)
			go func() { closed <- conn.Close() }()
			// Hold the peer open after receiving EOF, like a port forwarder
			// that has yet to send the last buffered bytes to a slow reader.
			_ = peer.SetReadDeadline(deadline)
			if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
				t.Fatalf("expected end of response, got %v", err)
			}
			if active {
				select {
				case <-closed:
					t.Fatal("server exited before the peer finished reading")
				case <-time.After(30 * time.Millisecond):
				}
				peer.Close()
			}
			if err := waitShutdownResult(t, closed); err != nil {
				t.Fatal(err)
			}
			if time.Until(deadline) < time.Second {
				t.Fatal("closing an idle or finished connection waited for the deadline")
			}
		})
	}
}

func TestShutdownDeadlineClosesActiveConnections(t *testing.T) {
	cancelled := make(chan struct{})
	grace := 80 * time.Millisecond
	_, listener, stop, stopped := newShutdownFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "pending")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(cancelled)
	}), grace)
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get("http://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	started := time.Now()
	stop <- syscall.SIGTERM
	if err := waitShutdownResult(t, stopped); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected shutdown deadline error, got %v", err)
	}
	if elapsed := time.Since(started); elapsed < grace || elapsed > 2*time.Second {
		t.Fatalf("unexpected shutdown duration %v", elapsed)
	}
	waitShutdownEvent(t, cancelled, "request cancellation after forced close")
	data, err := io.ReadAll(response.Body)
	if string(data) != "pending" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("active connection was not closed: %q, %v", data, err)
	}
}

type failedListener struct{ failure error }

func (l failedListener) Accept() (net.Conn, error) { return nil, l.failure }
func (l failedListener) Close() error              { return nil }
func (l failedListener) Addr() net.Addr            { return &net.TCPAddr{} }

func TestServeFailureDoesNotWaitForSignal(t *testing.T) {
	failure := errors.New("listener failed")
	stopped := make(chan error, 1)
	go func() {
		stopped <- serveUntilStopped(&http.Server{}, failedListener{failure}, make(chan os.Signal), time.Second)
	}()
	if err := waitShutdownResult(t, stopped); !errors.Is(err, failure) {
		t.Fatalf("expected listener failure, got %v", err)
	}
}

func TestShutdownSignalBeforeServing(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	stop := make(chan os.Signal, 1)
	stop <- syscall.SIGINT
	stopped := make(chan error, 1)
	go func() { stopped <- serveUntilStopped(&http.Server{}, listener, stop, time.Second) }()
	if err := waitShutdownResult(t, stopped); err != nil {
		t.Fatal(err)
	}
	if conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second); err == nil {
		conn.Close()
		t.Fatal("shutdown left listener open")
	}
}

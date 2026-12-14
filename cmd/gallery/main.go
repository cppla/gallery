package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cppla/gallery/internal/gallery"
)

var version, revision, buildTime string

func main() {
	os.Exit(run())
}

// Returning through run lets application cleanup finish before os.Exit, on
// both graceful shutdown and startup/serve failures.
func run() int {
	config := flag.String("config", "", "JSON configuration file")
	root := flag.String("root", "", "root directory containing user files")
	state := flag.String("state", "", "private state/cache directory outside root")
	listen := flag.String("listen", "", "HTTP listen address")
	showVersion := flag.Bool("version", false, "print version")
	check := flag.Bool("check", false, "validate configuration and exit")
	flag.Parse()
	gallery.SetBuildInfo(version, revision, buildTime)
	if *showVersion {
		fmt.Printf("%s (%s) built %s\n", gallery.Version, gallery.Revision, gallery.BuildTime)
		return 0
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	cfg, err := gallery.LoadConfig(*config)
	if err != nil {
		slog.Error("configuration failed", "error", err)
		return 1
	}
	if *root != "" {
		cfg.Root = *root
	}
	if *state != "" {
		cfg.StateDir = *state
	}
	if *listen != "" {
		cfg.Listen = *listen
	}

	app, err := gallery.NewServer(cfg)
	if err != nil {
		slog.Error("startup failed", "error", err)
		return 1
	}
	defer app.Close()
	if *check {
		slog.Info("configuration valid")
		return 0
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: app, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 1 << 20}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		slog.Error("HTTP server failed", "error", err)
		return 1
	}
	defer listener.Close()
	done := make(chan os.Signal, 1)
	signal.Notify(done, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(done)
	slog.Info("gallery listening", "address", cfg.Listen, "version", gallery.Version, "revision", gallery.Revision)
	if err = serveUntilStopped(srv, listener, done, 20*time.Second); err != nil {
		slog.Error("HTTP server failed", "error", err)
		return 1
	}
	return 0
}

// During container shutdown, response bytes can still be queued in the
// network stack or port forwarder when the HTTP handler has finished.
type drainListener struct {
	net.Listener
	deadline atomic.Pointer[time.Time]
}

func (l *drainListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if tcp, ok := conn.(*net.TCPConn); ok && err == nil {
		return &drainConn{TCPConn: tcp, listener: l}, nil
	}
	return conn, err
}

type drainConn struct {
	*net.TCPConn
	listener *drainListener
	active   atomic.Bool
	once     sync.Once
}

func (l *drainListener) track(conn net.Conn, state http.ConnState) {
	// Skip idle keep-alives. A response finishing during shutdown transitions
	// to Idle just before Close, so preserve its active flag in that case.
	if c, ok := conn.(*drainConn); ok && (state == http.StateActive || state == http.StateIdle && l.deadline.Load() == nil) {
		c.active.Store(state == http.StateActive)
	}
}

func (c *drainConn) Close() error {
	// The HTTP server can close an idle connection at the same time as the
	// serving goroutine. Let both observe completion of the same TCP close.
	err := net.ErrClosed
	c.once.Do(func() {
		if deadline := c.listener.deadline.Load(); deadline != nil && c.active.Load() && time.Now().Before(*deadline) {
			// Send EOF, then briefly let the peer finish reading and close its
			// side. Never wait past the shared deadline or drain a new request.
			until := time.Now().Add(2 * time.Second)
			if deadline.Before(until) {
				until = *deadline
			}
			if c.CloseWrite() == nil && c.SetReadDeadline(until) == nil {
				var b [1]byte
				_, _ = c.Read(b[:])
			}
		}
		err = c.TCPConn.Close()
	})
	return err
}

func serveUntilStopped(srv *http.Server, listener net.Listener, stop <-chan os.Signal, grace time.Duration) error {
	draining := &drainListener{Listener: listener}
	previous := srv.ConnState
	srv.ConnState = func(conn net.Conn, state http.ConnState) {
		draining.track(conn, state)
		if previous != nil {
			previous(conn, state)
		}
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(draining) }()
	select {
	case err := <-served:
		// Listener failures must not wait for a signal that may never arrive.
		_ = srv.Close()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-stop:
		ctx, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		deadline, _ := ctx.Deadline()
		draining.deadline.Store(&deadline)
		// Serve returns as soon as Shutdown closes the listener. Wait here for
		// the active handlers instead, before the caller closes app resources.
		err := srv.Shutdown(ctx)
		if err != nil {
			// Shutdown leaves active connections open on timeout. Close them to
			// cancel requests before application cleanup and bounded process exit.
			_ = srv.Close()
		}
		serveErr := <-served
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return err
	}
}

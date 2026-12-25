package gallery

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSlowDownloadablesResponseDoesNotBlockMutation(t *testing.T) {
	f := filteredOperationFixture(t, map[string]any{"allow_all": false, "allow_mass_download": true, "allow_download": true})
	dir := filepath.Join(f.cfg.Root, "folder")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// Unique rows keep the response large after duplicate selections are eliminated.
	for i := 0; i < 5000; i++ {
		name := fmt.Sprintf("%05d-%s.txt", i, strings.Repeat("a", 180))
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	finished := make(chan struct{})
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/get_downloadables" {
			defer close(finished)
		}
		f.app.ServeHTTP(w, r)
	}))
	// A loopback connection can buffer the entire response on hosts with
	// large TCP send windows. Bound the test socket before the first write.
	ts.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		if state == http.StateNew {
			if err := conn.(*net.TCPConn).SetWriteBuffer(32 << 10); err != nil {
				t.Errorf("set test send buffer: %v", err)
			}
		}
	}
	ts.Start()
	defer ts.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.(*net.TCPConn).SetReadBuffer(1024); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"items": operationItems("folder", true)})
	req, _ := http.NewRequest("POST", ts.URL+"/api/get_downloadables", bytes.NewReader(payload))
	req.SetBasicAuth("limited", "test-limited-password")
	req.Header.Set("Content-Type", "application/json")
	if err = req.Write(conn); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("list status %d", resp.StatusCode)
	}
	// Leave the response body unread. Confirm real TCP backpressure keeps
	// the first handler active while an independent administrator mutates.
	select {
	case <-finished:
		t.Fatal("fixture did not keep the network response active")
	case <-time.After(50 * time.Millisecond):
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	mutation, _ := http.NewRequestWithContext(ctx, "POST", ts.URL+"/api/new_folder", strings.NewReader(`{"items":[{"path":"","is_dir":true}],"name":"independent-admin-write"}`))
	mutation.SetBasicAuth("admin", "test-admin-password")
	mutation.Header.Set("Content-Type", "application/json")
	result, err := ts.Client().Do(mutation)
	if err != nil {
		t.Fatalf("slow reader blocked administrator: %v", err)
	}
	body, _ := io.ReadAll(result.Body)
	result.Body.Close()
	if result.StatusCode != 200 {
		t.Fatalf("administrator mutation: %d %s", result.StatusCode, body)
	}
	select {
	case <-finished:
		t.Fatal("slow response unexpectedly finished before assertion")
	default:
	}
	conn.Close()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("response did not finish after disconnect")
	}
}

type stalledOperationResponse struct {
	header  http.Header
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *stalledOperationResponse) Header() http.Header { return w.header }
func (w *stalledOperationResponse) WriteHeader(int) {
	w.once.Do(func() { close(w.entered); <-w.release })
}
func (w *stalledOperationResponse) Write(p []byte) (int, error) {
	w.WriteHeader(200)
	return len(p), nil
}

func TestOperationSuccessAndErrorsReleaseLockBeforeResponse(t *testing.T) {
	f := filteredOperationFixture(t, nil)
	for _, body := range []string{`{"items":[{"path":"","is_dir":true}],"name":"created"}`, `{"items":[{"path":"","is_dir":true}],"name":"../denied"}`} {
		r := httptest.NewRequest("POST", "/api/new_folder", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetBasicAuth("admin", "test-admin-password")
		w := &stalledOperationResponse{header: http.Header{}, entered: make(chan struct{}), release: make(chan struct{})}
		done := make(chan struct{})
		go func() { defer close(done); f.app.ServeHTTP(w, r) }()
		select {
		case <-w.entered:
		case <-time.After(3 * time.Second):
			close(w.release)
			t.Fatal("response did not start")
		}
		unlocked := f.app.opMu.TryLock()
		if unlocked {
			f.app.opMu.Unlock()
		}
		close(w.release)
		<-done
		if !unlocked {
			t.Fatal("operation still holds filesystem lock while writing response")
		}
	}
}

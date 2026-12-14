package gallery

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func selectionZIPRequest(t *testing.T, f *operationFixture, items []Item) (int, []byte) {
	t.Helper()
	data, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequest("GET", f.server.URL+"/api/download_selection_zip?items="+url.QueryEscape(string(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return f.do(r)
}

func prepareSelectionURL(t *testing.T, f *operationFixture, manifest, user string) string {
	t.Helper()
	form := url.Values{"prepare": {"1"}, "items": {manifest}, "session_token": {f.token}}
	req, err := http.NewRequest(http.MethodPost, f.server.URL+"/api/download_selection_zip", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if user != "" {
		req.SetBasicAuth(user, "reader-test-password")
	}
	status, body := f.do(req)
	var result struct{ URL string }
	if status != http.StatusOK || json.Unmarshal(body, &result) != nil {
		t.Fatalf("prepare selection: HTTP %d, %s", status, body)
	}
	u, err := url.Parse(result.URL)
	if err != nil || u.Host != "" || u.Scheme != "" || u.Path != "/api/download_selection_zip" || len(u.Query()) != 1 || u.Query().Get("ticket") == "" || len(result.URL) > 128 {
		t.Fatal("prepare did not return a short local ticket URL")
	}
	return f.server.URL + result.URL
}

func TestSelectionZIPFormDownload(t *testing.T) {
	// A public read-only gallery can download with its anonymous session.
	f := newOperationFixture(t, map[string]any{"allow_anonymous_write": false})
	album := "旅行相册/" + strings.Repeat("长目录", 18)
	files := make(map[string]string)
	var items []Item
	for i := 0; i < 300; i++ {
		name := fmt.Sprintf("照片-%03d-夏日 +&%%.txt", i)
		files[name] = fmt.Sprint(i)
		coreWrite(t, f.root, album+"/"+name, files[name])
		items = append(items, Item{Path: album + "/" + name})
	}
	items = append(items, items[0])
	manifest, err := json.Marshal(items)
	if err != nil || len(manifest) <= 64<<10 {
		t.Fatalf("fixture must exceed the legacy query limit: %d bytes, %v", len(manifest), err)
	}
	endpoint := f.server.URL + "/api/download_selection_zip"
	resp, err := f.client.PostForm(endpoint, url.Values{"items": {string(manifest)}, "session_token": {f.token}})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("form download: HTTP %d, %v", resp.StatusCode, err)
	}
	if resp.Header.Get("Cache-Control") != "private, no-store" || resp.Header.Get("Content-Type") != "application/zip" || !strings.Contains(resp.Header.Get("Content-Disposition"), "selection.zip") {
		t.Fatalf("unexpected ZIP headers: %v", resp.Header)
	}
	checkSelectionZIP(t, data, files, nil)

	link := prepareSelectionURL(t, f, string(manifest), "")
	req, _ := http.NewRequest(http.MethodHead, link, nil)
	if status, body := f.do(req); status != http.StatusOK || len(body) != 0 {
		t.Fatalf("prepared HEAD: HTTP %d, %d bytes", status, len(body))
	}
	req, _ = http.NewRequest(http.MethodGet, link, nil)
	status, data := f.do(req)
	if status != http.StatusOK {
		t.Fatalf("prepared GET after HEAD: HTTP %d, %s", status, data)
	}
	checkSelectionZIP(t, data, files, nil)

	legacy, err := json.Marshal(items[:1])
	if err != nil {
		t.Fatal(err)
	}
	resp, err = f.client.Head(endpoint + "?items=" + url.QueryEscape(string(legacy)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "private, no-store" || resp.ContentLength <= 0 {
		t.Fatalf("legacy HEAD: HTTP %d, headers %v", resp.StatusCode, resp.Header)
	}
}

func TestPreparedSelectionAccess(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"allow_download": true, "allow_mass_download": true})
	coreWrite(t, f.root, "first/photo.txt", "first")
	coreWrite(t, f.root, "second/photo.txt", "second")
	app := f.server.Config.Handler.(*Server)
	app.mu.Lock()
	for _, user := range []string{"alice", "bob"} {
		app.cfg.Users[user] = map[string]any{"root": "first", "password": "reader-test-password"}
	}
	app.mu.Unlock()
	link := prepareSelectionURL(t, f, `[{"path":"photo.txt"}]`, "alice")

	get := func(user string, want int) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, link, nil)
		if user != "" {
			req.SetBasicAuth(user, "reader-test-password")
		}
		status, body := f.do(req)
		if status != want {
			t.Fatalf("GET for %q: HTTP %d, want %d", user, status, want)
		}
		if want == http.StatusOK {
			checkSelectionZIP(t, body, map[string]string{"photo.txt": "first"}, nil)
		}
	}
	get("", http.StatusNotFound)
	get("bob", http.StatusNotFound)
	req, _ := http.NewRequest(http.MethodGet, link, nil)
	req.SetBasicAuth("alice", "reader-test-password")
	resp, err := http.DefaultClient.Do(req) // Same user, different session.
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("another session redeemed ticket: HTTP %d", resp.StatusCode)
	}
	get("alice", http.StatusOK)
	app.mu.Lock()
	app.cfg.Users["alice"]["allow_mass_download"] = false
	app.mu.Unlock()
	get("alice", http.StatusForbidden)
	app.mu.Lock()
	app.cfg.Users["alice"]["allow_mass_download"] = true
	app.cfg.Users["alice"]["root"] = "second"
	app.mu.Unlock()
	get("alice", http.StatusNotFound)
}

func TestPreparedSelectionRechecksFile(t *testing.T) {
	f := newOperationFixture(t, nil)
	coreWrite(t, f.root, "photo.txt", "original")
	link := prepareSelectionURL(t, f, `[{"path":"photo.txt"}]`, "")
	if err := os.Remove(filepath.Join(f.root, "photo.txt")); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, link, nil)
	if status, _ := f.do(req); status != http.StatusBadRequest {
		t.Fatalf("removed file: HTTP %d", status)
	}
	coreWrite(t, f.root, "photo.txt", "updated")
	status, body := f.do(req)
	if status != http.StatusOK {
		t.Fatalf("retry: HTTP %d", status)
	}
	checkSelectionZIP(t, body, map[string]string{"photo.txt": "updated"}, nil)
	resp, err := f.client.PostForm(f.server.URL+"/api/download_selection_zip", url.Values{
		"prepare": {"1"}, "session_token": {f.token}, "items": {`[{"path":"photo.txt","is_dir":true}]`},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("prepared changed item type: HTTP %d", resp.StatusCode)
	}
}

func TestSelectionTicketLifetimeAndCapacity(t *testing.T) {
	var tickets selectionTickets
	now := time.Now()
	first := tickets.prepare("owner", []Item{{Path: "first"}}, now)
	second := tickets.prepare("owner", []Item{{Path: "second"}}, now)
	if first == "" || second == "" || first == second || tickets.lookup("owner", second, now, false)[0].Path != "second" {
		t.Fatal("outstanding selections were not independent")
	}
	for i := 2; i < maxOwnerSelectionTickets; i++ {
		tickets.prepare("owner", []Item{{Path: "pending"}}, now)
	}
	if tickets.prepare("owner", []Item{{Path: "new"}}, now) != "" {
		t.Fatal("pending selections or a HEAD request did not retain their slots")
	}
	if items := tickets.lookup("owner", first, now, true); len(items) == 0 || items[0].Path != "first" {
		t.Fatal("could not fetch first selection")
	}
	if tickets.prepare("owner", []Item{{Path: "new"}}, now) == "" || tickets.lookup("owner", first, now, false) != nil {
		t.Fatal("fetched ticket did not release capacity for the next download")
	}
	if tickets.lookup("owner", second, now.Add(selectionTicketTTL), false) != nil {
		t.Fatal("expired ticket accepted")
	}
	tickets.expire(now.Add(selectionTicketTTL))
	if len(tickets.entries) != 0 {
		t.Fatal("expired manifests were retained")
	}
	large := []Item{{Path: strings.Repeat("a", maxSelectionTicketBytes/2)}}
	if tickets.prepare("owner", large, now) == "" || tickets.prepare("other", large, now) != "" {
		t.Fatal("aggregate manifest byte limit was not enforced")
	}
}

func TestSelectionZIPFormValidation(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"max_request_bytes": 512})
	denied := newOperationFixture(t, map[string]any{"allow_all": false, "allow_download": true, "allow_mass_download": false})
	const manifest = `[{"path":"","is_dir":true}]`
	for _, tc := range []struct {
		name, items, token, origin string
		fixture                    *operationFixture
		want                       int
	}{
		{"missing token", manifest, "", "", f, http.StatusForbidden},
		{"cross-origin form", manifest, f.token, "https://example.invalid", f, http.StatusForbidden},
		{"mass downloads disabled", manifest, denied.token, "", denied, http.StatusForbidden},
		{"empty selection", "[]", f.token, "", f, http.StatusBadRequest},
		{"trailing data", manifest + "[]", f.token, "", f, http.StatusBadRequest},
		{"missing file", `[{"path":"missing"}]`, f.token, "", f, http.StatusBadRequest},
		{"request limit", strings.Repeat(" ", 512) + manifest, f.token, "", f, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"items": {tc.items}, "session_token": {tc.token}}
			r, err := http.NewRequest(http.MethodPost, tc.fixture.server.URL+"/api/download_selection_zip", strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", tc.origin)
			if got, body := tc.fixture.do(r); got != tc.want {
				t.Fatalf("HTTP %d, want %d: %s", got, tc.want, body)
			}
		})
	}
	firstThousand := strings.Repeat(`{"path":"a"},`, 999) + `{"path":"b"}`
	if len(downloadSelectionItems("["+firstThousand+"]")) != 1000 || downloadSelectionItems("["+firstThousand+",{}]") != nil {
		t.Error("selection manifest must accept 1000 items and reject 1001")
	}
}

func checkSelectionZIP(t *testing.T, data []byte, files map[string]string, directories []string) {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	gotFiles, seen := map[string]string{}, map[string]bool{}
	var gotDirectories []string
	for _, entry := range archive.File {
		// A file and directory with the same path are also conflicting entries.
		name := strings.TrimSuffix(entry.Name, "/")
		if seen[name] {
			t.Fatalf("duplicate ZIP path %q", entry.Name)
		}
		seen[name] = true
		if entry.FileInfo().IsDir() {
			gotDirectories = append(gotDirectories, entry.Name)
			continue
		}
		in, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		gotFiles[entry.Name] = string(content)
	}
	slices.Sort(gotDirectories)
	directories = slices.Clone(directories)
	slices.Sort(directories)
	if !maps.Equal(gotFiles, files) || !slices.Equal(gotDirectories, directories) {
		t.Fatalf("ZIP files=%v directories=%v; want files=%v directories=%v", gotFiles, gotDirectories, files, directories)
	}
}

func TestSelectionZIPPathsIndependentOfSelectionOrder(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"files_exclude": `(^|/)blocked[.]txt$`})
	visible := map[string]string{
		"root.txt": "ROOT\x00\xff\n", "album/one.txt": "ONE", "album/two.txt": "TWO",
		"album/sub/three.txt": "THREE", "album2/four.txt": "FOUR",
		"nested/album/one.txt": "NESTED", "nested/album/sub/five.txt": "FIVE", "nested/peer/six.txt": "SIX",
	}
	for name, content := range visible {
		coreWrite(t, f.root, name, content)
	}
	coreWrite(t, f.root, "album/.private/secret.txt", "PROTECTED")
	coreWrite(t, f.root, "album/blocked.txt", "FILTERED")
	if err := os.Mkdir(filepath.Join(f.root, "album/empty"), 0755); err != nil {
		t.Fatal(err)
	}
	albumFiles := map[string]string{"album/one.txt": "ONE", "album/two.txt": "TWO", "album/sub/three.txt": "THREE"}
	albumDirectories := []string{"album/", "album/sub/", "album/empty/"}
	cases := []struct {
		name        string
		items       []Item
		files       map[string]string
		directories []string
	}{
		{"parent and child", []Item{{"album", true}, {"album/one.txt", false}}, albumFiles, albumDirectories},
		{"same directory files", []Item{{"album/one.txt", false}, {"album/two.txt", false}}, map[string]string{"one.txt": "ONE", "two.txt": "TWO"}, nil},
		{"nested parent and child", []Item{{"nested/album/sub/five.txt", false}, {"nested/album", true}}, map[string]string{"album/one.txt": "NESTED", "album/sub/five.txt": "FIVE"}, []string{"album/", "album/sub/"}},
		{"sibling directories", []Item{{"nested/album", true}, {"nested/peer", true}}, map[string]string{"album/one.txt": "NESTED", "album/sub/five.txt": "FIVE", "peer/six.txt": "SIX"}, []string{"album/", "album/sub/", "peer/"}},
		{"prefix is not ancestor", []Item{{"album/one.txt", false}, {"album2/four.txt", false}}, map[string]string{"album/one.txt": "ONE", "album2/four.txt": "FOUR"}, nil},
		{"duplicate and overlapping selections", []Item{{"album/one.txt", false}, {"album", true}, {"album/one.txt", false}, {"album", true}}, albumFiles, albumDirectories},
		{"single directory", []Item{{"album", true}}, albumFiles, albumDirectories},
		{"root and descendant", []Item{{"album/sub/three.txt", false}, {"", true}}, visible, []string{"album/", "album/sub/", "album/empty/", "album2/", "nested/", "nested/album/", "nested/album/sub/", "nested/peer/"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := slices.Clone(tc.items)
			for attempt := 0; attempt < 2; attempt++ {
				status, data := selectionZIPRequest(t, f, items)
				if status != http.StatusOK {
					t.Fatalf("selection %v: HTTP %d %s", items, status, data)
				}
				checkSelectionZIP(t, data, tc.files, tc.directories)
				slices.Reverse(items)
			}
		})
	}
	for name, content := range visible {
		got, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(name)))
		if err != nil || string(got) != content {
			t.Fatalf("ZIP download changed source %s: %q %v", name, got, err)
		}
	}
}

func TestCreatedZIPRetainsSelectedParentInEitherOrder(t *testing.T) {
	for _, childFirst := range []bool{false, true} {
		f := newOperationFixture(t, nil)
		coreWrite(t, f.root, "folder/one.txt", "ONE")
		coreWrite(t, f.root, "folder/two.txt", "TWO")
		items := []Item{{"folder", true}, {"folder/one.txt", false}}
		if childFirst {
			slices.Reverse(items)
		}
		out := f.good("zip", map[string]any{"items": items, "name": "selection.zip"})
		name, ok := out["path"].(string)
		if !ok {
			t.Fatalf("missing created archive path: %v", out)
		}
		data, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		checkSelectionZIP(t, data, map[string]string{"folder/one.txt": "ONE", "folder/two.txt": "TWO"}, []string{"folder/"})
	}
}

func TestSelectionZIPOverlapsKeepAggregateBudgets(t *testing.T) {
	for _, limit := range []string{"max_extract_bytes", "max_extract_files", "max_recursive_entries"} {
		t.Run(limit, func(t *testing.T) {
			f := newOperationFixture(t, map[string]any{limit: 2})
			coreWrite(t, f.root, "folder/one.txt", "12")
			coreWrite(t, f.root, "folder/two.txt", "34")
			for _, items := range [][]Item{
				{{"folder/one.txt", false}, {"folder", true}},
				{{"folder", true}, {"folder/one.txt", false}},
			} {
				status, body := selectionZIPRequest(t, f, items)
				if status != http.StatusBadRequest || !bytes.Contains(body, []byte("limit")) && !bytes.Contains(body, []byte("too many entries")) {
					t.Fatalf("selection escaped %s: HTTP %d %s", limit, status, body)
				}
			}
		})
	}
}

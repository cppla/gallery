package gallery

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTextEncodingPreservesSourceBytes(t *testing.T) {
	f := newOperationFixture(t, nil)
	for name, source := range map[string][]byte{
		"empty.txt":               {},
		"unicode.txt":             []byte("中文资料\n🙂\n"),
		"bom.txt":                 []byte("\ufeff中文资料\r\n"),
		"mixed.txt":               []byte("line1\r\nline2\nline3\r"),
		"literal-replacement.txt": []byte("literal replacement character: \ufffd"),
	} {
		t.Run(name, func(t *testing.T) {
			coreWrite(t, f.root, name, string(source))
			status, body := f.post("load_text_file", map[string]any{"file": name})
			if status != http.StatusOK || !bytes.Equal(body, source) {
				t.Fatalf("source bytes changed during load: %d %x != %x", status, body, source)
			}
			status, body = f.post("text_edit", map[string]any{"items": operationItems(name, false), "text": string(source)})
			if status != http.StatusOK {
				t.Fatalf("valid UTF-8 edit: %d %s", status, body)
			}
			saved, err := os.ReadFile(filepath.Join(f.root, name))
			if err != nil || !bytes.Equal(saved, source) {
				t.Fatalf("source bytes changed during save: %x != %x: %v", saved, source, err)
			}
		})
	}
}

func TestTextInvalidEncodingCannotBeLoadedOrOverwritten(t *testing.T) {
	f := newOperationFixture(t, nil)
	for name, source := range map[string][]byte{
		"gbk.txt":            {0xd6, 0xd0, 0xce, 0xc4, 0x0a},
		"utf16.txt":          {0xff, 0xfe, 'a', 0, 0x0a, 0},
		"truncated.txt":      {'a', 0xe4, 0xb8},
		"invalid-suffix.txt": {'a', '\n', 0xff},
	} {
		t.Run(name, func(t *testing.T) {
			coreWrite(t, f.root, name, string(source))
			if status, body := f.post("load_text_file", map[string]any{"file": name}); status != http.StatusUnprocessableEntity || !bytes.Contains(body, []byte("UTF-8")) {
				t.Fatalf("invalid text exposed as editable: %d %s", status, body)
			}
			if status, body := f.post("text_edit", map[string]any{"items": operationItems(name, false), "text": "replacement"}); status != http.StatusBadRequest || !bytes.Contains(body, []byte("UTF-8")) {
				t.Fatalf("invalid source silently overwritten: %d %s", status, body)
			}
			saved, err := os.ReadFile(filepath.Join(f.root, name))
			if err != nil || !bytes.Equal(saved, source) {
				t.Fatalf("rejected edit damaged source: %x != %x: %v", saved, source, err)
			}
			status, downloaded := f.do(mustTextRequest(t, "GET", f.server.URL+"/api/download?file="+url.QueryEscape(name), ""))
			if status != http.StatusOK || !bytes.Equal(downloaded, source) {
				t.Fatalf("original download changed: %d %x", status, downloaded)
			}
		})
	}
}

func mustTextRequest(t *testing.T, method, target, body string) *http.Request {
	t.Helper()
	r, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTextReadAndEditShareLimit(t *testing.T) {
	f := newOperationFixture(t, map[string]any{"max_text_bytes": 4})
	coreWrite(t, f.root, "at-limit.txt", "1234")
	coreWrite(t, f.root, "over-limit.txt", "12345")
	if status, body := f.post("load_text_file", map[string]any{"file": "at-limit.txt"}); status != 200 || string(body) != "1234" {
		t.Fatalf("read at limit: %d %s", status, body)
	}
	if status, body := f.post("text_edit", map[string]any{"items": operationItems("at-limit.txt", false), "text": "4321"}); status != 200 {
		t.Fatalf("write at limit: %d %s", status, body)
	}
	if status, body := f.post("text_edit", map[string]any{"items": operationItems("at-limit.txt", false), "text": "12345"}); status != 400 {
		t.Fatalf("write above limit: %d %s", status, body)
	}
	if status, body := f.post("load_text_file", map[string]any{"file": "over-limit.txt"}); status != 413 {
		t.Fatalf("read above limit: %d %s", status, body)
	}
	if status, body := f.post("text_edit", map[string]any{"items": operationItems("over-limit.txt", false), "text": "1234"}); status != 400 {
		t.Fatalf("overwrite unreadable large source: %d %s", status, body)
	}
	got, _ := os.ReadFile(filepath.Join(f.root, "over-limit.txt"))
	if string(got) != "12345" {
		t.Fatalf("rejected large source changed: %q", got)
	}
}

func TestTextReadCancellation(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = root.WriteFile("note.txt", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err = readTextFile(ctx, root, "note.txt", 8); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled text read: %v", err)
	}
}

func TestTextEditPreservesSymlinkAndTarget(t *testing.T) {
	f := newOperationFixture(t, nil)
	coreWrite(t, f.root, "target.txt", "original target")
	link := filepath.Join(f.root, "link.txt")
	if err := os.Symlink("target.txt", link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if status, body := f.post("load_text_file", map[string]any{"file": "link.txt"}); status != 200 || string(body) != "original target" {
		t.Fatalf("readable in-root link: %d %s", status, body)
	}
	if status, body := f.post("text_edit", map[string]any{"items": operationItems("link.txt", false), "text": "replacement"}); status != 400 {
		t.Fatalf("edit replaced a symlink: %d %s", status, body)
	}
	if target, err := os.Readlink(link); err != nil || target != "target.txt" {
		t.Fatalf("rejected edit changed link: %q %v", target, err)
	}
	if body, err := os.ReadFile(filepath.Join(f.root, "target.txt")); err != nil || string(body) != "original target" {
		t.Fatalf("rejected edit changed target: %q %v", body, err)
	}
}

package gallery

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func fileAliasTargets(name string) []string {
	return []string{"/api/file?file=" + url.QueryEscape(name), "/" + strings.ReplaceAll(url.PathEscape(name), "%2F", "/")}
}

func TestFileAliasesRespectExplicitReadPermission(t *testing.T) {
	for _, authenticated := range []bool{false, true} {
		for _, allowed := range []bool{false, true} {
			t.Run(strconv.FormatBool(authenticated)+"/"+strconv.FormatBool(allowed), func(t *testing.T) {
				cfg := coreConfig(t)
				if authenticated {
					cfg.Options["username"], cfg.Options["password"] = "admin", "file-alias-owner-password"
					cfg.Users["viewer"] = map[string]any{"password": "file-alias-viewer-password", "root": "scope", "allow_file": allowed}
					coreWrite(t, cfg.Root, "scope/note.txt", "SCOPED-CONTENT")
					coreWrite(t, cfg.Root, "note.txt", "GLOBAL-CONTENT")
				} else {
					cfg.Options["allow_file"] = allowed
					coreWrite(t, cfg.Root, "note.txt", "SCOPED-CONTENT")
				}
				f := newCoreFixture(t, cfg)
				if authenticated {
					f.login("viewer", "file-alias-viewer-password")
				}
				for _, target := range fileAliasTargets("note.txt") {
					for _, method := range []string{http.MethodGet, http.MethodHead} {
						status, body, _ := f.request(method, target, nil, nil)
						want := http.StatusForbidden
						if allowed {
							want = http.StatusOK
						}
						if status != want {
							t.Fatalf("%s %s: %d, want %d: %s", method, target, status, want, body)
						}
						if method == http.MethodHead && len(body) != 0 {
							t.Fatalf("HEAD returned body for %s", target)
						}
						if method == http.MethodGet && allowed && string(body) != "SCOPED-CONTENT" {
							t.Fatalf("%s left scoped root: %s", target, body)
						}
						if !allowed && (strings.Contains(string(body), "SCOPED-CONTENT") || strings.Contains(string(body), "GLOBAL-CONTENT")) {
							t.Fatalf("denial returned contents: %s", target)
						}
					}
				}
			})
		}
	}
}

func TestFileAliasesPreserveFiltersRangesAndTargets(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "file-alias-owner-password"
	cfg.Users["viewer"] = map[string]any{"password": "file-alias-viewer-password", "root": "scope", "allow_file": true, "files_exclude": "^secret[.]txt$", "dirs_exclude": "^private(?:/|$)"}
	for name, body := range map[string]string{"scope/a space.txt": "0123456789", "scope/secret.txt": "DENIED-CONTENT", "scope/private/note.txt": "DENIED-CONTENT", "outside.txt": "OUTSIDE-CONTENT"} {
		coreWrite(t, cfg.Root, name, body)
	}
	f := newCoreFixture(t, cfg)
	f.login("viewer", "file-alias-viewer-password")
	for _, target := range fileAliasTargets("a space.txt") {
		status, body, headers := f.request(http.MethodGet, target, nil, map[string]string{"Range": "bytes=2-4"})
		if status != http.StatusPartialContent || string(body) != "234" || headers.Get("Content-Range") != "bytes 2-4/10" {
			t.Fatalf("range %s: %d %q %v", target, status, body, headers)
		}
		status, body, headers = f.request(http.MethodHead, target, nil, nil)
		if status != http.StatusOK || len(body) != 0 || headers.Get("Content-Length") != "10" {
			t.Fatalf("HEAD %s: %d %q %v", target, status, body, headers)
		}
	}
	for _, name := range []string{"secret.txt", "private/note.txt", "../outside.txt"} {
		for _, target := range fileAliasTargets(name) {
			status, body, _ := f.request(http.MethodGet, target, nil, nil)
			if status == http.StatusOK || strings.Contains(string(body), "DENIED-CONTENT") || strings.Contains(string(body), "OUTSIDE-CONTENT") {
				t.Fatalf("blocked name %s: %d %q", target, status, body)
			}
		}
	}
	status, body, _ := f.request(http.MethodGet, "/a%20space.txt?file=secret.txt&resize=64", nil, nil)
	if status != http.StatusOK || string(body) != "0123456789" {
		t.Fatalf("query replaced alias target/options: %d %q", status, body)
	}
	// Permission changes apply to an existing session, including conditional reads.
	f.app.mu.Lock()
	f.app.cfg.Users["viewer"]["allow_file"] = false
	f.app.mu.Unlock()
	for _, target := range fileAliasTargets("a space.txt") {
		status, body, _ := f.request(http.MethodGet, target, nil, map[string]string{"If-None-Match": "*", "Range": "bytes=0-1"})
		if status != http.StatusForbidden {
			t.Fatalf("revoked alias %s: %d %q", target, status, body)
		}
	}
}

func TestFileAliasesRejectNonReadMethods(t *testing.T) {
	cfg := coreConfig(t)
	coreWrite(t, cfg.Root, "note.txt", "MUST-NOT-BE-SENT")
	f := newCoreFixture(t, cfg)
	for _, target := range fileAliasTargets("note.txt") {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			status, body, headers := f.request(method, target, map[string]any{}, nil)
			if status != http.StatusMethodNotAllowed || strings.Contains(string(body), "MUST-NOT-BE-SENT") {
				t.Fatalf("%s %s: %d %q", method, target, status, body)
			}
			if method == http.MethodPost && headers.Get("Allow") != "GET, HEAD" {
				t.Fatalf("wrong read-method advice: %s", headers.Get("Allow"))
			}
		}
	}
}

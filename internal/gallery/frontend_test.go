package gallery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeDocumentPublishesEffectiveUploadConcurrency(t *testing.T) {
	for _, configured := range []int{0, 1, 3, 65} {
		t.Run(fmt.Sprint(configured), func(t *testing.T) {
			cfg := coreConfig(t)
			cfg.Options["upload_concurrency"] = configured
			f := newCoreFixture(t, cfg)
			status, body, _ := f.request(http.MethodGet, "/", nil, nil)
			_, bootstrap, ok := strings.Cut(string(body), "globalThis.__GALLERY__=")
			if status != http.StatusOK || !ok {
				t.Fatalf("missing document bootstrap: %d", status)
			}
			var public map[string]any
			if err := json.NewDecoder(strings.NewReader(bootstrap)).Decode(&public); err != nil {
				t.Fatal(err)
			}
			if public["upload_concurrency"] != float64(cap(f.app.uploadSlots)) {
				t.Fatalf("client concurrency %v differs from actual slots %d", public["upload_concurrency"], cap(f.app.uploadSlots))
			}
			if public["upload_hash_worker_url"] != nativeAssetURL("/upload-hash.js") {
				t.Fatalf("missing versioned upload worker: %v", public["upload_hash_worker_url"])
			}
		})
	}
}

func TestNativeDocumentEscapesBootstrapAndUsesLocalAssets(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Root, cfg.StateDir = t.TempDir(), t.TempDir()
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := httptest.NewRecorder()
	s.nativeDocument(w, httptest.NewRequest(http.MethodGet, "/", nil), map[string]any{"username": "</script><script>alert(1)</script>", "dirs": map[string]any{}})
	body := w.Body.String()
	if strings.Contains(body, "</script><script>alert(1)") || !strings.Contains(body, `\u003c/script\u003e`) {
		t.Fatal("bootstrap string can terminate the configuration script")
	}
	for _, want := range []string{`id="gallery-app"`, `src="` + nativeAssetURL("/app.js") + `"`, "globalThis.__GALLERY__="} {
		if !strings.Contains(body, want) {
			t.Errorf("document missing %q", want)
		}
	}
	if strings.Contains(body, "https://") || strings.Contains(body, "http://") {
		t.Fatal("native application unexpectedly depends on an external asset")
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("user-specific document must not be cached")
	}
	var login bytes.Buffer
	if err := loginTemplate.Execute(&login, map[string]any{}); err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]string{"index": body, "login": login.String()} {
		for _, asset := range []string{"/app.css", "/favicon.ico", "/logo.svg", "/apple-touch-icon.png"} {
			if !strings.Contains(doc, `href="`+nativeAssetURL(asset)+`"`) {
				t.Errorf("%s page missing versioned %s link", name, asset)
			}
		}
		if !strings.Contains(doc, `src="`+nativeAssetURL("/logo.svg")+`"`) {
			t.Errorf("%s page missing versioned logo image", name)
		}
	}
}

func TestLoginPagePublishesOnlyLoginTranslations(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["lang_default"] = "en-GB"
	cfg.Options["files_exclude"] = "private-file-filter"
	dir := filepath.Join(cfg.StateDir, "lang")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for filename, content := range map[string]string{
		"en-GB.json": `{"translations":{"用户名":"Account <name>","其他":"private-translation"},"name":"private-language-metadata"}`,
		"sv.json":    `{"密码":"Lösenord","登录":"</script><script>unexpected()</script>"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, filename), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f := newCoreFixture(t, cfg)
	status, body, _ := f.request(http.MethodGet, "/?login", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("login returned %d", status)
	}
	html := string(body)
	for _, text := range []string{`lang="en-GB"`, "<title>Gallery · Sign in</title>", ">Password</label>", ">Account &lt;name&gt;</label>", "Lösenord", `\u003c/script\u003e`} {
		if !strings.Contains(html, text) {
			t.Errorf("login missing %q", text)
		}
	}
	for _, text := range []string{"private-file-filter", "private-translation", "private-language-metadata", "__GALLERY__", "</script><script>unexpected()"} {
		if strings.Contains(html, text) {
			t.Errorf("login exposed %q", text)
		}
	}
}

func TestNativeAssetsCachingAndMethods(t *testing.T) {
	s := &Server{}
	for _, name := range []string{"/app.js", "/upload-hash.js", "/app.css", "/logo.svg", "/logo.png", "/favicon.ico", "/apple-touch-icon.png"} {
		w := httptest.NewRecorder()
		if !s.serveNativeAsset(w, httptest.NewRequest(http.MethodGet, name, nil)) || w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Fatalf("missing embedded asset %s", name)
		}
		if !strings.Contains(w.Header().Get("Cache-Control"), "no-cache") {
			t.Errorf("unversioned %s must be revalidated", name)
		}
		digest := sha256.Sum256(w.Body.Bytes())
		url := fmt.Sprintf("%s?v=%x", name, digest[:12])
		if got := nativeAssetURL(name); got != url {
			t.Errorf("asset URL %q does not identify content of %s", got, name)
		}
		versioned := httptest.NewRecorder()
		s.serveNativeAsset(versioned, httptest.NewRequest(http.MethodGet, url, nil))
		if versioned.Code != http.StatusOK || !bytes.Equal(versioned.Body.Bytes(), w.Body.Bytes()) || !strings.Contains(versioned.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("versioned %s must serve matching immutable bytes", name)
		}
		outdated := httptest.NewRecorder()
		s.serveNativeAsset(outdated, httptest.NewRequest(http.MethodGet, name+"?v=obsolete", nil))
		if outdated.Code != http.StatusNotFound || outdated.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("obsolete URL for %s must not cache new bytes", name)
		}
		r := httptest.NewRequest(http.MethodGet, name, nil)
		r.Header.Set("If-None-Match", w.Header().Get("ETag"))
		cached := httptest.NewRecorder()
		s.serveNativeAsset(cached, r)
		if cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
			t.Fatal("matching asset ETag should return 304")
		}
		post := httptest.NewRecorder()
		s.serveNativeAsset(post, httptest.NewRequest(http.MethodPost, name, nil))
		if post.Code != http.StatusMethodNotAllowed {
			t.Fatal("assets should reject mutation methods")
		}
	}
	if s.serveNativeAsset(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/arbitrary.js", nil)) {
		t.Fatal("native asset handler claimed an arbitrary gallery filename")
	}
}

func TestNativeDocumentIncludesOnlyTrustedStateCustomization(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Root, cfg.StateDir = t.TempDir(), t.TempDir()
	for _, dir := range []string{"css", "js", "include"} {
		if err := os.Mkdir(filepath.Join(cfg.StateDir, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"css/custom.css": ":root{--accent:green}", "js/custom.js": "window.customLoaded=true", "include/head.html": "<meta name=gallery-custom content=yes>", "include/footer.html": "<footer id=custom-footer>Custom footer</footer>"} {
		if err := os.WriteFile(filepath.Join(cfg.StateDir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := httptest.NewRecorder()
	s.nativeDocument(w, httptest.NewRequest(http.MethodGet, "/", nil), map[string]any{})
	for _, want := range []string{"/_gallery_custom/css/custom.css", "/_gallery_custom/js/custom.js", "<meta name=gallery-custom content=yes>", "<footer id=custom-footer>"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("trusted customization missing %q", want)
		}
	}
}

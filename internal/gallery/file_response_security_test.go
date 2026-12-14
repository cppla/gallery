package gallery

import (
	"bytes"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestFileResponseIsolatesUntrustedDocuments(t *testing.T) {
	s := mediaTestServer(t)
	for ext, ct := range map[string]string{
		".galleryxml":      "application/vnd.gallery+xml",
		".galleryimagexml": "image/gallery+xml",
		".galleryopaque":   "application/x-gallery-unknown",
	} {
		if err := mime.AddExtensionType(ext, ct); err != nil {
			t.Fatal(err)
		}
	}
	xml := []byte(`<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title>fixture</title></head><body>Generated document</body></html>`)
	for _, name := range []string{
		"document.unknown", "noextension", "document.xml", "document.rss", "document.xsl",
		"document.galleryxml", "document.galleryimagexml", "document.galleryopaque",
		"document.HTML", "document.svg", "document.php",
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(s.root.Name(), name), xml, 0600); err != nil {
				t.Fatal(err)
			}
			for _, route := range []string{"/" + url.PathEscape(name), "/api/file?file=" + url.QueryEscape(name)} {
				for _, method := range []string{http.MethodGet, http.MethodHead} {
					w := httptest.NewRecorder()
					s.ServeHTTP(w, httptest.NewRequest(method, route, nil))
					if w.Code != http.StatusOK {
						t.Fatalf("%s %s: status %d", method, route, w.Code)
					}
					assertIsolatedFileResponse(t, w, name)
					if method == http.MethodGet && !bytes.Equal(w.Body.Bytes(), xml) {
						t.Fatal("download changed file contents")
					}
					if method == http.MethodHead && w.Body.Len() != 0 {
						t.Fatal("HEAD returned a body")
					}
				}
			}
		})
	}
}

func assertIsolatedFileResponse(t *testing.T, w *httptest.ResponseRecorder, name string) {
	t.Helper()
	disposition, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != name {
		t.Fatalf("missing download disposition: %v", w.Header())
	}
	if w.Header().Get("Content-Security-Policy") != "sandbox; default-src 'none'" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing isolation headers: %v", w.Header())
	}
}

func TestFileResponseIsolationOnRangeAndRevalidation(t *testing.T) {
	s := mediaTestServer(t)
	name := "document.unknown"
	filename := filepath.Join(s.root.Name(), name)
	data := []byte("<?xml version=\"1.0\"?><document>generated fixture</document>")
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	oldETag := mediaETag(s.root.Name(), name, st, "original")
	get := func(headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/file?file="+name, nil)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		assertIsolatedFileResponse(t, w, name)
		return w
	}
	w := get(map[string]string{"If-None-Match": oldETag, "If-Modified-Since": st.ModTime().UTC().Format(http.TimeFormat)})
	if w.Code != http.StatusOK || w.Header().Get("ETag") == oldETag || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatal("validator from old response policy was reused")
	}
	if cached := get(map[string]string{"If-None-Match": w.Header().Get("ETag")}); cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
		t.Fatalf("ETag conditional response: %d", cached.Code)
	}
	if dated := get(map[string]string{"If-Modified-Since": st.ModTime().UTC().Format(http.TimeFormat)}); dated.Code != http.StatusOK || dated.Header().Get("Last-Modified") != "" {
		t.Fatalf("date-only conditional must send current data: %d", dated.Code)
	}
	w = get(map[string]string{"Range": "bytes=0-4"})
	if w.Code != http.StatusPartialContent || w.Body.String() != string(data[:5]) {
		t.Fatalf("range response: %d %q", w.Code, w.Body.String())
	}
}

func TestFileResponsePreservesPassivePreviewsAndDownloads(t *testing.T) {
	s := mediaTestServer(t)
	makeTestPNG(t, filepath.Join(s.root.Name(), "picture.png"), 2, 2)
	for name, data := range map[string][]byte{
		"note.txt":   []byte("plain text"),
		"data.json":  []byte(`{"fixture":true}`),
		"table.csv":  []byte("name,value\nfixture,1\n"),
		"movie.mp4":  []byte("0000ftypmp42fixture"),
		"music.mp3":  []byte("ID3fixture"),
		"report.pdf": []byte("%PDF-1.4\nfixture"),
	} {
		if err := os.WriteFile(filepath.Join(s.root.Name(), name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"picture.png", "note.txt", "data.json", "table.csv", "movie.mp4", "music.mp3", "report.pdf"} {
		for _, action := range []string{"file", "download"} {
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/"+action+"?file="+name, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("%s %s: status %d", action, name, w.Code)
			}
			if action == "download" {
				assertIsolatedFileResponse(t, w, name)
			} else if w.Header().Get("Content-Disposition") != "" || w.Header().Get("Content-Security-Policy") != "" {
				t.Fatalf("passive preview forced to download: %s: %v", name, w.Header())
			}
		}
	}
}

func TestFileResponseMIMEParsingFailsClosed(t *testing.T) {
	for _, ct := range []string{"", "invalid", "text/plain; charset", "text/xml; charset=utf-8", "APPLICATION/XML", "image/vendor+xml", "application/octet-stream", "text/html"} {
		if !fileNeedsDownload("fixture.unknown", ct) {
			t.Errorf("unsafe or unrecognized MIME allowed inline: %q", ct)
		}
	}
	if fileNeedsDownload("fixture.unknown", "TEXT/PLAIN; charset=utf-8") {
		t.Fatal("case-insensitive MIME with parameters rejected")
	}
	for _, ext := range []string{"HTML", "SVG", "XML", "PHP", "JS"} {
		if !fileNeedsDownload("fixture."+ext, "text/plain") {
			t.Errorf("active extension %s should force download even with passive MIME", ext)
		}
	}
}

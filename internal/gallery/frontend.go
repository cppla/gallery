package gallery

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net/http"
	"time"
)

//go:embed web/index.html web/login.html web/app.css web/app.js web/upload-hash.js web/logo.svg web/logo.png web/favicon.ico web/apple-touch-icon.png
var nativeFiles embed.FS

type nativeAsset struct {
	contentType string
	data        []byte
	version     string
}

// Index the embedded assets once. The same digest names the browser cache
// entry and validates requests to the original, unversioned URL.
var nativeAssets = func() map[string]nativeAsset {
	assets := make(map[string]nativeAsset)
	for path, contentType := range map[string]string{
		"/app.css":              "text/css; charset=utf-8",
		"/upload-hash.js":       "text/javascript; charset=utf-8",
		"/app.js":               "text/javascript; charset=utf-8",
		"/logo.svg":             "image/svg+xml",
		"/logo.png":             "image/png",
		"/favicon.ico":          "image/x-icon",
		"/apple-touch-icon.png": "image/png",
	} {
		data, err := nativeFiles.ReadFile("web" + path)
		if err != nil {
			panic(err)
		}
		hash := sha256.Sum256(data)
		assets[path] = nativeAsset{contentType: contentType, data: data, version: hex.EncodeToString(hash[:12])}
	}
	return assets
}()

func nativeAssetURL(path string) string {
	return path + "?v=" + nativeAssets[path].version
}

var nativeTemplates = template.Must(template.New("").Funcs(template.FuncMap{"assetURL": nativeAssetURL}).ParseFS(nativeFiles, "web/index.html", "web/login.html"))
var nativeTemplate = nativeTemplates.Lookup("index.html")
var loginTemplate = nativeTemplates.Lookup("login.html")

func (s *Server) nativeDocument(w http.ResponseWriter, r *http.Request, options map[string]any) {
	data, err := json.Marshal(options)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Could not load application")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = nativeTemplate.Execute(w, map[string]any{
		"Config": template.JS(data),
		"Head":   template.HTML(s.trustedInclude("include/head.html")),
		"Footer": template.HTML(s.trustedInclude("include/footer.html")),
		"CSS":    s.trustedInclude("css/custom.css") != "",
		"JS":     s.trustedInclude("js/custom.js") != "",
	})
}

func (s *Server) serveNativeAsset(w http.ResponseWriter, r *http.Request) bool {
	asset, known := nativeAssets[r.URL.Path]
	if !known {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	query := r.URL.Query()
	if query.Has("v") && query.Get("v") != asset.version {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return true
	}
	if query.Has("v") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, no-cache")
	}
	w.Header().Set("ETag", `"`+asset.version+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", asset.contentType)
	http.ServeContent(w, r, r.URL.Path[1:], time.Time{}, bytes.NewReader(asset.data))
	return true
}

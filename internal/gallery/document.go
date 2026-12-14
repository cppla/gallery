package gallery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

func toolAvailable(v string) bool {
	if v == "" {
		return false
	}
	_, err := exec.LookPath(v)
	return err == nil
}

func (s *Server) uploadScope(r *http.Request) string {
	scope := sha256.Sum256([]byte(state(r).Username + "\x00" + s.fs(r).Name()))
	return hex.EncodeToString(scope[:])
}

// Scoped browser reads must still belong to the account and library that
// opened the page. The session cookie can change in a different tab.
func (s *Server) matchesPageScope(w http.ResponseWriter, r *http.Request) bool {
	scope := r.Header.Get("X-Gallery-Scope")
	// Native images, video, PDF viewers and downloads cannot set a header.
	// Keep public links and ordinary file aliases independent of page state.
	switch r.URL.Path {
	case "/api/file", "/api/preview", "/api/download", "/api/download_dir_zip":
		scope = r.URL.Query().Get("page_scope")
	}
	if scope == "" {
		return true
	}
	if scope != s.uploadScope(r) {
		w.Header().Set("X-Gallery-Scope-Changed", "1")
		writeJSON(w, http.StatusConflict, map[string]any{"success": false, "code": "scope_changed", "error": "Account or library changed; reload the page"})
		return false
	}
	// Signal a same-account sign-in on a scoped read. Only /api/session
	// supplies the new credentials and the client never replays a write.
	if r.Method == http.MethodPost && state(r).Authenticated && r.Header.Get("X-Gallery-CSRF") != "" && !s.validCSRF(r, nil) {
		w.Header().Set("X-Gallery-Session-Changed", "1")
	}
	return true
}

// Share links refer to the deployment's library. Convert to the current
// account's relative path before applying its normal file and directory rules.
func relativeSharedPath(root, name string) (string, bool) {
	if name == root {
		return "", true
	}
	if root != "" {
		var ok bool
		if name, ok = strings.CutPrefix(name, root+"/"); !ok {
			return "", false
		}
	}
	return name, name != "." && fs.ValidPath(name)
}

func (s *Server) document(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("login") && !state(r).Authenticated {
		s.loginPage(w, r, http.StatusOK, nil)
		return
	}
	accountRoot, err := s.accountRootPath(r)
	if err != nil {
		fail(w, 500, "could not resolve account root")
		return
	}
	sharePrefix := publicPath(accountRoot)
	query := r.URL.Query()
	start, sharedPhoto := s.strOpt(r, "start_path"), ""
	invalid := false
	if query.Has("photo") {
		start = ""
		if rel, ok := relativeSharedPath(sharePrefix, query.Get("photo")); ok && rel != "" {
			start = publicPath(path.Dir(rel))
			if s.allowed(r, "file") && s.allowed(r, "files") {
				if name, e := s.path(r, rel); e == nil {
					sharedPhoto = name
				}
			}
		}
	} else if query.Has("album") {
		rel, ok := relativeSharedPath(sharePrefix, query.Get("album"))
		if ok && s.allowed(r, "files") {
			start = rel
		} else {
			start, invalid = "", true
		}
	} else if query.Has("dir") {
		start = query.Get("dir")
	}
	root, err := s.directoryData(r, "", false)
	if err != nil {
		fail(w, 500, "could not read root directory")
		return
	}
	dirs := map[string]any{"": root}
	if start != "" {
		if d, e := s.directoryData(r, start, false); e != nil {
			invalid = true
		} else {
			dirs[start] = d
		}
	}
	options := cloneMap(state(r).Options)
	for _, k := range []string{"root", "password", "files_include", "files_exclude", "dirs_include", "dirs_exclude", "ffmpeg_path", "imagemagick_path", "cache_key", "allow_anonymous_write", "session_hours", "max_request_bytes", "max_extract_bytes", "max_extract_files", "max_text_bytes", "media_concurrency", "media_timeout_seconds"} {
		delete(options, k)
	}
	rs := state(r)
	computed := map[string]any{
		"allow_file": s.allowed(r, "file"), "allow_files": s.allowed(r, "files"),
		"magnet_download_enabled": s.allowed(r, "magnet_add"),
		"photo_share_root":        sharePrefix, "shared_photo": sharedPhoto,
		"start_path": start, "query_path_invalid": invalid, "dirs": dirs, "is_logged_in": rs.Authenticated, "username": rs.Username, "has_public_login": true, "session_token": rs.Token, "version": Version,
		"upload_concurrency":     cap(s.uploadSlots),
		"upload_hash_worker_url": nativeAssetURL("/upload-hash.js"),
		"resumable_uploads":      rs.Authenticated, "upload_scope": s.uploadScope(r), "deployment_admin": s.deploymentAdmin(r),
		"revision": Revision, "build_time": BuildTime,
		"ffmpeg": toolAvailable(s.strOpt(r, "ffmpeg_path")), "imagemagick": toolAvailable(s.strOpt(r, "imagemagick_path")), "pdf_preview": toolAvailable("pdftoppm"), "supports_zip": true, "can_write": rs.Authenticated || s.boolOpt(r, "allow_anonymous_write"),
		"lang_custom": s.customLanguages(), "watermark_files": s.customFiles("watermark"), "custom_previews": s.customPreviews(), "audio_files": s.customFiles("audio"),
	}
	if s.intOpt(r, "upload_max_filesize") == 0 {
		computed["upload_max_filesize"] = s.intOpt(r, "max_request_bytes")
	}
	for k, v := range computed {
		options[k] = v
	}
	s.nativeDocument(w, r, options)
}
func (s *Server) trustedInclude(name string) string {
	rt, e := os.OpenRoot(s.stateDir)
	if e != nil {
		return ""
	}
	defer rt.Close()
	f, e := rt.Open(name)
	if e != nil {
		return ""
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return ""
	}
	b, e := rt.ReadFile(name)
	if e != nil {
		return ""
	}
	return string(b)
}
func (s *Server) customFiles(dir string) []string {
	out := []string{}
	rt, e := os.OpenRoot(s.stateDir)
	if e != nil {
		return out
	}
	defer rt.Close()
	f, e := rt.Open(dir)
	if e != nil {
		return out
	}
	defer f.Close()
	entries, e := f.ReadDir(-1)
	if e != nil {
		return out
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && !strings.HasPrefix(entry.Name(), ".") {
			out = append(out, "/_gallery_custom/"+dir+"/"+url.PathEscape(entry.Name()))
		}
	}
	return out
}
func (s *Server) customPreviews() any {
	m := map[string]string{}
	for _, f := range s.customFiles("previews") {
		name := path.Base(f)
		m[strings.TrimSuffix(name, path.Ext(name))] = f
	}
	if len(m) == 0 {
		return false
	}
	return m
}
func (s *Server) customLanguages() any {
	m := map[string]any{}
	entries, _ := os.ReadDir(filepath.Join(s.stateDir, "lang"))
	for _, entry := range entries {
		if path.Ext(entry.Name()) == ".json" {
			var v any
			if json.Unmarshal([]byte(s.trustedInclude("lang/"+entry.Name())), &v) == nil {
				m[strings.TrimSuffix(entry.Name(), ".json")] = v
			}
		}
	}
	if len(m) == 0 {
		return false
	}
	return m
}
func (s *Server) serveCustom(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/_gallery_custom/")
	parts := strings.Split(name, "/")
	if len(parts) != 2 || strings.HasPrefix(parts[1], ".") {
		http.NotFound(w, r)
		return
	}
	switch parts[0] {
	case "css", "js", "watermark", "previews", "audio":
	default:
		http.NotFound(w, r)
		return
	}
	rt, e := os.OpenRoot(s.stateDir)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer rt.Close()
	f, e := rt.Open(name)
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

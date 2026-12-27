package gallery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Item struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
}
type operationItem struct {
	Item
	Version string `json:"version,omitempty"`
}
type Params map[string]any

// ParseForm buffers URL-encoded bodies. Keep its budget independent of the
// much larger request limit used by streaming multipart uploads.
const maxFormBytes int64 = 16 << 20

func (p Params) String(k string) string { return stringValue(p[k]) }
func (p Params) operationItems() ([]operationItem, error) {
	b, e := json.Marshal(p["items"])
	if e != nil {
		return nil, e
	}
	var a []operationItem
	if e = json.Unmarshal(b, &a); e != nil || len(a) == 0 {
		return nil, errors.New("non-empty items array required")
	}
	return a, nil
}

type session struct {
	Username, Token string
	Expires         time.Time
	Generation      uint64
}
type loginAttempt struct {
	Count int
	Until time.Time
}
type requestState struct {
	FS                   *os.Root
	Options              map[string]any
	Username, Token      string
	Authenticated, Basic bool
}
type ctxKey struct{}
type Server struct {
	cfg             Config
	root            *os.Root
	stateDir        string
	cacheDir        string
	mu              sync.RWMutex
	opMu            sync.Mutex
	sessions        map[string]session
	attempts        map[string]loginAttempt
	generation      uint64
	media           *mediaScheduler
	uploadSlots     chan struct{}
	uploadReceipts  uploadReceipts
	downloads       *downloadResources
	zipTickets      selectionTickets
	cacheStore      *mediaCacheStore
	resumable       *resumableUploads
	magnets         *magnetQueue
	maintenanceStop chan struct{}
	maintenanceDone chan struct{}
	closeOnce       sync.Once
	closeErr        error
	authKey         []byte
	authSlots       chan struct{}
	authCleanupAt   time.Time
	authSuccesses   map[string]authSuccess
}

func NewServer(c Config) (*Server, error) {
	var e error
	c.Root, e = filepath.Abs(c.Root)
	if e != nil {
		return nil, e
	}
	c.StateDir, e = filepath.Abs(c.StateDir)
	if e != nil {
		return nil, e
	}
	defaults := defaultOptions()
	for k, v := range DefaultConfig().Options {
		defaults[k] = v
	}
	for k, v := range c.Options {
		defaults[k] = v
	}
	c.Options = defaults
	if c.Users == nil {
		c.Users = map[string]map[string]any{}
	}
	if e = validateConfig(c); e != nil {
		return nil, e
	}
	if e = os.MkdirAll(c.Root, 0750); e != nil {
		return nil, e
	}
	if e = os.MkdirAll(c.StateDir, 0700); e != nil {
		return nil, e
	}
	c.Root, e = filepath.EvalSymlinks(c.Root)
	if e != nil {
		return nil, e
	}
	c.StateDir, e = filepath.EvalSymlinks(c.StateDir)
	if e != nil {
		return nil, e
	}
	if e = validateConfig(c); e != nil {
		return nil, e
	}
	rt, e := os.OpenRoot(c.Root)
	if e != nil {
		return nil, e
	}
	s := &Server{cfg: c, root: rt, stateDir: c.StateDir, cacheDir: filepath.Join(c.Root, filepath.FromSlash(mediaCacheDirectory)), sessions: map[string]session{}, attempts: map[string]loginAttempt{}}
	s.authKey = make([]byte, 32)
	if _, e = rand.Read(s.authKey); e != nil {
		rt.Close()
		return nil, fmt.Errorf("initialize authentication key: %w", e)
	}
	s.authSlots = make(chan struct{}, 4)
	s.authSuccesses = make(map[string]authSuccess)
	if e = s.loadRuntime(); e != nil {
		rt.Close()
		return nil, e
	}
	if e = validateConfig(s.cfg); e != nil {
		rt.Close()
		return nil, e
	}
	archiveLimit := s.operationLimit(&http.Request{}, "max_zip_uncompressed", 4<<30)
	if s.downloads, e = newDownloadResources(s.stateDir, archiveLimit); e != nil {
		rt.Close()
		return nil, e
	}
	s.hashPasswords()
	n := int(intValue(c.Options["media_concurrency"]))
	if n < 1 || n > 8 {
		n = 2
	}
	s.media = newMediaScheduler(n, mediaQueueCapacity, mediaQueueWait)
	uploads := int(intValue(s.cfg.Options["upload_concurrency"]))
	if uploads < 1 || uploads > 64 {
		uploads = 4
	}
	s.uploadSlots = make(chan struct{}, uploads)
	s.resumable = newResumableUploads()
	ageHours := max(0, min(s.intOpt(&http.Request{}, "cache_max_age_hours"), int64(87600)))
	s.cacheStore, e = newPersistentMediaCacheStore(rt, s.intOpt(&http.Request{}, "cache_max_bytes"), time.Duration(ageHours)*time.Hour)
	if e != nil {
		rt.Close()
		return nil, e
	}

	if libtorrentAvailable() || toolAvailable("aria2c") {
		engine := &magnetDownloader{cache: s.cacheStore.root, routers: magnetDHTRouters}
		s.magnets, e = newMagnetQueue(s, engine.transfer)
		if e != nil {
			slog.Error("magnet download queue unavailable", "error", e)
		}
	}
	s.startMaintenance()
	return s, nil
}

// Stop background users before closing the root descriptor.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		if s.magnets != nil {
			s.magnets.close()
		}
		if s.maintenanceStop != nil {
			close(s.maintenanceStop)
			<-s.maintenanceDone
		}
		if s.cacheStore != nil {
			s.cacheStore.Close()
		}
		s.closeErr = s.root.Close()
	})
	return s.closeErr
}
func (s *Server) startMaintenance() {
	s.maintenanceStop, s.maintenanceDone = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(s.maintenanceDone)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-s.maintenanceStop:
				return
			case now := <-ticker.C:
				s.zipTickets.expire(now)
				if s.opMu.TryLock() {
					s.uploadReceipts.expire(now)
					s.opMu.Unlock()
				}
				if err := s.cleanupResumableUploads(); err != nil {
					slog.Warn("upload maintenance could not finish")
				}
				r := &http.Request{}
				if s.boolOpt(r, "trash_enabled") {
					if err := s.cleanupTrashRoot(r); err != nil {
						slog.Warn("recycle bin maintenance could not finish")
					}
				}
			}
		}
	}()
}
func state(r *http.Request) *requestState {
	v, _ := r.Context().Value(ctxKey{}).(*requestState)
	return v
}
func (s *Server) fs(r *http.Request) *os.Root {
	if st := state(r); st != nil && st.FS != nil {
		return st.FS
	}
	return s.root
}

func (s *Server) accountRootPath(r *http.Request) (string, error) {
	rel, err := filepath.Rel(s.root.Name(), s.fs(r).Name())
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", errors.New("invalid account root")
	}
	return filepath.ToSlash(rel), nil
}
func (s *Server) opt(r *http.Request, k string) any {
	if st := state(r); st != nil {
		return st.Options[k]
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Options[k]
}
func (s *Server) boolOpt(r *http.Request, k string) bool  { return boolValue(s.opt(r, k)) }
func (s *Server) strOpt(r *http.Request, k string) string { return stringValue(s.opt(r, k)) }
func (s *Server) intOpt(r *http.Request, k string) int64  { return intValue(s.opt(r, k)) }
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"success": false, "error": msg})
}
func randomID() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}

func (s *Server) path(r *http.Request, raw string) (string, error) {
	if raw == "/" {
		raw = ""
	}
	if strings.ContainsAny(raw, "\x00\\") || strings.HasPrefix(raw, "/") {
		return "", errors.New("invalid relative path")
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", errors.New("parent traversal is forbidden")
		}
	}
	p := path.Clean(raw)
	if p == "" {
		p = "."
	}
	if err := s.checkPathName(r, p); err != nil {
		return "", err
	}
	current, err := s.physicalPath(r, p)
	if err != nil {
		return "", err
	}
	if info, err := s.fs(r).Stat(p); err == nil {
		if err = s.checkFilters(r, p, info.IsDir()); err != nil {
			return "", err
		}
		if current != p {
			if err = s.checkFilters(r, current, info.IsDir()); err != nil {
				return "", err
			}
		}
	}
	return p, nil
}
func (s *Server) checkPathName(r *http.Request, p string) error {
	if p == "." {
		return nil
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return errors.New("protected path")
		}
		for _, protected := range []string{"_files", "_filesconfig.php", "index.php", "config.php", "gallery.json", "runtime.json"} {
			// SimpleFold includes Unicode case aliases such as long s (ſ),
			// which lowercasing alone misses on case-insensitive filesystems.
			// Apply this to proposed names too, before an entry exists.
			if strings.EqualFold(part, protected) {
				return errors.New("protected path")
			}
		}
	}
	return nil
}
func (s *Server) checkFilters(r *http.Request, p string, isDir bool) error {
	if p == "." {
		return nil
	}
	checks := map[string][]string{}
	dir := p
	if !isDir {
		dir = path.Dir(p)
		checks["files_include"] = []string{path.Base(p)}
		checks["files_exclude"] = []string{path.Base(p)}
	}
	// A denied ancestor also denies descendants, including direct URLs and ZIPs.
	for d := dir; d != "." && d != ""; d = path.Dir(d) {
		checks["dirs_include"] = append(checks["dirs_include"], d)
		checks["dirs_exclude"] = append(checks["dirs_exclude"], d)
	}
	for key, values := range checks {
		if expr := s.strOpt(r, key); expr != "" {
			re, e := regexp.Compile(expr)
			if e != nil {
				return errors.New("invalid filter configuration")
			}
			for _, value := range values {
				matched := re.MatchString(value)
				if (strings.HasSuffix(key, "include") && !matched) || (strings.HasSuffix(key, "exclude") && matched) {
					return errors.New("excluded path")
				}
			}
		}
	}
	return nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	r, requestLog := beginRequestAudit(r)
	r = withPathPolicyCache(r)
	beforeResponse := guardUnreadRequestBody(w, r)
	audit := &responseAudit{ResponseWriter: w, beforeWriteHeader: beforeResponse}
	w = audit
	w.Header().Set("X-Request-ID", requestLog.id)
	targets := map[string]any{}
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("request panic", "error", fmt.Sprint(rec))
			fail(w, 500, "internal server error")
		}
		if audit.writeFailed {
			recordAuditIncompleteResponse(r)
		}
		user := requestLog.username
		if rs := state(r); rs != nil {
			if user == "" {
				user = auditText(rs.Username, maxUsernameBytes)
			}
		}
		status := audit.status
		if status == 0 {
			status = 200
		}
		fields := []any{"method", auditText(r.Method, 32), "path", auditText(r.URL.Path, auditMaxFieldBytes), "username", user, "peer_ip", remoteIP(r), "status", status, "bytes", audit.bytes, "targets", targets, "duration_ms", time.Since(started).Milliseconds()}
		if len(r.Method) > 32 || len(r.URL.Path) > auditMaxFieldBytes {
			fields = append(fields, "request_fields_truncated", true)
		}
		slog.Info("request", append(fields, requestLog.fields(status)...)...)
	}()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	if r.URL.Path == "/healthz" {
		writeJSON(w, 200, map[string]any{"status": "ok", "version": Version})
		return
	}
	if s.serveNativeAsset(w, r) {
		return
	}
	if r.URL.Path == "/api/version" {
		writeJSON(w, 200, map[string]any{"version": Version, "revision": Revision, "build_time": BuildTime, "service": "gallery"})
		return
	}

	if r.Method != "GET" && r.Method != "HEAD" && r.Method != "POST" {
		w.Header().Set("Allow", "GET, HEAD, POST")
		fail(w, 405, "method not allowed")
		return
	}
	// A navigation or embedded resource must never revoke or replace a
	// session. Reject safe-method logout requests before creating auth state.
	if r.URL.Path == "/logout" && r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(w, http.StatusMethodNotAllowed, "logout requires POST")
		return
	}
	action := ""
	if strings.HasPrefix(r.URL.Path, "/api/") {
		action = strings.TrimPrefix(r.URL.Path, "/api/")
	}
	if (r.Method == "POST" || isMutation(action)) && !sameOrigin(r) {
		fail(w, 403, "cross-origin request rejected")
		return
	}
	sessionID, sess, cookie := s.session(r)
	rs, closer := s.authorize(w, r, sess)
	if closer != nil {
		defer closer.Close()
	}
	if rs == nil {
		return
	}
	loginRequired := !rs.Authenticated && s.authRequired()
	document := r.URL.Path == "/" || r.URL.Path == "/index.html"
	customAsset := strings.HasPrefix(r.URL.Path, "/_gallery_custom/")
	fileAlias := action == "" && !document && !customAsset && r.URL.Path != "/logout"
	servesDocument := document
	if loginRequired && fileAlias {
		switch r.Header.Get("Sec-Fetch-Dest") {
		case "", "document", "frame", "iframe":
			servesDocument = true
		}
	}
	if cookie != nil {
		// Only bootstrap CSRF state for callers that will receive its token.
		// A background response can arrive after a different tab signs in.
		bootstrap := action == "login" || (action == "session" && r.URL.Query().Get("probe") != "1") || (action == "ping" && !loginRequired)
		if servesDocument || bootstrap {
			http.SetCookie(w, cookie)
		} else {
			rs.Token = ""
		}
	}
	r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, rs))
	if rs.Authenticated {
		recordAuditAuthenticated(r, rs.Username)
	}
	if r.URL.Path == "/api/session" {
		session := map[string]any{"csrf_token": rs.Token, "authenticated": rs.Authenticated, "username": rs.Username}
		if rs.Authenticated {
			session["upload_scope"] = s.uploadScope(r)
		}
		writeJSON(w, 200, session)
		return
	}
	if r.URL.Path == "/logout" {
		s.logout(w, r)
		return
	}
	if action == "login" {
		s.login(w, r, sessionID)
		return
	}
	if loginRequired {
		if servesDocument {
			s.loginPage(w, r, http.StatusOK, nil)
		} else {
			fail(w, 401, "login required")
		}
		return
	}
	if customAsset {
		s.serveCustom(w, r)
		return
	}
	// Ordinary file URLs are aliases of the file action, so they must pass the
	// same method and permission gates before reaching the file handler.
	if fileAlias {
		action = "file"
	}
	if action == "" {
		s.document(w, r)
		return
	}
	getActions := map[string]bool{"cache_stats": true, "file": true, "download": true, "download_dir_zip": true, "download_selection_zip": true, "preview": true, "tests": true}
	selectionForm := action == "download_selection_zip" && r.Method == http.MethodPost
	if !selectionForm && getActions[action] != (r.Method == "GET" || r.Method == "HEAD") {
		if getActions[action] {
			w.Header().Set("Allow", "GET, HEAD")
		} else if action == "trash_empty" {
			w.Header().Set("Allow", "POST")
		}
		fail(w, 405, "invalid method for action")
		return
	}
	max := s.intOpt(r, "max_request_bytes")
	if max <= 0 {
		max = 1 << 30
	}
	r.Body = http.MaxBytesReader(w, r.Body, max)
	p := Params{}
	if fileAlias {
		// Preserve the alias target and its original no-query-options behavior;
		// a query string must not replace the file named by the URL path.
		p["file"] = strings.TrimPrefix(r.URL.Path, "/")
	} else if !selectionForm {
		for k, v := range r.URL.Query() {
			if len(v) > 0 {
				p[k] = v[0]
			}
		}
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if selectionForm && mediaType != "application/x-www-form-urlencoded" {
		fail(w, http.StatusUnsupportedMediaType, "Submit the download selection as a URL-encoded form")
		return
	}
	if r.Method == "POST" && mediaType != "multipart/form-data" && action != "upload_chunk" {
		body, err := readOrdinaryParams(w, r, min(max, maxFormBytes))
		if err != nil {
			message := "invalid form request"
			if mediaType == "application/json" {
				message = "invalid JSON request"
			}
			ordinaryBodyError(w, err, message)
			return
		}
		for k, v := range body {
			p[k] = v
		}
	}
	targets = auditTargets(p)
	switch action {
	case "files", "files_stream", "dirs", "search_subalbums", "load_text_file", "file_metadata",
		"file", "preview", "download", "download_dir_zip":
		if !s.matchesPageScope(w, r) {
			return
		}
	}
	if !s.allowed(r, action) {
		fail(w, 403, action+" not allowed")
		return
	}
	if (isMutation(action) || selectionForm) && !rs.Basic && !s.validCSRF(r, p) {
		fail(w, 403, "invalid CSRF token; reload the page")
		return
	}
	switch action {
	case "magnet_add", "magnet_list", "magnet_cancel", "magnet_retry", "magnet_delete", "magnet_pause", "magnet_resume":
		s.handleMagnet(w, r, action, p)
	case "cache_stats":
		s.handleCacheStats(w, r)
	case "trash_list", "trash_restore", "trash_delete", "trash_empty":
		s.handleTrash(w, r, action, p)
	case "upload_init", "upload_status", "upload_chunk", "upload_complete", "upload_cancel", "upload_ack":
		s.handleResumable(w, r, action, p)
	case "files", "files_stream", "file_metadata", "search_subalbums", "dirs", "load_text_file":
		s.handleBrowse(w, r, action, p)
	case "file", "download", "preview":
		s.handleFile(w, r, action, p)
	case "upload", "delete", "rename", "new_file", "new_folder", "copy", "move", "duplicate", "text_edit", "zip", "unzip", "get_downloadables", "download_dir_zip", "download_selection_zip":
		s.handleOperation(w, r, action, p)
	case "ping":
		writeJSON(w, 200, map[string]any{"username": rs.Username, "session_token": rs.Token})
	case "settings", "tests", "clean_cache", "tasks":
		s.handleAdmin(w, r, action, p)
	default:
		fail(w, 400, "invalid action")
	}
}
func sameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, e := url.Parse(origin)
		return e == nil && u.Host == r.Host && (u.Scheme == "http" || u.Scheme == "https")
	}
	return true
}
func isMutation(a string) bool {
	switch a {
	case "magnet_add", "magnet_cancel", "magnet_retry", "magnet_delete", "magnet_pause", "magnet_resume":
		return true
	case "upload_init", "upload_status", "upload_chunk", "upload_complete", "upload_cancel", "upload_ack", "trash_restore", "trash_delete", "trash_empty", "upload", "delete", "rename", "new_file", "new_folder", "copy", "move", "duplicate", "text_edit", "zip", "unzip", "settings", "tasks", "clean_cache":
		return true
	}
	return false
}
func (s *Server) allowed(r *http.Request, a string) bool {
	switch a {
	case "magnet_add", "magnet_list", "magnet_cancel", "magnet_retry", "magnet_delete", "magnet_pause", "magnet_resume":
		return s.magnets != nil && s.deploymentAdmin(r) && s.allowed(r, "upload")
	}
	if a == "cache_stats" {
		return s.deploymentAdmin(r)
	}
	if strings.HasPrefix(a, "trash_") {
		return state(r).Authenticated && s.boolOpt(r, "allow_delete") && !s.boolOpt(r, "demo_mode") && s.boolOpt(r, "trash_enabled")
	}
	if a == "upload_init" || a == "upload_status" || a == "upload_chunk" || a == "upload_complete" || a == "upload_cancel" || a == "upload_ack" {
		return state(r).Authenticated && s.boolOpt(r, "allow_upload") && !s.boolOpt(r, "demo_mode")
	}
	// The streaming and metadata routes expose the same files as the legacy
	// directory API and must respect any explicit denial of that API.
	if a == "files_stream" || a == "file_metadata" || a == "search_subalbums" {
		a = "files"
	}
	rs := state(r)
	if isMutation(a) {
		if s.boolOpt(r, "demo_mode") {
			return false
		}
		if !rs.Authenticated && !s.boolOpt(r, "allow_anonymous_write") {
			return false
		}
	}
	if a == "settings" || a == "tests" || a == "tasks" {
		key := "allow_" + a
		return rs.Authenticated && s.boolOpt(r, key)
	}
	if strings.Contains(a, "download") && !s.boolOpt(r, "allow_download") {
		return false
	}
	if a == "get_downloadables" || a == "download_dir_zip" || a == "download_selection_zip" {
		return s.boolOpt(r, "allow_mass_download")
	}
	if v := s.opt(r, "allow_"+a); v != nil {
		return boolValue(v)
	}
	return true
}

func (s *Server) deploymentAdmin(r *http.Request) bool {
	rs := state(r)
	if rs == nil || !rs.Authenticated {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return rs.Username == stringValue(s.cfg.Options["username"])
}

package gallery

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const longPasswordPrefix = "$gallery-sha256-bcrypt$"

func passwordMatch(stored, provided string) bool {
	if stored == "" || provided == "" {
		return false
	}
	if strings.HasPrefix(stored, longPasswordPrefix) {
		digest := sha256.Sum256([]byte(provided))
		return bcrypt.CompareHashAndPassword([]byte(strings.TrimPrefix(stored, longPasswordPrefix)), []byte(hex.EncodeToString(digest[:]))) == nil
	}
	if strings.HasPrefix(stored, "$2") {
		return bcrypt.CompareHashAndPassword([]byte(stored), []byte(provided)) == nil
	}
	return subtle.ConstantTimeCompare([]byte(stored), []byte(provided)) == 1
}
func hashPassword(v any) any {
	p := stringValue(v)
	if p == "" {
		return v
	}
	encoded := strings.TrimPrefix(p, longPasswordPrefix)
	if _, err := bcrypt.Cost([]byte(encoded)); err == nil {
		return v
	}
	prefix := ""
	if len(p) > 72 {
		digest := sha256.Sum256([]byte(p))
		p = hex.EncodeToString(digest[:])
		prefix = longPasswordPrefix
	}
	b, err := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	if err != nil {
		return ""
	}
	return prefix + string(b)
}

const (
	maxAuthenticatedSessions = 10000
	maxSessionsPerAccount    = 32
	maxAuthRecords           = 10000
	anonymousSessionLifetime = 30 * time.Minute
	authBudgetWindow         = time.Second
	// JSON may encode one password byte as six bytes (for example \u0001),
	// and forms add percent encoding. Keep the login body bounded while
	// allowing every valid 64 KiB credential plus the small login envelope.
	maxLoginBodyBytes = 512 << 10
)

// Only successful verifications are cached. Keys are process-secret HMACs, so
// neither passwords nor an offline password verifier are retained in this map.
type authSuccess struct {
	Username   string
	Verifier   [sha256.Size]byte
	Generation uint64
}

// Warm only the exact account whose stored verifier matches this password.
// A pre-hashed configuration value cannot be treated as a usable password.
func (s *Server) warmConfiguredPasswordLocked(user, plain string) {
	if plain == "" {
		return
	}
	if _, err := bcrypt.Cost([]byte(strings.TrimPrefix(plain, longPasswordPrefix))); err == nil {
		return
	}
	name, stored := s.exactCredentialLocked(user)
	if name == "" || stored == "" || !passwordMatch(stored, plain) {
		return
	}
	key := s.credentialKey(name, stored, plain)
	if _, exists := s.authSuccesses[key]; exists || len(s.authSuccesses) < maxAuthRecords {
		s.authSuccesses[key] = authSuccess{Username: name, Verifier: sha256.Sum256([]byte(stored)), Generation: s.generation}
	}
}

// Settings changes revoke account identities and verifiers that changed. A
// cache entry for an unchanged credential stays valid across unrelated settings
// changes, so anonymous traffic cannot force its owner back onto the guess lane.
func (s *Server) refreshAuthCacheLocked() {
	for key, cached := range s.authSuccesses {
		name, stored := s.exactCredentialLocked(cached.Username)
		if name != cached.Username || stored == "" || sha256.Sum256([]byte(stored)) != cached.Verifier {
			delete(s.authSuccesses, key)
			continue
		}
		cached.Generation = s.generation
		s.authSuccesses[key] = cached
	}
}

func (s *Server) hashPasswords() {
	hashAndWarm := func(user string, opts map[string]any) {
		plain := stringValue(opts["password"])
		opts["password"] = hashPassword(plain)
		s.warmConfiguredPasswordLocked(user, plain)
	}
	hashAndWarm(stringValue(s.cfg.Options["username"]), s.cfg.Options)
	for user, opts := range s.cfg.Users {
		hashAndWarm(user, opts)
	}
}
func (s *Server) authRequired() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return stringValue(s.cfg.Options["username"]) != ""
}

// caller holds s.mu for reading or writing.
func (s *Server) storedCredentialLocked(user string) (string, string) {
	identity := usernameIdentity(user)
	if u := stringValue(s.cfg.Options["username"]); u != "" && usernameIdentity(u) == identity {
		return u, stringValue(s.cfg.Options["password"])
	}
	for u, opts := range s.cfg.Users {
		if usernameIdentity(u) == identity {
			return u, stringValue(opts["password"])
		}
	}
	return "", ""
}

// Cache maintenance must not resolve aliases into a different account. The
// caller holds s.mu; user is the exact stored configuration key.
func (s *Server) exactCredentialLocked(user string) (string, string) {
	if user == "" {
		return "", ""
	}
	if user == stringValue(s.cfg.Options["username"]) {
		return user, stringValue(s.cfg.Options["password"])
	}
	if opts, exists := s.cfg.Users[user]; exists {
		return user, stringValue(opts["password"])
	}
	return "", ""
}
func (s *Server) credentials(user, pass string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	name, stored := s.storedCredentialLocked(user)
	return name, name != "" && passwordMatch(stored, pass)
}

// Tuple encoding and domain separation prevent ambiguity between usernames,
// passwords, generations, anonymous cookies and CSRF tokens.
func (s *Server) authMAC(domain string, values ...string) string {
	mac := hmac.New(sha256.New, s.authKey)
	var size [8]byte
	for _, value := range append([]string{domain}, values...) {
		// Preserve raw bytes: JSON string encoding would normalize invalid
		// UTF-8 passwords from Basic Auth into the same replacement character.
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		_, _ = mac.Write(size[:])
		_, _ = mac.Write([]byte(value))
	}
	return hex.EncodeToString(mac.Sum(nil))
}
func (s *Server) credentialKey(user, stored, pass string) string {
	return s.authMAC("credential-cache-v1", user, stored, pass)
}

func (s *Server) anonymousSession(cookie string, now time.Time, generation uint64) (session, bool) {
	if len(cookie) > 256 {
		return session{}, false
	}
	parts := strings.Split(cookie, ".")
	if len(parts) != 6 || parts[0] != "anon" || parts[1] != "v1" || len(parts[4]) != 64 || len(parts[5]) != 64 {
		return session{}, false
	}
	expires, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return session{}, false
	}
	gen, err := strconv.ParseUint(parts[3], 10, 64)
	if err != nil || gen != generation || expires <= now.Unix() || expires > now.Add(anonymousSessionLifetime).Unix() {
		return session{}, false
	}
	payload := strings.Join(parts[:5], ".")
	if !hmac.Equal([]byte(parts[5]), []byte(s.authMAC("anonymous-cookie-v1", payload))) {
		return session{}, false
	}
	return session{Token: s.authMAC("anonymous-csrf-v1", payload), Expires: time.Unix(expires, 0), Generation: generation}, true
}
func (s *Server) session(r *http.Request) (string, session, *http.Cookie) {
	now := time.Now()
	s.mu.RLock()
	generation := s.generation
	if c, e := r.Cookie("gallery_session"); e == nil {
		if v, ok := s.sessions[c.Value]; ok && v.Username != "" && v.Expires.After(now) && v.Generation == generation {
			s.mu.RUnlock()
			return c.Value, v, nil
		}
		if v, ok := s.anonymousSession(c.Value, now, generation); ok {
			s.mu.RUnlock()
			return c.Value, v, nil
		}
	}
	s.mu.RUnlock()
	// Anonymous login/CSRF state is signed and self-contained. Creating it
	// cannot allocate a server-side session or evict an authenticated user.
	payload := strings.Join([]string{"anon", "v1", strconv.FormatInt(now.Add(anonymousSessionLifetime).Unix(), 10), strconv.FormatUint(generation, 10), randomID()}, ".")
	id := payload + "." + s.authMAC("anonymous-cookie-v1", payload)
	v := session{Token: s.authMAC("anonymous-csrf-v1", payload), Expires: now.Add(anonymousSessionLifetime), Generation: generation}
	cookie := &http.Cookie{Name: "gallery_session", Value: id, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: int(anonymousSessionLifetime.Seconds())}
	return id, v, cookie
}
func (s *Server) authorize(w http.ResponseWriter, r *http.Request, sess session) (*requestState, *os.Root) {
	user := sess.Username
	basic := false
	authGeneration := sess.Generation
	if r.Header.Get("Authorization") != "" {
		u, p, ok := r.BasicAuth()
		if !ok {
			fail(w, 401, "invalid credentials")
			return nil, nil
		}
		recordAuditAttempt(r, u)
		var status int
		user, authGeneration, status = s.authenticate(r, u, p)
		if status != http.StatusOK {
			if status == http.StatusUnauthorized {
				w.Header().Set("WWW-Authenticate", `Basic realm="Gallery", charset="UTF-8"`)
			}
			fail(w, status, authenticationFailure(w, status).English)
			return nil, nil
		}
		recordAuditAuthenticated(r, user)
		basic = true
	}
	s.mu.RLock()
	if user != "" && authGeneration != s.generation {
		s.mu.RUnlock()
		fail(w, 401, "credentials changed; sign in again")
		return nil, nil
	}
	opts := cloneMap(s.cfg.Options)
	userOpts := cloneMap(s.cfg.Users[user])
	defaultName := stringValue(s.cfg.Options["username"])
	s.mu.RUnlock()
	subUser := user != "" && usernameIdentity(user) != usernameIdentity(defaultName)
	if subUser {
		// Named users start read-only. Administrative and write permissions must
		// be granted to that user, rather than inherited from the administrator.
		for _, a := range []string{"all", "upload", "delete", "rename", "new_folder", "new_file", "duplicate", "text_edit", "zip", "unzip", "move", "copy", "settings", "tasks", "tests"} {
			opts["allow_"+a] = false
		}
		opts["clean_cache_allow_manual"] = false
		for k, v := range userOpts {
			if deploymentOption(k) {
				continue
			}
			switch k {
			case "state_dir", "storage_path", "assets", "assets_dir", "ffmpeg_path", "imagemagick_path", "listen", "max_request_bytes", "media_concurrency", "media_timeout_seconds", "allow_anonymous_write":
				continue
			}
			opts[k] = v
		}
	}
	if boolValue(opts["allow_all"]) {
		for _, a := range []string{"upload", "delete", "rename", "new_folder", "new_file", "duplicate", "text_edit", "zip", "unzip", "move", "copy", "download", "mass_download", "mass_copy_links"} {
			opts["allow_"+a] = true
		}
	}
	if subUser {
		// An explicit per-user denial takes precedence over allow_all.
		for k, v := range userOpts {
			if strings.HasPrefix(k, "allow_") && !boolValue(v) {
				opts[k] = false
			}
		}
	}
	if user == "" && !boolValue(opts["allow_anonymous_write"]) {
		for _, a := range []string{"upload", "delete", "rename", "new_folder", "new_file", "duplicate", "text_edit", "zip", "unzip", "move", "copy", "settings", "tasks"} {
			opts["allow_"+a] = false
		}
	}
	rs := &requestState{FS: s.root, Options: opts, Username: user, Token: sess.Token, Authenticated: user != "", Basic: basic}
	var sub *os.Root
	if user != "" && user != defaultName {
		if root := stringValue(userOpts["root"]); root != "" && root != "." {
			if filepath.IsAbs(root) {
				if !inside(s.cfg.Root, root) {
					fail(w, 403, "user root outside configured root")
					return nil, nil
				}
				root, _ = filepath.Rel(s.cfg.Root, root)
			}
			validated, e := s.path(r, root)
			if e != nil {
				fail(w, 403, "invalid user root")
				return nil, nil
			}
			sub, e = s.root.OpenRoot(validated)
			if e != nil {
				fail(w, 403, "user root unavailable")
				return nil, nil
			}
			rs.FS = sub
		}
	}
	return rs, sub
}
func (s *Server) validCSRF(r *http.Request, p Params) bool {
	tok := r.Header.Get("X-Gallery-CSRF")
	if tok == "" {
		tok = p.String("session_token")
	}
	if tok == "" {
		tok = p.String("token")
	}
	return tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(state(r).Token)) == 1
}
func remoteIP(r *http.Request) string {
	h, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		return r.RemoteAddr
	}
	return h
}
func (s *Server) cleanAuthLocked(now time.Time) {
	if now.Before(s.authCleanupAt) {
		return
	}
	s.authCleanupAt = now.Add(time.Minute)
	for k, v := range s.attempts {
		if !v.Until.After(now) {
			delete(s.attempts, k)
		}
	}
}

// Reserve both budgets atomically. These count different password guesses too;
// changing a password or spoofing X-Forwarded-For cannot reset either budget.
// A short replenishing window replaces the old shared five-minute IP lockout.
func (s *Server) takeAuthBudgetLocked(peer string, now time.Time) bool {
	keys := [2]string{"global", "peer:" + peer}
	limits := [2]int{32, 8}
	values := [2]loginAttempt{}
	for i, key := range keys {
		v := s.attempts[key]
		if !v.Until.After(now) {
			v = loginAttempt{Until: now.Add(authBudgetWindow)}
		}
		if v.Count >= limits[i] {
			return false
		}
		values[i] = v
	}
	// At most 32 new peers per second can consume expensive work. In normal
	// use periodic cleanup stays well below this guard; never grow unbounded.
	if _, exists := s.attempts[keys[1]]; !exists && len(s.attempts) >= maxAuthRecords {
		return false
	}
	for i, key := range keys {
		values[i].Count++
		s.attempts[key] = values[i]
	}
	return true
}

// Successful credentials bypass the failure/verification budget via a secret
// HMAC cache. A stranger behind the same proxy cannot lock out a known valid
// password. Uncached verifications have bounded rate, concurrency and wait.
func (s *Server) authenticate(r *http.Request, user, pass string) (string, uint64, int) {
	if len(user) > maxUsernameBytes || pass == "" || len(pass) > maxPasswordBytes {
		return "", 0, http.StatusUnauthorized
	}
	now := time.Now()
	s.mu.Lock()
	s.cleanAuthLocked(now)
	name, stored := s.storedCredentialLocked(user)
	generation := s.generation
	key := s.credentialKey(name, stored, pass)
	if v, ok := s.authSuccesses[key]; ok && v.Generation == generation && v.Username == name && v.Verifier == sha256.Sum256([]byte(stored)) {
		s.mu.Unlock()
		return name, generation, http.StatusOK
	}
	if !s.takeAuthBudgetLocked(remoteIP(r), now) {
		s.mu.Unlock()
		return "", generation, http.StatusTooManyRequests
	}
	s.mu.Unlock()
	// Unknown users share the same short budget and error status as existing
	// users, but do not require an expensive bcrypt comparison.
	if name == "" || stored == "" {
		return "", generation, http.StatusUnauthorized
	}
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case s.authSlots <- struct{}{}:
		defer func() { <-s.authSlots }()
	case <-r.Context().Done():
		return "", generation, http.StatusServiceUnavailable
	case <-timer.C:
		return "", generation, http.StatusServiceUnavailable
	}
	if r.Context().Err() != nil {
		return "", generation, http.StatusServiceUnavailable
	}
	if !passwordMatch(stored, pass) {
		return "", generation, http.StatusUnauthorized
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	currentName, currentStored := s.storedCredentialLocked(user)
	if generation != s.generation || currentName != name || currentStored != stored {
		return "", generation, http.StatusUnauthorized
	}
	if len(s.authSuccesses) < maxAuthRecords {
		s.authSuccesses[key] = authSuccess{Username: name, Verifier: sha256.Sum256([]byte(stored)), Generation: generation}
	}
	return name, generation, http.StatusOK
}
func authenticationFailure(w http.ResponseWriter, status int) loginLabel {
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "1")
		return loginLabel{Chinese: "登录请求繁忙，请稍后重试", English: "authentication busy; retry shortly"}
	}
	return loginLabel{Chinese: "用户名或密码错误", English: "invalid username or password"}
}
func (s *Server) login(w http.ResponseWriter, r *http.Request, oldID string) {
	if r.Method != "POST" {
		s.loginPage(w, r, http.StatusOK, nil)
		return
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	p, err := readOrdinaryParams(w, r, maxLoginBodyBytes)
	if err != nil {
		ordinaryBodyError(w, err, "invalid request")
		return
	}
	recordAuditAttempt(r, p.String("username"))
	reject := func(status int, message loginLabel) {
		if mediaType == "application/x-www-form-urlencoded" && p.String("error_format") == "html" {
			s.loginPage(w, r, status, &message)
			return
		}
		fail(w, status, message.English)
	}
	if !s.validCSRF(r, p) {
		reject(http.StatusForbidden, loginLabel{Chinese: "登录表单已失效，请重试", English: "invalid CSRF token"})
		return
	}
	name, generation, status := s.authenticate(r, p.String("username"), p.String("password"))
	if status != http.StatusOK {
		reject(status, authenticationFailure(w, status))
		return
	}
	s.mu.Lock()
	if generation != s.generation {
		s.mu.Unlock()
		reject(http.StatusUnauthorized, loginLabel{Chinese: "登录凭据已更改，请重新登录", English: "credentials changed; sign in again"})
		return
	}
	now := time.Now()
	accountSessions := 0
	for k, v := range s.sessions {
		if !v.Expires.After(now) || v.Generation != generation {
			delete(s.sessions, k)
			continue
		}
		if v.Username == name {
			accountSessions++
		}
	}
	old, replacing := s.sessions[oldID]
	// Credential verification and session creation have different budgets:
	// valid Basic credentials must remain usable, but one account must not
	// consume the entire shared session table. Only rotating a session already
	// belonging to this account avoids creating another slot for that account.
	if accountSessions >= maxSessionsPerAccount && !(replacing && old.Username == name) {
		s.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		reject(http.StatusTooManyRequests, loginLabel{Chinese: "此账户的登录数量已达上限，请先退出另一个会话", English: "account session capacity reached; sign out of another session"})
		return
	}
	// A re-login rotates its own slot. New logins cannot evict somebody else's
	// valid session, even when the authenticated-session quota is reached.
	if len(s.sessions) >= maxAuthenticatedSessions && !replacing {
		s.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		reject(http.StatusServiceUnavailable, loginLabel{Chinese: "登录会话数量已达上限，请稍后重试", English: "session capacity reached; retry later"})
		return
	}
	hours := intValue(s.cfg.Options["session_hours"])
	if hours < 1 || hours > 168 {
		hours = 12
	}
	delete(s.sessions, oldID)
	id := randomID()
	v := session{Username: name, Token: randomID(), Expires: now.Add(time.Duration(hours) * time.Hour), Generation: generation}
	s.sessions[id] = v
	s.mu.Unlock()
	recordAuditAuthenticated(r, name)
	http.SetCookie(w, &http.Cookie{Name: "gallery_session", Value: id, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: int(time.Until(v.Expires).Seconds())})
	if mediaType == "application/json" {
		writeJSON(w, 200, map[string]any{"success": true, "username": name, "session_token": v.Token})
	} else {
		http.Redirect(w, r, "/"+galleryReturnQuery(r), http.StatusSeeOther)
	}
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if !state(r).Basic && !s.validCSRF(r, nil) {
		fail(w, http.StatusForbidden, "invalid CSRF token")
		return
	}
	s.mu.Lock()
	if c, e := r.Cookie("gallery_session"); e == nil {
		delete(s.sessions, c.Value)
	}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "gallery_session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

type loginLabel struct {
	Chinese string            `json:"zh"`
	English string            `json:"en"`
	Custom  map[string]string `json:"custom,omitempty"`
}

func (l loginLabel) Text(language string) string {
	if v := l.Custom[language]; v != "" {
		return v
	}
	if strings.HasPrefix(language, "en") {
		return l.English
	}
	return l.Chinese
}

func (s *Server) loginLabels(problem *loginLabel) map[string]*loginLabel {
	labels := map[string]*loginLabel{
		"tagline":  {Chinese: "你的文件 · 你的空间", English: "Your files · Your space"},
		"username": {Chinese: "用户名", English: "Username"},
		"password": {Chinese: "密码", English: "Password"},
		"submit":   {Chinese: "登录", English: "Sign in"},
		"note":     {Chinese: "登录以访问你的文件", English: "Sign in to access your files"},
	}
	if problem != nil {
		labels["error"] = problem
	}
	languages, _ := s.customLanguages().(map[string]any)
	for code, raw := range languages {
		dict, _ := raw.(map[string]any)
		if nested, ok := dict["translations"].(map[string]any); ok {
			dict = nested
		}
		for _, label := range labels {
			if value, ok := dict[label.Chinese].(string); ok && value != "" {
				if label.Custom == nil {
					label.Custom = make(map[string]string)
				}
				label.Custom[code] = value
			}
		}
	}
	return labels
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request, status int, problem *loginLabel) {
	language := s.strOpt(r, "lang_default")
	if language == "" {
		language = "zh"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = loginTemplate.Execute(w, map[string]any{
		"Token": state(r).Token, "Action": "/api/login" + galleryReturnQuery(r), "Username": r.PostForm.Get("username"),
		"Language": language, "Labels": s.loginLabels(problem),
	})
}

func galleryReturnQuery(r *http.Request) string {
	query := r.URL.Query()
	if query.Get("trash") == "1" {
		return "?trash=1"
	}
	for _, key := range []string{"photo", "album", "dir"} {
		if query.Has(key) {
			return "?" + url.Values{key: {query.Get(key)}}.Encode()
		}
	}
	return ""
}

package gallery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type runtimeConfig struct {
	Options map[string]any            `json:"options"`
	Users   map[string]map[string]any `json:"users"`
}

func (s *Server) loadRuntime() error {
	data, e := os.ReadFile(filepath.Join(s.stateDir, "runtime.json"))
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if e == nil {
		var cfg runtimeConfig
		if e = json.Unmarshal(data, &cfg); e != nil {
			return fmt.Errorf("runtime config: %w", e)
		}
		for k, v := range cfg.Options {
			if !deploymentOption(k) {
				s.cfg.Options[k] = v
			}
		}
		if cfg.Users != nil && !s.cfg.usersFromEnvironment {
			s.cfg.Users = cfg.Users
		}
	}
	for k, v := range s.cfg.optionOverrides {
		s.cfg.Options[k] = v
	}
	for k, v := range s.cfg.credentialOverrides {
		s.cfg.Options[k] = v
	}
	return nil
}

// Compare JSON values rather than Go concrete types: JSON round trips turn
// integer settings into float64, but must not turn true into 1 or "true".
func sameSettingValue(a, b any) bool {
	left, le := json.Marshal(a)
	right, re := json.Marshal(b)
	return le == nil && re == nil && bytes.Equal(left, right)
}
func (s *Server) persistLocked() error {
	b, e := json.MarshalIndent(runtimeConfig{s.cfg.Options, s.cfg.Users}, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(s.stateDir, ".runtime-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(name, filepath.Join(s.stateDir, "runtime.json"))
}
func validUsername(v string) bool {
	return validCredentialUsername(v) && usernameIdentity(v) != usernameIdentity("default") && !strings.ContainsAny(v, "/\\\x00\n\r") && !strings.HasPrefix(v, ".")
}

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request, a string, p Params) {
	switch a {
	case "settings":
		s.settings(w, r, p)
	case "tests":
		writeJSON(w, 200, map[string]any{"success": true, "backend": "go", "version": Version, "root_accessible": true, "state_outside_root": true})
	case "clean_cache", "tasks":
		if a == "clean_cache" && !s.boolOpt(r, "clean_cache_allow_manual") && !s.boolOpt(r, "allow_tasks") {
			fail(w, 403, "manual cache cleaning disabled")
			return
		}
		n, e := s.cleanCache(boolValue(p["test"]))
		if e != nil {
			fail(w, 500, "could not clean cache")
			return
		}
		writeJSON(w, 200, map[string]any{"success": true, "removed": n, "dry_run": boolValue(p["test"]), "task": "clean_cache"})
	}
}
func (s *Server) settings(w http.ResponseWriter, r *http.Request, p Params) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if boolValue(p["load"]) {
		out := map[string]any{"default": cloneMap(s.cfg.Options)}
		for u, v := range s.cfg.Users {
			out[u] = cloneMap(v)
		}
		writeJSON(w, 200, out)
		return
	}
	username, newName := p.String("username"), p.String("new_name")
	if s.cfg.usersFromEnvironment && (!boolValue(p["is_default"]) || boolValue(p["remove"])) {
		fail(w, 400, "users are managed by deployment environment")
		return
	}
	if boolValue(p["is_default"]) && boolValue(p["remove"]) {
		fail(w, 400, "cannot remove global settings")
		return
	}
	if !boolValue(p["is_default"]) && !validUsername(username) {
		fail(w, 400, "invalid username")
		return
	}
	// Stage changes on independent maps so persistence failures do not leave half-applied permissions.
	options := cloneMap(s.cfg.Options)
	users := map[string]map[string]any{}
	for k, v := range s.cfg.Users {
		users[k] = cloneMap(v)
	}
	data := map[string]any{}
	var configuredPassword string
	if boolValue(p["remove"]) {
		if _, ok := users[username]; !ok {
			fail(w, 404, "user not found")
			return
		}
		delete(users, username)
	} else {
		var e error
		switch v := p["data"].(type) {
		case string:
			e = json.Unmarshal([]byte(v), &data)
		case map[string]any:
			data = cloneMap(v)
		default:
			e = fmt.Errorf("data must be a JSON object")
		}
		if data == nil && e == nil {
			e = fmt.Errorf("data must be a JSON object")
		}
		if e != nil {
			fail(w, 400, e.Error())
			return
		}
		for k := range data {
			if !deploymentOption(k) {
				continue
			}
			if _, ok := data[k]; ok {
				if !sameSettingValue(data[k], options[k]) {
					fail(w, 400, k+" is managed by deployment configuration")
					return
				}
				delete(data, k)
			}
		}
		if boolValue(p["is_default"]) {
			fixed := cloneMap(s.cfg.optionOverrides)
			for k, v := range s.cfg.credentialOverrides {
				fixed[k] = v
			}
			for k := range fixed {
				if _, exists := data[k]; !exists {
					continue
				}
				if k == "password" {
					if !passwordMatch(stringValue(options[k]), stringValue(data[k])) && stringValue(data[k]) != stringValue(options[k]) {
						fail(w, 400, "admin credentials are managed by deployment environment")
						return
					}
				} else if !sameSettingValue(data[k], options[k]) {
					fail(w, 400, k+" is managed by deployment environment")
					return
				}
				delete(data, k)
			}
		}
		if _, ok := data["password"]; ok {
			configuredPassword = stringValue(data["password"])
			// Validate the submitted bytes before hashing. A short stored hash
			// must not hide a password the authentication endpoint will reject.
			if len(configuredPassword) > maxPasswordBytes {
				fail(w, 400, fmt.Sprintf("password must be at most %d bytes", maxPasswordBytes))
				return
			}
			data["password"] = hashPassword(data["password"])
		}
		if boolValue(p["is_default"]) {
			if stringValue(data["root"]) != "" && stringValue(data["root"]) != stringValue(options["root"]) {
				fail(w, 400, "global root is managed by deployment configuration")
				return
			}
			merged := defaultOptions()
			for k, v := range options {
				merged[k] = v
			}
			for k, v := range data {
				merged[k] = v
			}
			options = merged
			if (stringValue(options["username"]) == "") != (stringValue(options["password"]) == "") {
				fail(w, 400, "username and password must both be configured")
				return
			}
		} else {
			if newName == "" {
				newName = username
			}
			if !validUsername(newName) {
				fail(w, 400, "invalid new username")
				return
			}
			if boolValue(p["is_new"]) || newName != username {
				if admin := stringValue(options["username"]); admin != "" && usernameIdentity(admin) == usernameIdentity(newName) {
					fail(w, 409, "username already exists")
					return
				}
				for u := range users {
					if usernameIdentity(u) == usernameIdentity(newName) {
						fail(w, 409, "username already exists")
						return
					}
				}
			}
			if !boolValue(p["is_new"]) {
				if _, ok := users[username]; !ok {
					fail(w, 404, "user not found")
					return
				}
			}
			if stringValue(data["password"]) == "" {
				fail(w, 400, "user password is required")
				return
			}
			if userRoot := stringValue(data["root"]); userRoot != "" {
				if filepath.IsAbs(userRoot) || strings.Contains(userRoot, "..") {
					fail(w, 400, "user root must be a relative directory")
					return
				}
				rt, e := s.root.OpenRoot(userRoot)
				if e != nil {
					fail(w, 400, "user root does not exist")
					return
				}
				rt.Close()
			}
			delete(users, username)
			users[newName] = data
		}
	}
	staged := s.cfg
	staged.Options, staged.Users = options, users
	if e := validateConfig(staged); e != nil {
		fail(w, 400, e.Error())
		return
	}
	oldOptions, oldUsers := s.cfg.Options, s.cfg.Users
	s.cfg.Options, s.cfg.Users = options, users
	if e := s.persistLocked(); e != nil {
		s.cfg.Options, s.cfg.Users = oldOptions, oldUsers
		fail(w, 500, "could not persist settings")
		return
	}
	s.generation++
	s.refreshAuthCacheLocked()
	if configuredPassword != "" {
		configuredUser := newName
		if boolValue(p["is_default"]) {
			configuredUser = stringValue(s.cfg.Options["username"])
		}
		s.warmConfiguredPasswordLocked(configuredUser, configuredPassword)
	}
	writeJSON(w, 200, map[string]any{"success": true, "data": data})
}
func (s *Server) cleanCache(dry bool) (int, error) {
	return s.cacheStore.clear(dry)
}

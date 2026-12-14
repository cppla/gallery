package gallery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxUsernameBytes = 100
	maxPasswordBytes = 64 << 10
)

// Credentials are limited by encoded byte length, just like authentication.
// Administrator names live in Options, so the extra named-user map-key rules
// (such as reserving "default") do not apply to existing administrator names.
func validCredentialUsername(name string) bool {
	return name != "" && len(name) <= maxUsernameBytes
}

// Config separates application settings from the directory whose files users manage.
type Config struct {
	Root                 string
	StateDir             string
	Listen               string
	ConfigPath           string
	Options              map[string]any
	credentialOverrides  map[string]any
	optionOverrides      map[string]any
	usersFromEnvironment bool
	Users                map[string]map[string]any
}

func DefaultConfig() Config {
	o := defaultOptions()
	o["allow_anonymous_write"] = false
	o["allow_settings"] = false
	o["allow_tests"] = false
	o["lang_default"] = "zh"
	o["max_request_bytes"] = int64(1 << 30)
	o["max_extract_bytes"] = int64(2 << 30)
	o["max_extract_files"] = 10000
	o["max_recursive_entries"] = 100000
	o["max_text_bytes"] = int64(8 << 20)
	o["media_max_filesize"] = int64(2 << 30)
	o["media_concurrency"] = 2
	o["media_timeout_seconds"] = 45
	o["upload_concurrency"] = 4
	o["upload_idle_timeout_seconds"] = 60
	o["session_hours"] = 12
	o["cache_max_bytes"] = int64(0)
	o["cache_max_age_hours"] = 720
	o["trash_enabled"] = true
	o["trash_retention_hours"] = 720
	o["trash_max_bytes"] = int64(0)
	o["trash_max_items"] = 10000
	o["upload_resume_max_bytes"] = int64(4 << 30)
	o["upload_resume_hours"] = 24
	return Config{Root: "./data", StateDir: "./state", Listen: "127.0.0.1:8080", Options: o, Users: map[string]map[string]any{}}
}

func LoadConfig(filename string) (Config, error) {
	c := DefaultConfig()
	c.ConfigPath = filename
	c.credentialOverrides = map[string]any{}
	c.optionOverrides = map[string]any{}
	if filename != "" {
		data, err := os.ReadFile(filename)
		if err != nil {
			return c, err
		}
		var m map[string]any
		if err = json.Unmarshal(data, &m); err != nil {
			return c, fmt.Errorf("configuration must be JSON: %w", err)
		}
		for k, v := range m {
			switch k {
			case "root":
				c.Root = stringValue(v)
			case "state_dir":
				c.StateDir = stringValue(v)
			case "listen":
				c.Listen = stringValue(v)
			case "users":
				b, _ := json.Marshal(v)
				if err = json.Unmarshal(b, &c.Users); err != nil {
					return c, fmt.Errorf("users: %w", err)
				}
			default:
				c.Options[k] = v
			}
		}
	}
	for name, target := range map[string]*string{"GALLERY_ROOT": &c.Root, "GALLERY_STATE_DIR": &c.StateDir, "GALLERY_LISTEN": &c.Listen} {
		if v, ok := os.LookupEnv(name); ok {
			*target = v
		}
	}
	// Parse known option names using their declared types, not the values in
	// the startup file. Environment strings must not silently turn a typo into
	// a permission change, and error messages must never include supplied values.
	for key, example := range DefaultConfig().Options {
		if key == "root" {
			continue
		}
		name := "GALLERY_" + strings.ToUpper(key)
		if raw, ok := os.LookupEnv(name); ok {
			value, err := parseOptionEnvironment(key, raw, example)
			if err != nil {
				return c, fmt.Errorf("%s: %s", name, err)
			}
			c.Options[key] = value
			if key == "username" || key == "password" {
				c.credentialOverrides[key] = value
			} else {
				c.optionOverrides[key] = value
			}
		}
	}
	if raw, ok := os.LookupEnv("GALLERY_USERS"); ok {
		var users map[string]map[string]any
		if err := json.Unmarshal([]byte(raw), &users); err != nil || users == nil {
			return c, errors.New("GALLERY_USERS must be a JSON object mapping usernames to settings")
		}
		c.Users = users
		c.usersFromEnvironment = true
	}
	if f := os.Getenv("GALLERY_PASSWORD_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return c, err
		}
		c.Options["password"] = trimLine(string(b))
		c.credentialOverrides["password"] = c.Options["password"]
	}
	return c, nil
}

func trimLine(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}
func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
func boolValue(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "1"
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	}
	return false
}
func intValue(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	case json.Number:
		i, _ := x.Int64()
		return i
	case string:
		i, _ := strconv.ParseInt(x, 10, 64)
		return i
	}
	return 0
}
func cloneMap(m map[string]any) map[string]any {
	r := map[string]any{}
	for k, v := range m {
		r[k] = v
	}
	return r
}
func inside(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && (rel == "." || (rel != ".." && !filepath.IsAbs(rel) && len(rel) > 0 && !(len(rel) > 3 && rel[:3] == ".."+string(os.PathSeparator))))
}

// Use the same Unicode simple-fold identity for validation and authentication.
// Lowercasing alone misses equivalences such as s/ſ and σ/ς.
func usernameIdentity(name string) string {
	return strings.Map(func(r rune) rune {
		identity := r
		for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
			if folded < identity {
				identity = folded
			}
		}
		return identity
	}, name)
}

func validateConfig(c Config) error {
	if c.Root == "" || c.StateDir == "" {
		return errors.New("root and state_dir must not be empty")
	}
	if inside(c.Root, c.StateDir) || inside(c.StateDir, c.Root) {
		return errors.New("root and state_dir must be separate, non-nested directories")
	}
	if (stringValue(c.Options["username"]) == "") != (stringValue(c.Options["password"]) == "") {
		return errors.New("username and password must both be configured")
	}
	if len(stringValue(c.Options["password"])) > maxPasswordBytes {
		return fmt.Errorf("password must be at most %d bytes", maxPasswordBytes)
	}
	if intValue(c.Options["trash_max_bytes"]) < 0 {
		return errors.New("trash_max_bytes must be non-negative")
	}
	if intValue(c.Options["cache_max_bytes"]) < 0 {
		return errors.New("cache_max_bytes must be non-negative")
	}
	seen := map[string]bool{}
	if u := stringValue(c.Options["username"]); u != "" {
		if !validCredentialUsername(u) {
			return fmt.Errorf("administrator username must be at most %d bytes", maxUsernameBytes)
		}
		seen[usernameIdentity(u)] = true
	}
	for name, opts := range c.Users {
		identity := usernameIdentity(name)
		if !validUsername(name) || seen[identity] {
			return fmt.Errorf("invalid or duplicate username: %s", name)
		}
		seen[identity] = true
		if stringValue(opts["password"]) == "" {
			return fmt.Errorf("password required for user %s", name)
		}
		if len(stringValue(opts["password"])) > maxPasswordBytes {
			return fmt.Errorf("password must be at most %d bytes", maxPasswordBytes)
		}
	}
	return nil
}

// Deployment options are only read from the process environment and startup file.
func deploymentOption(k string) bool {
	switch k {
	case "cache_max_bytes", "cache_max_age_hours", "trash_enabled", "trash_retention_hours", "trash_max_bytes", "trash_max_items", "upload_resume_max_bytes", "upload_resume_hours", "state_dir", "listen", "ffmpeg_path", "imagemagick_path", "allow_anonymous_write", "media_concurrency", "media_timeout_seconds", "upload_concurrency", "upload_idle_timeout_seconds", "image_resize_memory_limit", "image_resize_max_pixels", "max_request_bytes", "max_extract_bytes", "max_extract_files", "max_text_bytes", "max_recursive_entries", "max_zip_entries", "max_zip_uncompressed", "max_text_edit_size", "media_max_filesize", "session_hours":
		return true
	}
	return false
}

// parseOptionEnvironment validates environment values without disclosing them.
func parseOptionEnvironment(key, raw string, example any) (any, error) {
	if key == "image_resize_dimensions_allowed" && strings.HasPrefix(strings.TrimSpace(raw), "[") {
		var dimensions []int64
		if err := json.Unmarshal([]byte(raw), &dimensions); err != nil {
			return nil, errors.New("must be a comma-separated string or JSON array of positive dimensions")
		}
		out := make([]any, len(dimensions))
		for i, n := range dimensions {
			if n < 1 || n > 8192 {
				return nil, errors.New("dimensions must be between 1 and 8192")
			}
			out[i] = n
		}
		return out, nil
	}
	switch example.(type) {
	case bool:
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, errors.New("must be a boolean (true or false)")
		}
		return v, nil
	case int, int64:
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			return nil, errors.New("must be a non-negative integer")
		}
		return v, nil
	case string:
		return raw, nil
	default:
		return nil, errors.New("unsupported environment option type")
	}
}

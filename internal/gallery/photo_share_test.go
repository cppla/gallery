package gallery

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func shareOptions(t *testing.T, f *coreFixture, key, value string) map[string]any {
	t.Helper()
	status, body, _ := f.request(http.MethodGet, "/?"+key+"="+url.QueryEscape(value), nil, nil)
	_, bootstrap, ok := strings.Cut(string(body), "globalThis.__GALLERY__=")
	var options map[string]any
	if status != http.StatusOK || !ok || json.NewDecoder(strings.NewReader(bootstrap)).Decode(&options) != nil {
		t.Fatalf("missing bootstrap for %s %q: %d", key, value, status)
	}
	return options
}

func TestSharedPhotoUsesRecipientLibrary(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "test-share-admin-password"
	cfg.Users["reader"] = map[string]any{"root": "family", "password": "test-share-reader-password", "files_exclude": "private"}
	for _, name := range []string{"family/album/a.png", "family/album/private.png", "other/album/a.png"} {
		coreWrite(t, cfg.Root, name, "fixture")
	}
	f := newCoreFixture(t, cfg)
	f.login("reader", "test-share-reader-password")
	for _, tc := range []struct{ photo, dir, preview string }{
		{"family/album/a.png", "album", "album/a.png"},
		{"family/album/private.png", "album", ""},
		{"other/album/a.png", "", ""},
		{"family-other/album/a.png", "", ""},
	} {
		options := shareOptions(t, f, "photo", tc.photo)
		if options["start_path"] != tc.dir || options["shared_photo"] != tc.preview || options["photo_share_root"] != "family" {
			t.Errorf("photo %q resolved to dir=%q preview=%q share root=%q", tc.photo, options["start_path"], options["shared_photo"], options["photo_share_root"])
		}
	}
}

func TestSharedAlbumUsesRecipientLibrary(t *testing.T) {
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "test-share-admin-password"
	cfg.Users["reader"] = map[string]any{"root": "family", "password": "test-share-reader-password", "dirs_exclude": "private"}
	cfg.Users["no-list"] = map[string]any{"root": "family", "password": "test-share-no-list-password", "allow_files": false}
	for _, name := range []string{"family/trip/a.jpg", "trip/b.jpg", "family/private/c.jpg"} {
		coreWrite(t, cfg.Root, name, "fixture")
	}
	f := newCoreFixture(t, cfg)
	f.login("admin", "test-share-admin-password")
	for _, album := range []string{"", "family", "family/trip"} {
		options := shareOptions(t, f, "album", album)
		if options["query_path_invalid"] != false || options["start_path"] != album {
			t.Errorf("admin did not resolve %q to its library path", album)
		}
	}
	f.login("reader", "test-share-reader-password")
	for album, want := range map[string]string{"family": "", "family/trip": "trip"} {
		options := shareOptions(t, f, "album", album)
		if options["query_path_invalid"] != false || options["start_path"] != want {
			t.Errorf("reader did not resolve %q to %q", album, want)
		}
	}
	for _, album := range []string{"", "trip", "family-other/trip", "family/private", "family/missing", "family/trip/a.jpg"} {
		if shareOptions(t, f, "album", album)["query_path_invalid"] != true {
			t.Errorf("accepted unavailable album %q", album)
		}
	}
	f.login("no-list", "test-share-no-list-password")
	if shareOptions(t, f, "album", "family")["query_path_invalid"] != true {
		t.Error("opened a shared root album with directory listing disabled")
	}
}

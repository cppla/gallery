package gallery

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSubalbumSearchScopeAndFilters(t *testing.T) {
	c := coreConfig(t)
	c.Options["username"], c.Options["password"] = "admin", "browse-admin-password"
	c.Users["family"] = map[string]any{"password": "reader-test-password", "root": "scope", "files_exclude": "^secret", "dirs_exclude": "(^|/)blocked$", "allow_symlinks": true, "menu_recursive_symlinks": true}
	c.Users["denied"] = map[string]any{"password": "reader-test-password", "root": "scope", "allow_files": false}
	for _, name := range []string{
		"scope/选片/海边-Café.jpg", "scope/选片/2024/海边-Café.jpg", "scope/选片/2025/海边-Café.jpg",
		"scope/选片/2024/海边-Café.txt", "scope/选片/2024/preview-海边-Café.jpg",
		"scope/选片/2024/.海边-Café.jpg", "scope/选片/2024/secret海边-Café.jpg", "scope/选片/blocked/海边-Café.jpg",
		"scope/别处/海边-Café.jpg", "outside/海边-Café.jpg",
	} {
		coreWrite(t, c.Root, name, "fixture")
	}
	if err := os.Symlink("..", filepath.Join(c.Root, "scope", "选片", "2024", "循环")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../blocked", filepath.Join(c.Root, "scope", "选片", "2024", "别名")); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := Params{"dir": "选片", "query": "　ＣＡＦＥ\u0301 海边 "}
	for _, photos := range []bool{false, true} {
		p["photos_only"] = photos
		w := browseRequest(t, s, "search_subalbums", p, "family", "reader-test-password")
		if w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body.String())
		}
		var resp albumSearchResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range resp.Files {
			got = append(got, f.Path)
		}
		want := []string{"选片/2024/海边-Café.jpg", "选片/2025/海边-Café.jpg"}
		if !photos {
			want = []string{"选片/2024/海边-Café.jpg", "选片/2024/海边-Café.txt", "选片/2025/海边-Café.jpg"}
		}
		if resp.Partial || !reflect.DeepEqual(got, want) {
			t.Errorf("photos=%v: got %v, partial=%v", photos, got, resp.Partial)
		}
	}
	for _, tc := range []struct {
		user, dir, query string
		status           int
	}{
		{"denied", "选片", "海边", 403}, {"family", "../outside", "海边", 400}, {"family", "选片", "", 400}, {"", "选片", "海边", 401},
	} {
		if w := browseRequest(t, s, "search_subalbums", Params{"dir": tc.dir, "query": tc.query}, tc.user, "reader-test-password"); w.Code != tc.status {
			t.Errorf("%+v: %d", tc, w.Code)
		}
	}
}

func TestSubalbumSearchSigmaAtWordBoundary(t *testing.T) {
	f := newOperationFixture(t, nil)
	coreWrite(t, f.root, "album/ΔΡΟΜΟΣ.png", "photo")
	coreWrite(t, f.root, "album/δρομος.jpg", "photo")
	for _, query := range []string{"ΔΡΟΜΟ", "ΔΡΟΜΟΣ", "δρομος", "δρομοσ"} {
		result := f.good("search_subalbums", map[string]any{"dir": "", "query": query})
		if files := result["files"].([]any); len(files) != 2 {
			t.Fatalf("query %q: %v", query, files)
		}
	}
}

func TestSubalbumSearchBounds(t *testing.T) {
	for _, limit := range []int{10, 1000} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			c := coreConfig(t)
			c.Options["max_recursive_entries"] = limit
			for i := 0; i < albumSearchMaxResults+1; i++ {
				coreWrite(t, c.Root, fmt.Sprintf("folder/match-%03d.txt", i), "ok")
			}
			s, err := NewServer(c)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			w := browseRequest(t, s, "search_subalbums", Params{"query": "match"}, "", "")
			var resp albumSearchResponse
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || !resp.Partial || len(resp.Files) == 0 || len(resp.Files) > min(limit, albumSearchMaxResults) {
				t.Fatalf("status %d hits %d partial %v", w.Code, len(resp.Files), resp.Partial)
			}
		})
	}
}

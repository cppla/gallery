package gallery

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func pathResolutionServer(t *testing.T, options map[string]any) *Server {
	t.Helper()
	cfg := coreConfig(t)
	for key, value := range options {
		cfg.Options[key] = value
	}
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func pathResolutionLink(t *testing.T, root, name, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
		t.Fatal(err)
	}
}

func TestPhysicalPathResolvesComponentsInFilesystemOrder(t *testing.T) {
	s := pathResolutionServer(t, nil)
	root := s.root.Name()
	coreWrite(t, root, "tree/value.txt", "small test fixture")
	if err := os.Mkdir(filepath.Join(root, "tree/inner"), 0755); err != nil {
		t.Fatal(err)
	}
	pathResolutionLink(t, root, "directory-link", "tree/inner")
	pathResolutionLink(t, root, "parent-file", "directory-link/../value.txt")
	pathResolutionLink(t, root, "nested-file", "parent-file")
	pathResolutionLink(t, root, "tree/inner/relative-file", "../value.txt")
	pathResolutionLink(t, root, "dotted-file", "./tree//value.txt")
	r := httptest.NewRequest("GET", "/", nil)
	for _, name := range []string{"tree/value.txt", "parent-file", "nested-file", "tree/inner/relative-file", "dotted-file"} {
		t.Run(name, func(t *testing.T) {
			physical, err := s.physicalPath(r, name)
			if err != nil || physical != "tree/value.txt" {
				t.Fatalf("physical path = %q, %v; want tree/value.txt", physical, err)
			}
			original, err := s.root.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			resolved, err := s.root.Stat(physical)
			if err != nil || !os.SameFile(original, resolved) {
				t.Fatalf("resolution differs from filesystem: %v", err)
			}
			logical, err := s.path(r, name)
			if err != nil || logical != name {
				t.Fatalf("logical operation path changed: %q, %v", logical, err)
			}
		})
	}
}

func TestPhysicalPathRejectsInvalidTraversal(t *testing.T) {
	s := pathResolutionServer(t, nil)
	root := s.root.Name()
	coreWrite(t, root, "tree/value.txt", "small test fixture")
	for name, target := range map[string]string{
		"absolute-link": filepath.Join(root, "tree/value.txt"),
		"outside-link":  "../outside.txt",
		"loop-a":        "loop-b",
		"loop-b":        "loop-a",
		"file-child":    "tree/value.txt/child",
		"file-parent":   "tree/value.txt/../value.txt",
		"missing-up":    "missing/../tree/value.txt",
		"backslash":     `tree\value.txt`,
	} {
		pathResolutionLink(t, root, name, target)
	}
	r := httptest.NewRequest("GET", "/", nil)
	for _, name := range []string{"absolute-link", "outside-link", "loop-a", "file-child", "file-parent", "missing-up", "backslash"} {
		t.Run(name, func(t *testing.T) {
			if physical, err := s.physicalPath(r, name); err == nil {
				t.Fatalf("invalid link resolved to %q", physical)
			}
		})
	}
}

func TestResolvedPathsEnforceProtectedNamesAndFilters(t *testing.T) {
	for _, target := range []string{".metadata", "restricted"} {
		t.Run(target, func(t *testing.T) {
			s := pathResolutionServer(t, map[string]any{"dirs_exclude": `^restricted(?:/|$)`})
			root := s.root.Name()
			coreWrite(t, root, target+"/value.txt", "small test fixture")
			if err := os.Mkdir(filepath.Join(root, target, "inner"), 0755); err != nil {
				t.Fatal(err)
			}
			pathResolutionLink(t, root, "directory-link", target+"/inner")
			pathResolutionLink(t, root, "parent-directory", "directory-link/..")
			r := httptest.NewRequest("GET", "/", nil)
			for _, name := range []string{"parent-directory", "parent-directory/value.txt"} {
				if _, err := s.path(r, name); err == nil {
					t.Fatalf("protected existing path accepted: %s", name)
				}
			}
			for _, destination := range []struct {
				name  string
				isDir bool
			}{{"parent-directory/new.txt", false}, {"parent-directory/new/nested", true}} {
				if _, err := s.destinationPath(r, destination.name, destination.isDir); err == nil {
					t.Fatalf("protected future path accepted: %s", destination.name)
				}
			}
			if _, err := os.Stat(filepath.Join(root, target, "new.txt")); !os.IsNotExist(err) {
				t.Fatalf("validation created a destination: %v", err)
			}
		})
	}
}

func TestFuturePathResolutionPreservesAllowedCreation(t *testing.T) {
	s := pathResolutionServer(t, map[string]any{"dirs_exclude": `^tree/blocked(?:/|$)`})
	root := s.root.Name()
	if err := os.MkdirAll(filepath.Join(root, "tree/inner"), 0755); err != nil {
		t.Fatal(err)
	}
	pathResolutionLink(t, root, "directory-link", "tree/inner")
	pathResolutionLink(t, root, "parent-directory", "directory-link/..")
	r := httptest.NewRequest("GET", "/", nil)
	name := "parent-directory/future/nested.txt"
	physical, err := s.physicalPath(r, name)
	if err != nil || physical != "tree/future/nested.txt" {
		t.Fatalf("future path = %q, %v", physical, err)
	}
	if logical, err := s.destinationPath(r, name, false); err != nil || logical != name {
		t.Fatalf("allowed future destination rejected: %q, %v", logical, err)
	}
	if _, err := s.destinationPath(r, "parent-directory/blocked/nested.txt", false); err == nil {
		t.Fatal("excluded future physical directory accepted")
	}
}

func TestRelocatingNestedRelativeLinksPreservesTarget(t *testing.T) {
	for _, tc := range []struct {
		action string
		alias  bool
	}{{"copy", false}, {"move", false}, {"copy", true}, {"move", true}} {
		name := tc.action + "/plain destination"
		if tc.alias {
			name = tc.action + "/nested destination link"
		}
		t.Run(name, func(t *testing.T) {
			f := newOperationFixture(t, nil)
			coreWrite(t, f.root, "tree/value.txt", "nested link fixture")
			if err := os.Mkdir(filepath.Join(f.root, "tree/inner"), 0755); err != nil {
				t.Fatal(err)
			}
			if tc.alias {
				if err := os.MkdirAll(filepath.Join(f.root, "storage/nested/deep"), 0755); err != nil {
					t.Fatal(err)
				}
				pathResolutionLink(t, f.root, "destination-bridge", "storage/nested/deep")
				pathResolutionLink(t, f.root, "destination", "destination-bridge/..")
			} else {
				if err := os.Mkdir(filepath.Join(f.root, "destination"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			pathResolutionLink(t, f.root, "directory-link", "tree/inner")
			pathResolutionLink(t, f.root, "selected.txt", "directory-link/../value.txt")
			before, err := os.Stat(filepath.Join(f.root, "selected.txt"))
			if err != nil {
				t.Fatal(err)
			}
			f.good(tc.action, map[string]any{"items": operationItems("selected.txt", false), "dir": "destination"})
			after, err := os.Stat(filepath.Join(f.root, "destination/selected.txt"))
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("relocated link target changed: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(f.root, "destination/selected.txt"))
			if err != nil || string(data) != "nested link fixture" {
				t.Fatalf("relocated link content changed: %q, %v", data, err)
			}
		})
	}
}

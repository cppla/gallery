package gallery

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

const albumSearchMaxResults = 200

type albumSearchHit struct {
	Item
	Photo bool `json:"photo,omitempty"`
}

type albumSearchResponse struct {
	Files   []albumSearchHit `json:"files"`
	Partial bool             `json:"partial"`
}

// The browser already filters entries directly in the selected album.
// Only return matches underneath its child albums, with the user's rooted paths.
func (s *Server) searchSubalbums(w http.ResponseWriter, r *http.Request, p Params) {
	query := strings.TrimSpace(p.String("query"))
	if query == "" || len(query) > 1024 {
		fail(w, http.StatusBadRequest, "请输入有效的搜索词")
		return
	}
	name, root, _, err := s.openDirectory(r, p.String("dir"))
	if err != nil {
		browseError(w, err)
		return
	}
	defer root.Close()
	rootInfo, err := root.Stat()
	if err != nil {
		browseError(w, err)
		return
	}
	// Match searchableName in the browser. A word-final sigma in the query
	// can be word-internal in a filename, e.g. before the extension.
	lower := cases.Lower(language.Und, cases.HandleFinalSigma(false))
	searchName := func(text string) string {
		return strings.ReplaceAll(lower.String(norm.NFKC.String(text)), "ς", "σ")
	}
	terms := strings.Fields(searchName(query))
	photosOnly := boolValue(p["photos_only"])
	result := albumSearchResponse{Files: make([]albumSearchHit, 0)}
	remaining := s.operationLimit(r, "max_recursive_entries", 100000)
	stop := errors.New("search limit reached")
	var visit func(string, *os.File, []os.FileInfo) error
	visit = func(dir string, f *os.File, parents []os.FileInfo) error {
		for {
			entries, readErr := f.ReadDir(directoryBatchSize)
			for _, entry := range entries {
				if err := r.Context().Err(); err != nil {
					return err
				}
				if remaining <= 0 {
					return stop
				}
				remaining--
				isLink := entry.Type()&os.ModeSymlink != 0
				match := dir != name && matchesAlbumSearch(searchName(entry.Name()), terms)
				if !match && !entry.IsDir() && !isLink {
					continue
				}
				valid, err := s.path(r, path.Join(dir, entry.Name()))
				if err != nil {
					continue
				}
				st, err := s.fs(r).Stat(valid)
				if err != nil || (!st.IsDir() && !st.Mode().IsRegular()) || isCustomPreview(entry.Name(), st) {
					continue
				}
				if match && (!photosOnly || !st.IsDir()) {
					photo := !st.IsDir() && albumSearchPhoto(s.fileData(r, valid, st, false))
					if !photosOnly || photo {
						if len(result.Files) >= albumSearchMaxResults {
							return stop
						}
						result.Files = append(result.Files, albumSearchHit{Item: Item{Path: publicPath(valid), IsDir: st.IsDir()}, Photo: photo})
					}
				}
				if !st.IsDir() || (isLink && !s.boolOpt(r, "menu_recursive_symlinks")) {
					continue
				}
				if len(parents) >= 128 {
					result.Partial = true
					continue
				}
				cycle := false
				if isLink {
					for _, parent := range parents {
						if os.SameFile(parent, st) {
							cycle = true
							break
						}
					}
				}
				if cycle {
					continue
				}
				child, err := s.fs(r).Open(valid)
				if err != nil {
					result.Partial = true
					continue
				}
				err = visit(valid, child, append(parents, st))
				child.Close()
				if err != nil {
					return err
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}
	if err = visit(name, root, []os.FileInfo{rootInfo}); errors.Is(err, stop) {
		result.Partial = true
	} else if err != nil {
		browseError(w, err)
		return
	}
	sort.Slice(result.Files, func(i, j int) bool {
		return naturalLess(result.Files[i].Path, result.Files[j].Path)
	})
	writeJSON(w, http.StatusOK, result)
}

func matchesAlbumSearch(name string, terms []string) bool {
	for _, term := range terms {
		if !strings.Contains(name, term) {
			return false
		}
	}
	return true
}

func albumSearchPhoto(item map[string]any) bool {
	if item["url"] != nil {
		return false
	}
	mime, _ := item["mime"].(string)
	if strings.HasPrefix(mime, "image/") {
		return true
	}
	// Match kind() for RAW and other filenames with a generic MIME type.
	switch item["ext"] {
	case "jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "heic", "heif", "tif", "tiff", "psd", "avif", "jxl", "raw", "cr2", "nef", "dng":
		return true
	}
	return false
}

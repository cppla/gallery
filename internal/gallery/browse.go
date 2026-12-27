package gallery

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"unicode"
)

// galleryURL escapes path components independently. The files remain behind the
// same authorization and rooted filesystem checks as the JSON API.
func galleryURL(name string) string {
	if name == "." || name == "" {
		return "/"
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "/" + strings.Join(parts, "/")
}

// File links use an explicit route so names such as app.js, index.html or
// api/session cannot resolve to an application asset or endpoint instead.
func galleryFileURL(name string) string {
	return "/api/file?file=" + url.QueryEscape(publicPath(name))
}

func publicPath(name string) string {
	if name == "." {
		return ""
	}
	return name
}

func naturalLess(a, b string) bool {
	aa, bb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	for i, j := 0, 0; i < len(aa) && j < len(bb); {
		if unicode.IsDigit(aa[i]) && unicode.IsDigit(bb[j]) {
			x, y := i, j
			for i < len(aa) && unicode.IsDigit(aa[i]) {
				i++
			}
			for j < len(bb) && unicode.IsDigit(bb[j]) {
				j++
			}
			na, nb := strings.TrimLeft(string(aa[x:i]), "0"), strings.TrimLeft(string(bb[y:j]), "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			continue
		}
		if aa[i] != bb[j] {
			return aa[i] < bb[j]
		}
		i++
		j++
	}
	return len(aa) < len(bb)
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request, action string, p Params) {
	switch action {
	case "search_subalbums":
		s.searchSubalbums(w, r, p)
	case "files_stream":
		s.streamDirectory(w, r, p.String("dir"), p.String("known_version"))
	case "file_metadata":
		s.handleFileMetadata(w, r, p.String("file"))
	case "files":
		d, err := s.directoryData(r, p.String("dir"), !boolValue(p["metadata_only"]))
		if err != nil {
			browseError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, d)
	case "dirs":
		d, err := s.DirsData(r)
		if err != nil {
			browseError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, d)
	case "load_text_file":
		name, err := s.path(r, p.String("file"))
		if err != nil {
			browseError(w, err)
			return
		}
		data, st, err := readTextFile(r.Context(), s.fs(r), name, s.textLimit(r))
		if err != nil {
			switch {
			case errors.Is(err, errTextTooLarge):
				fail(w, http.StatusRequestEntityTooLarge, err.Error())
			case errors.Is(err, errTextEncoding):
				fail(w, http.StatusUnprocessableEntity, err.Error())
			default:
				browseError(w, err)
			}
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Gallery-Text-Version", textVersion(data))
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, path.Base(name), st.ModTime(), bytes.NewReader(data))
	default:
		fail(w, 400, "Unknown browse action")
	}
}

func browseError(w http.ResponseWriter, err error) {
	status, message := browseErrorResponse(err)
	fail(w, status, message)
}

func browseErrorResponse(err error) (int, string) {
	if errors.Is(err, fs.ErrNotExist) {
		return http.StatusNotFound, "File or directory not found"
	}
	if errors.Is(err, fs.ErrPermission) {
		return http.StatusForbidden, "Access denied"
	}
	return http.StatusBadRequest, "Invalid or inaccessible path"
}

// DirData returns directory metadata with entries keyed by their relative paths.
func (s *Server) DirData(r *http.Request, raw string) (map[string]any, error) {
	return s.directoryData(r, raw, true)
}

// openDirectory validates the requested root and returns only cheap directory
// properties. It never enumerates children or reads image metadata.
func (s *Server) openDirectory(r *http.Request, raw string) (string, *os.File, map[string]any, error) {
	if err := r.Context().Err(); err != nil {
		return "", nil, nil, err
	}
	name, err := s.path(r, raw)
	if err != nil {
		return "", nil, nil, err
	}
	f, err := s.fs(r).Open(name)
	if err != nil {
		return "", nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return "", nil, nil, err
	}
	if !st.IsDir() {
		f.Close()
		return "", nil, nil, errors.New("not a directory")
	}
	lst, _ := s.fs(r).Lstat(name)
	base := path.Base(name)
	if name == "." {
		base = path.Base(s.fs(r).Name())
	}
	d := map[string]any{"basename": base, "fileperms": fmt.Sprintf("%04o", st.Mode().Perm()), "filetype": "dir", "is_readable": true, "is_writeable": st.Mode().Perm()&0222 != 0, "is_link": lst != nil && lst.Mode()&os.ModeSymlink != 0, "is_dir": true, "mime": "directory", "mtime": st.ModTime().Unix(), "path": publicPath(name), "url_path": galleryURL(name)}
	// Directory identity and change time track added, removed and renamed entries.
	if tag := mediaETag(s.fs(r).Name(), name, st, "directory"); tag != "" {
		d["directory_version"] = strings.Trim(tag, `"`)
	}
	return name, f, d, nil
}

func (s *Server) directoryData(r *http.Request, raw string, loadFiles bool) (map[string]any, error) {
	name, f, d, err := s.openDirectory(r, raw)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !loadFiles {
		return d, nil
	}
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	files := map[string]any{}
	custom := map[string]string{}
	count, images := 0, 0
	var size int64
	for _, entry := range entries {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		filename := entry.Name()
		valid, err := s.path(r, path.Join(name, filename))
		if err != nil {
			continue
		}
		st, err := s.fs(r).Stat(valid)
		if err != nil || (!st.IsDir() && !st.Mode().IsRegular()) {
			continue
		}
		if isCustomPreview(filename, st) {
			if target := s.previewTarget(r, name, filename); target != "" {
				custom[target] = filename
			}
			continue
		}
		item := s.fileData(r, valid, st, true)
		if !st.IsDir() {
			count++
			size += st.Size()
		}
		if item["icon"] == "image" {
			images++
		}
		files[filename] = item
	}
	for filename, preview := range custom {
		if item, ok := files[filename].(map[string]any); ok {
			item["custom_preview"] = galleryURL(path.Join(name, preview))
		}
	}
	d["files"], d["files_count"], d["dirsize"], d["images_count"] = files, count, size, images
	return d, nil
}

func entryVersion(root, name string, st fs.FileInfo) string {
	variant := "entry"
	if !st.IsDir() && imageExtension(strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")) {
		variant = "photo"
	}
	// Moving a parent album does not replace its children. Keep their versions
	// valid when the client relocates saved picks to the confirmed destination.
	return strings.Trim(mediaETag(root, path.Base(name), st, variant), `"`)
}

// fileData is shared by the legacy listing, lightweight stream, and on-demand
// metadata route so file types, MIME sniffing, and URL shortcuts stay consistent.
// Callers must validate name and stat the file under the request's rooted FS.
func (s *Server) fileData(r *http.Request, name string, st fs.FileInfo, loadMetadata bool) map[string]any {
	filename := path.Base(name)
	lst, _ := s.fs(r).Lstat(name)
	isLink := lst != nil && lst.Mode()&os.ModeSymlink != 0
	ext := ""
	filetype := "dir"
	var filesize int64
	var mt any = "directory"
	if !st.IsDir() {
		ext = strings.TrimPrefix(strings.ToLower(path.Ext(filename)), ".")
		filetype = "file"
		filesize = st.Size()
		if isJPEGFilenameAlias(ext) {
			mt = "image/jpeg"
		} else {
			mt = mime.TypeByExtension(path.Ext(filename))
		}
	}
	item := map[string]any{"basename": filename, "ext": ext, "fileperms": fmt.Sprintf("%04o", st.Mode().Perm()), "filetype": filetype, "filesize": filesize, "is_readable": true, "is_writeable": st.Mode().Perm()&0222 != 0, "is_link": isLink, "is_dir": st.IsDir(), "mtime": st.ModTime().Unix(), "path": publicPath(name), "url_path": galleryURL(name), "mime": mt}
	if !st.IsDir() {
		item["url_path"] = galleryFileURL(name)
	}
	if !st.IsDir() && (s.boolOpt(r, "get_mime_type") || ext == "" || ext == "ts") {
		if file, err := s.fs(r).Open(name); err == nil {
			item["mime"] = fileMIME(file, filename)
			file.Close()
		}
	}
	if !st.IsDir() && imageExtension(ext) {
		item["icon"] = "image"
		// Reuse the source identity from Stat without opening or decoding the photo.
		if version := entryVersion(s.fs(r).Name(), name, st); version != "" {
			item["image_version"] = version
		}
		if loadMetadata {
			if md := s.imageMetadata(r, name, st); md != nil {
				item["image"] = md
				if sizes, ok := md["panorama_resized"]; ok {
					item["panorama_resized"] = sizes
				}
				if m, ok := md["mime"]; ok {
					item["mime"] = m
				}
			}
		}
	} else {
		// Saved picks and conditional operations need an identity even for
		// accounts that can organize or view files but cannot delete them.
		if version := entryVersion(s.fs(r).Name(), name, st); version != "" {
			item["entry_version"] = version
		}
	}
	if ext == "url" {
		if remote := s.urlShortcut(r, name); remote != "" {
			item["url"] = remote
			u, _ := url.Parse(remote)
			ext := strings.TrimPrefix(strings.ToLower(path.Ext(u.Path)), ".")
			if ext == "webm" || ext == "m4v" || ext == "mp4" || ext == "m3u8" {
				item["ext"] = ext
				item["url_path"] = remote
			}
		}
	}
	return item
}

// DirsData returns a flat depth-first directory tree.
func (s *Server) DirsData(r *http.Request) (any, error) {
	result := []any{}
	maxDepth := int(s.intOpt(r, "menu_max_depth"))
	if maxDepth <= 0 || maxDepth > 100 {
		maxDepth = 100
	}
	var visit func(string, int, []fs.FileInfo) error
	visit = func(name string, depth int, parents []fs.FileInfo) error {
		if len(result) > 50000 {
			return errors.New("directory menu exceeds limit")
		}
		if err := r.Context().Err(); err != nil {
			return err
		}
		valid, err := s.path(r, name)
		if err != nil {
			return nil
		}
		st, err := s.fs(r).Stat(valid)
		if err != nil || !st.IsDir() {
			return nil
		}
		for _, p := range parents {
			if os.SameFile(p, st) {
				return nil
			}
		}
		if depth > 0 || s.boolOpt(r, "menu_load_all") {
			d, err := s.directoryData(r, valid, s.boolOpt(r, "menu_load_all"))
			if err != nil {
				return nil
			}
			result = append(result, d)
		}
		if depth >= maxDepth {
			return nil
		}
		if lst, err := s.fs(r).Lstat(valid); err == nil && lst.Mode()&os.ModeSymlink != 0 && !s.boolOpt(r, "menu_recursive_symlinks") {
			return nil
		}
		f, err := s.fs(r).Open(valid)
		if err != nil {
			return nil
		}
		entries, err := f.ReadDir(-1)
		f.Close()
		if err != nil {
			return nil
		}
		type directory struct {
			name  string
			mtime int64
		}
		dirs := []directory{}
		for _, e := range entries {
			// ReadDir already knows ordinary file types. Directory navigation
			// need not resolve and stat every photo merely to discard it.
			if !e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				continue
			}
			if strings.HasPrefix(e.Name(), "_files") {
				continue
			}
			p := path.Join(valid, e.Name())
			if _, err := s.path(r, p); err != nil {
				continue
			}
			if st, err := s.fs(r).Stat(p); err == nil && st.IsDir() {
				dirs = append(dirs, directory{p, st.ModTime().Unix()})
			}
		}
		sorting := s.strOpt(r, "menu_sort")
		sort.SliceStable(dirs, func(i, j int) bool {
			if strings.HasPrefix(sorting, "date") && dirs[i].mtime != dirs[j].mtime {
				if strings.HasSuffix(sorting, "desc") {
					return dirs[i].mtime > dirs[j].mtime
				}
				return dirs[i].mtime < dirs[j].mtime
			}
			if strings.HasSuffix(sorting, "desc") {
				return naturalLess(dirs[j].name, dirs[i].name)
			}
			return naturalLess(dirs[i].name, dirs[j].name)
		})
		for _, d := range dirs {
			if err := visit(d.name, depth+1, append(parents, st)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(".", 0, nil); err != nil {
		return nil, err
	}
	return result, nil
}

func fileMIME(f *os.File, name string) string {
	buf := make([]byte, 512)
	n, _ := f.ReadAt(buf, 0)
	detected := http.DetectContentType(buf[:n])
	if t := mime.TypeByExtension(strings.ToLower(path.Ext(name))); t != "" && (strings.HasPrefix(detected, "text/") || detected == "application/octet-stream") {
		return t
	}
	return detected
}

func isPreviewImage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".svg":
		return true
	}
	return false
}

// Only regular image entries use the custom-cover naming convention. Ordinary
// preview-prefixed files and directories remain visible and manageable. Orphan
// cover images remain hidden, matching the established custom-cover behavior.
func isCustomPreview(name string, info fs.FileInfo) bool {
	return info.Mode().IsRegular() && strings.HasPrefix(name, "preview-") && isPreviewImage(name)
}

func isJPEGFilenameAlias(ext string) bool {
	return ext == "jfif" || ext == "jpe"
}

func imageExtension(ext string) bool {
	return isJPEGFilenameAlias(ext) || strings.Contains(",gif,jpg,jpeg,jpc,jp2,jpx,jb2,png,psd,bmp,tiff,tif,wbmp,xbm,ico,webp,avif,svg,heic,heif,dng,", ","+ext+",")
}

func (s *Server) urlShortcut(r *http.Request, name string) string {
	f, err := s.fs(r).Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(strings.ToLower(line), "url=") {
			v := strings.TrimSpace(line[4:])
			u, err := url.Parse(v)
			if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil {
				return v
			}
		}
	}
	return ""
}

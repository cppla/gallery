package gallery

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func uploadNamedData(t *testing.T, f *coreFixture, directory, name, relative string, content []byte) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(content); err != nil {
		t.Fatal(err)
	}
	if relative != "" {
		if err = writer.WriteField("relativePath", relative); err != nil {
			t.Fatal(err)
		}
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequest("POST", f.server.URL+"/api/upload?dir="+url.QueryEscape(directory), &body)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", writer.FormDataContentType())
	r.Header.Set("X-Gallery-CSRF", f.token)
	response, err := f.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	result := resumeJSON(t, response.StatusCode, data, http.StatusOK)
	if result["path"] != directory+"/"+relative {
		t.Fatalf("upload changed filename: %v", result)
	}
}

func TestUploadedFilenamesRoundTripThroughArchive(t *testing.T) {
	names := []string{"report..txt", "a#b.txt", "中文 相册 01.txt", " leading and trailing . ", "trailing.", "C:notes?.txt", "quote\"'&<>|*.txt"}
	for _, resumable := range []bool{false, true} {
		label := "multipart"
		if resumable {
			label = "resumable"
		}
		t.Run(label, func(t *testing.T) {
			cfg := resumeTestConfig(t)
			if err := os.Mkdir(filepath.Join(cfg.Root, "source"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(cfg.Root, "restore"), 0755); err != nil {
				t.Fatal(err)
			}
			f := resumeTestFixture(t, cfg)
			expected := map[string][]byte{}
			for i, name := range names {
				relative := "album #/nested..dir/" + name
				content := append([]byte(name), 0, byte(i), 255)
				expected["source/"+relative] = content
				if resumable {
					state := resumeCall(f, "upload_init", map[string]any{"dir": "source", "relativePath": relative, "filename": name, "size": len(content), "fingerprint": fingerprintBytes(content), "fingerprint_algorithm": resumeFingerprintAlgorithm}, 200)
					id := state["id"].(string)
					resumeChunkTest(f, id, 0, content[:2], 200)
					if i == 0 {
						f.server.Close()
						f.app.Close()
						f = resumeTestFixture(t, cfg)
						state = resumeCall(f, "upload_status", map[string]any{"id": id}, 200)
						if state["offset"] != float64(2) {
							t.Fatalf("restart lost special filename upload: %v", state)
						}
					}
					resumeChunkTest(f, id, 2, content[2:], 200)
					state = resumeCall(f, "upload_complete", map[string]any{"id": id}, 200)
					if state["path"] != "source/"+relative {
						t.Fatalf("resume changed filename: %v", state)
					}
					resumeCall(f, "upload_ack", map[string]any{"id": id}, 200)
				} else {
					uploadNamedData(t, f, "source", name, relative, content)
				}
			}
			status, body := f.post("zip", map[string]any{"items": operationItems("source", true), "name": "created.zip"})
			resumeJSON(t, status, body, 200)
			status, data, _ := f.request("GET", "/api/download?file=created.zip", nil, nil)
			if status != 200 {
				t.Fatalf("download created ZIP: %d %s", status, data)
			}
			archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			found := map[string]bool{}
			for _, member := range archive.File {
				if member.FileInfo().IsDir() {
					continue
				}
				want, exists := expected[member.Name]
				if !exists || found[member.Name] {
					t.Fatalf("unexpected or duplicate ZIP member %q", member.Name)
				}
				found[member.Name] = true
				r, err := member.Open()
				if err != nil {
					t.Fatal(err)
				}
				got, readErr := io.ReadAll(r)
				r.Close()
				if readErr != nil || !bytes.Equal(got, want) {
					t.Fatalf("ZIP member content differs: %q: %v", member.Name, readErr)
				}
			}
			if len(found) != len(expected) {
				t.Fatalf("ZIP lost members: %d != %d", len(found), len(expected))
			}
			status, body = f.post("unzip", map[string]any{"items": operationItems("created.zip", false), "dir": "restore"})
			resumeJSON(t, status, body, 200)
			for name, want := range expected {
				for _, location := range []string{name, "restore/" + name} {
					status, got, _ := f.request("GET", "/api/download?file="+url.QueryEscape(location), nil, nil)
					if status != 200 || !bytes.Equal(got, want) {
						t.Fatalf("roundtrip changed %q: HTTP %d, bytes %q", location, status, got)
					}
				}
			}
		})
	}
}

func TestArchiveDataNamesRetainSafetyPreflight(t *testing.T) {
	for _, name := range []string{"../escape.txt", "nested/../escape.txt", "/absolute.txt", `nested\escape.txt`, "nul\x00.txt", "line\n.txt", "line\r.txt", "./alias.txt", "nested//alias.txt", "nested/.hidden", "index.php", "gallery.json", "blocked/secret.txt", "filtered#file.txt"} {
		t.Run(name, func(t *testing.T) {
			f := newOperationFixture(t, map[string]any{"dirs_exclude": `^restore/blocked(?:/|$)`, "files_exclude": `^filtered#file[.]txt$`})
			coreWrite(t, f.root, "restore/existing.txt", "keep original")
			archive := operationTestArchive(t, []struct {
				name, contents string
				mode           os.FileMode
			}{{"existing.txt", "must not overwrite", 0644}, {"safe#new.txt", "must not appear", 0644}, {name, "rejected", 0644}})
			if err := os.WriteFile(filepath.Join(f.root, "input.zip"), archive, 0644); err != nil {
				t.Fatal(err)
			}
			status, body := f.post("unzip", map[string]any{"items": operationItems("input.zip", false), "dir": "restore"})
			if status != 400 {
				t.Fatalf("unsafe or excluded name accepted: HTTP %d %s", status, body)
			}
			entries, err := os.ReadDir(filepath.Join(f.root, "restore"))
			if err != nil || len(entries) != 1 || entries[0].Name() != "existing.txt" {
				t.Fatalf("preflight created output: %v %v", entries, err)
			}
			got, err := os.ReadFile(filepath.Join(f.root, "restore/existing.txt"))
			if err != nil || string(got) != "keep original" {
				t.Fatalf("preflight modified existing data: %q %v", got, err)
			}
		})
	}
}

func TestUploadFilenameCompatibilityDoesNotLoosenOperationDialogs(t *testing.T) {
	f := newOperationFixture(t, nil)
	for _, name := range []string{"a#b.txt", "report..txt", "trailing."} {
		status, body := f.post("new_file", map[string]any{"items": operationItems("", true), "name": name})
		if status != 400 {
			t.Fatalf("new-file dialog rules changed: %d %s", status, body)
		}
	}
	cfg := resumeTestConfig(t)
	r := resumeTestFixture(t, cfg)
	for _, name := range []string{"..", ".", "../escape", "/absolute", `back\slash`, "nul\x00.txt", "line\r.txt", "line\n.txt", ".env", "index.php"} {
		status, body := r.post("upload_init", map[string]any{"filename": name, "size": 0, "fingerprint": fingerprintBytes(nil), "fingerprint_algorithm": resumeFingerprintAlgorithm})
		var response map[string]any
		if status < 400 || json.Unmarshal(body, &response) != nil {
			t.Fatalf("unsafe resume name accepted: %q: %d %s", name, status, body)
		}
	}
}

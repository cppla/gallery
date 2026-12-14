package gallery

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type uploadFieldPart struct {
	name, value, disposition string
	file                     bool
}

func uploadFieldsFixture(t *testing.T) *coreFixture {
	t.Helper()
	cfg := coreConfig(t)
	cfg.Options["username"], cfg.Options["password"] = "admin", "upload-fields-test-password"
	cfg.Options["allow_all"] = true
	cfg.Options["upload_max_filesize"], cfg.Options["max_request_bytes"] = int64(1<<30), int64(1<<30)
	coreWrite(t, cfg.Root, "keep.txt", "existing test fixture")
	f := newCoreFixture(t, cfg)
	f.client.Timeout = 15 * time.Second
	f.login("admin", "upload-fields-test-password")
	return f
}

func uploadFieldsRequest(t *testing.T, f *coreFixture, parts []uploadFieldPart) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, part := range parts {
		header := make(textproto.MIMEHeader)
		disposition := part.disposition
		if disposition == "" {
			params := map[string]string{"name": part.name}
			if part.file {
				params["filename"] = "payload.txt"
			}
			disposition = mime.FormatMediaType("form-data", params)
		}
		header.Set("Content-Disposition", disposition)
		out, err := w.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(out, part.value); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, f.server.URL+"/api/upload", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-Gallery-CSRF", f.token)
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, data
}

func requireUploadFieldsResult(t *testing.T, f *coreFixture, fields []uploadFieldPart, accepted bool) {
	t.Helper()
	// Put the small file first, so every rejection also exercises cleanup of
	// data that has already been staged but must not be committed.
	if !accepted {
		expectUnchangedRootEntries(t, f.cfg.Root)
	}
	parts := append([]uploadFieldPart{{name: "file", value: "payload", file: true}}, fields...)
	status, body := uploadFieldsRequest(t, f, parts)
	if accepted {
		if status != http.StatusOK {
			t.Fatalf("valid upload rejected: %d %s", status, body)
		}
		if data, err := os.ReadFile(filepath.Join(f.cfg.Root, "payload.txt")); err != nil || string(data) != "payload" {
			t.Fatalf("uploaded content mismatch: %q %v", data, err)
		}
	} else if status != http.StatusBadRequest && status != http.StatusRequestEntityTooLarge {
		t.Fatalf("invalid fields accepted or unexpected status: %d %s", status, body)
	}
	if data, err := os.ReadFile(filepath.Join(f.cfg.Root, "keep.txt")); err != nil || string(data) != "existing test fixture" {
		t.Fatalf("upload changed pre-existing content: %q %v", data, err)
	}
}

func TestUploadFieldsPreserveMetadataOrdering(t *testing.T) {
	for _, fileFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("file first=%t", fileFirst), func(t *testing.T) {
			f := uploadFieldsFixture(t)
			if err := os.Mkdir(filepath.Join(f.cfg.Root, "destination"), 0755); err != nil {
				t.Fatal(err)
			}
			parts := []uploadFieldPart{
				{name: "dir", value: "destination"},
				{name: "relativePath", value: "nested/payload.txt"},
				{name: "client-note", value: "compatible extension field"},
			}
			file := uploadFieldPart{name: "file", value: "ordered upload fixture", file: true}
			if fileFirst {
				parts = append([]uploadFieldPart{file}, parts...)
			} else {
				parts = append(parts, file)
			}
			status, body := uploadFieldsRequest(t, f, parts)
			if status != http.StatusOK {
				t.Fatalf("valid metadata order rejected: %d %s", status, body)
			}
			data, err := os.ReadFile(filepath.Join(f.cfg.Root, "destination/nested/payload.txt"))
			if err != nil || string(data) != file.value {
				t.Fatalf("dir or relativePath lost: %q %v", data, err)
			}
		})
	}
}

func TestUploadFieldsBoundNamesAndCount(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		for _, count := range []int{32, 33} {
			t.Run(fmt.Sprintf("duplicate=%t count=%d", duplicate, count), func(t *testing.T) {
				fields := make([]uploadFieldPart, count)
				for i := range fields {
					fields[i].name = "empty-field"
					if !duplicate {
						fields[i].name = fmt.Sprintf("empty-field-%d", i)
					}
				}
				requireUploadFieldsResult(t, uploadFieldsFixture(t), fields, count == 32)
			})
		}
	}
	for _, tc := range []struct {
		label    string
		field    uploadFieldPart
		accepted bool
	}{
		{"256-byte name", uploadFieldPart{name: strings.Repeat("n", 256)}, true},
		{"257-byte name", uploadFieldPart{name: strings.Repeat("n", 257)}, false},
		{"UTF-8 name exceeds byte cap", uploadFieldPart{name: strings.Repeat("界", 86)}, false},
		{"empty name", uploadFieldPart{name: ""}, false},
		{"non-form disposition", uploadFieldPart{disposition: `attachment; name="note"`}, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			requireUploadFieldsResult(t, uploadFieldsFixture(t), []uploadFieldPart{tc.field}, tc.accepted)
		})
	}
}

func TestUploadFieldsBudgetIncludesNamesAndRepeatedValues(t *testing.T) {
	const budget = 1 << 20
	for _, over := range []bool{false, true} {
		t.Run(fmt.Sprintf("name plus value over=%t", over), func(t *testing.T) {
			name := "metadata"
			size := budget - len(name)
			if over {
				size++
			}
			requireUploadFieldsResult(t, uploadFieldsFixture(t), []uploadFieldPart{{name: name, value: strings.Repeat("x", size)}}, !over)
		})
		t.Run(fmt.Sprintf("repeated value over=%t", over), func(t *testing.T) {
			size := budget/2 - 1
			fields := []uploadFieldPart{{name: "x", value: strings.Repeat("v", size)}, {name: "x", value: strings.Repeat("w", size)}}
			if over {
				fields[1].value += "w"
			}
			requireUploadFieldsResult(t, uploadFieldsFixture(t), fields, !over)
		})
	}
}

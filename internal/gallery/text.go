package gallery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"unicode/utf8"
)

func textVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

var (
	errTextTooLarge = errors.New("Text file exceeds configured size limit")
	errTextEncoding = errors.New("Text file is not valid UTF-8; download the original file to convert its encoding")
)

// Text loading and editing must use the same byte limit and encoding policy.
// The legacy option is retained only when its canonical replacement is absent.
func (s *Server) textLimit(r *http.Request) int64 {
	return s.operationLimit(r, "max_text_edit_size", 8<<20)
}

// Read a bounded snapshot before decoding or permitting an edit. Validating
// these exact bytes prevents a decoder from silently replacing invalid input.
func readTextFile(ctx context.Context, root *os.Root, name string, limit int64) ([]byte, os.FileInfo, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("Text edit requires a regular file")
	}
	if info.Size() > limit {
		return nil, nil, errTextTooLarge
	}
	source := operationContextReader{ctx: ctx, src: f}
	data, err := io.ReadAll(io.LimitReader(source, limit))
	if err != nil {
		return nil, nil, err
	}
	// Probe separately instead of adding one to a configurable int64 limit.
	var extra [1]byte
	if n, err := source.Read(extra[:]); n > 0 {
		return nil, nil, errTextTooLarge
	} else if err != nil && err != io.EOF {
		return nil, nil, err
	}
	if !utf8.Valid(data) {
		return nil, nil, errTextEncoding
	}
	return data, info, nil
}

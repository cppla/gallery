package gallery

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"
)

// A multipart retry is the same submission, not another request to apply the
// collision policy. Keep only small receipts, never the uploaded file bodies.
// The operation lock serializes lookup, publication and receipt insertion.
const (
	uploadReceiptTTL  = 24 * time.Hour
	maxUploadReceipts = 16384
)

var errUploadIDConflict = errors.New("Upload identifier already belongs to a different file")

func uploadFileID(root string, file *os.File) (string, error) {
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	return uploadedFileIdentity(root, info), nil
}

type uploadReceipt struct {
	key, path, fileID string
	request           [sha256.Size]byte
	expires           time.Time
}

type uploadReceipts struct {
	byID  map[string]uploadReceipt
	order []string
}

func (c *uploadReceipts) expire(now time.Time) {
	for len(c.order) > 0 && !now.Before(c.byID[c.order[0]].expires) {
		c.removeFirst()
	}
}

func (c *uploadReceipts) removeFirst() {
	delete(c.byID, c.order[0])
	c.order[0] = ""
	c.order = c.order[1:]
}

func (s *Server) commitMultipart(r *http.Request, p Params, filename, temporary, id, fileID string, digest []byte) (uploadReceipt, error) {
	receipt := uploadReceipt{fileID: fileID}
	if id != "" {
		receipt.key = s.uploadScope(r) + id
		receipt.request = sha256.Sum256(fmt.Appendf(nil, "%q %q %q %x", p.String("dir"), p.String("relativePath"), filename, digest))
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	// Replays and failures leave a staged copy. Remove it before the next
	// commit begins reading the directory, without a second wait for opMu.
	defer s.fs(r).Remove(temporary)
	cache := &s.uploadReceipts
	if id != "" {
		cache.expire(time.Now())
		if saved, ok := cache.byID[receipt.key]; ok {
			if saved.request != receipt.request {
				return uploadReceipt{}, errUploadIDConflict
			}
			// Even if the owner has since moved or deleted the file, replaying
			// this submission must never recreate or overwrite it.
			if _, err := s.path(r, saved.path); err != nil {
				return uploadReceipt{}, err
			}
			return saved, nil
		}
	}
	dest, err := s.commitUploadLocked(r, p, filename, temporary, nil)
	if err != nil {
		return uploadReceipt{}, err
	}
	receipt.path = dest
	if id != "" {
		if cache.byID == nil {
			cache.byID = make(map[string]uploadReceipt)
		}
		if len(cache.order) >= maxUploadReceipts {
			cache.removeFirst()
		}
		receipt.expires = time.Now().Add(uploadReceiptTTL)
		cache.byID[receipt.key] = receipt
		cache.order = append(cache.order, receipt.key)
	}
	return receipt, nil
}

package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"time"
)

const (
	ordinaryBodyIdleTimeout = 30 * time.Second
	ordinaryBodyMaxDuration = 2 * time.Minute
)

type requestBodyProgress struct {
	io.ReadCloser
	remaining int64
	knownSize bool
	complete  bool
}

func (b *requestBodyProgress) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.knownSize {
		b.remaining -= int64(n)
		if b.remaining <= 0 {
			b.complete = true
		}
	}
	if errors.Is(err, io.EOF) {
		b.complete = true
	}
	return n, err
}

// guardUnreadRequestBody runs before a final response is written. Rejections
// before parsing (authentication, origin, method, and so on) must not leave
// net/http draining an unfinished small body without any read deadline.
// Tracking does not impose the ordinary-request limits on multipart uploads.
func guardUnreadRequestBody(w http.ResponseWriter, r *http.Request) func(int) {
	if r.Body == nil || r.Body == http.NoBody {
		return func(int) {}
	}
	body := &requestBodyProgress{
		ReadCloser: r.Body, remaining: r.ContentLength, knownSize: r.ContentLength > 0,
	}
	r.Body = body
	controller := http.NewResponseController(w)
	return func(status int) {
		if status < 200 || body.complete {
			return
		}
		r.Close = true
		w.Header().Set("Connection", "close")
		_ = controller.SetReadDeadline(time.Now())
	}
}

type ordinaryBodyLimits struct {
	idle  time.Duration
	total time.Duration
}

// ordinaryBodyReader gives each network read an idle deadline, bounded by a
// total body-reading deadline. It is used only for small ordinary requests;
// multipart file uploads keep their independent, progress-based upload budget.
type ordinaryBodyReader struct {
	io.ReadCloser
	controller  *http.ResponseController
	ctx         context.Context
	idle        time.Duration
	end         time.Time
	unsupported bool
}

func (b *ordinaryBodyReader) deadline(at time.Time) error {
	if b.unsupported {
		return nil
	}
	err := b.controller.SetReadDeadline(at)
	if errors.Is(err, http.ErrNotSupported) {
		// ResponseRecorder and other in-memory transports have no socket
		// deadline. Real net/http HTTP/1 and HTTP/2 transports support this.
		b.unsupported = true
		return nil
	}
	if err != nil {
		return &ordinaryBodyTransportError{err}
	}
	return nil
}

func (b *ordinaryBodyReader) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	now := time.Now()
	if !now.Before(b.end) {
		return 0, context.DeadlineExceeded
	}
	deadline := now.Add(b.idle)
	if deadline.After(b.end) {
		deadline = b.end
	}
	if err := b.deadline(deadline); err != nil {
		return 0, err
	}
	return b.ReadCloser.Read(p)
}

type ordinaryBodyTransportError struct{ error }

// readOrdinaryParams reads the entire bounded request body before returning
// parameters. A JSON decoder may finish after its first object while unread
// bytes remain on the socket; those bytes must not escape the deadline/budget.
func readOrdinaryParams(w http.ResponseWriter, r *http.Request, maxBytes int64) (Params, error) {
	return readOrdinaryParamsWithLimits(w, r, maxBytes, ordinaryBodyLimits{
		idle: ordinaryBodyIdleTimeout, total: ordinaryBodyMaxDuration,
	})
}

func readOrdinaryParamsWithLimits(w http.ResponseWriter, r *http.Request, maxBytes int64, limits ordinaryBodyLimits) (params Params, err error) {
	body := &ordinaryBodyReader{
		ReadCloser: r.Body, controller: http.NewResponseController(w),
		ctx: r.Context(), idle: limits.idle, end: time.Now().Add(limits.total),
	}
	r.Body = http.MaxBytesReader(w, body, maxBytes)
	defer func() {
		if err == nil {
			err = body.deadline(time.Time{})
		}
		if err != nil {
			// Do not clear a failed read's deadline: net/http may otherwise
			// drain an incomplete body after this handler has returned.
			_ = body.deadline(time.Now())
			w.Header().Set("Connection", "close")
		}
	}()
	params = Params{}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "application/json" {
		if err = json.NewDecoder(r.Body).Decode(&params); err != nil {
			return nil, err
		}
	} else {
		if err = r.ParseForm(); err != nil {
			return nil, err
		}
		for key, values := range r.PostForm {
			if len(values) > 0 {
				params[key] = values[0]
			}
		}
	}
	_, err = io.Copy(io.Discard, r.Body)
	return params, err
}

func ordinaryBodyError(w http.ResponseWriter, err error, invalidMessage string) {
	var transport *ordinaryBodyTransportError
	var tooLarge *http.MaxBytesError
	var timeout net.Error
	switch {
	case errors.As(err, &transport):
		fail(w, http.StatusInternalServerError, "Could not set request body deadline")
	case errors.As(err, &timeout) && timeout.Timeout():
		fail(w, http.StatusRequestTimeout, "Request body timed out")
	case errors.As(err, &tooLarge):
		fail(w, http.StatusRequestEntityTooLarge, "Request body is too large")
	default:
		fail(w, http.StatusBadRequest, invalidMessage)
	}
}

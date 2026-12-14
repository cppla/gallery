package gallery

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

const (
	auditMaxItems      = 100
	auditMaxFieldBytes = 4096
	auditMaxTextBytes  = 32 << 10
)

type requestAuditKey struct{}

// This state is private to one request. Only explicit identifiers and operation
// outcomes are retained; request/response bodies and credentials are never copied.
type requestAudit struct {
	id                 string
	username           string
	attemptedUsername  string
	identityTruncated  int
	operations         []auditOperation
	succeeded          int
	failed             int
	unattempted        int
	omittedOperations  int
	operationTextBytes int
	truncatedFields    int
	partialChanges     bool
	responseIncomplete bool
}

type auditOperation struct {
	Source                string `json:"source,omitempty"`
	Destination           string `json:"destination,omitempty"`
	SourceTruncated       bool   `json:"source_truncated,omitempty"`
	DestinationTruncated  bool   `json:"destination_truncated,omitempty"`
	Outcome               string `json:"outcome"`
	PossiblePartialChange bool   `json:"possible_partial_change,omitempty"`
}

func beginRequestAudit(r *http.Request) (*http.Request, *requestAudit) {
	a := &requestAudit{id: randomID()}
	return r.WithContext(context.WithValue(r.Context(), requestAuditKey{}, a)), a
}

func requestAuditFrom(r *http.Request) *requestAudit {
	a, _ := r.Context().Value(requestAuditKey{}).(*requestAudit)
	return a
}

// Return bounded valid UTF-8 text without retaining the unbounded input.
func auditText(value string, limit int) string {
	if limit < 0 {
		limit = 0
	}
	if len(value) > limit {
		value = value[:limit]
	}
	// Removing invalid bytes also removes a multibyte character cut at the
	// byte boundary without expanding the retained string beyond the budget.
	return strings.Clone(strings.ToValidUTF8(value, ""))
}

func recordAuditAttempt(r *http.Request, username string) {
	if a := requestAuditFrom(r); a != nil {
		a.attemptedUsername = auditText(username, maxUsernameBytes)
		if len(a.attemptedUsername) != len(username) {
			a.identityTruncated++
		}
	}
}

func recordAuditAuthenticated(r *http.Request, username string) {
	if a := requestAuditFrom(r); a != nil {
		a.username = auditText(username, maxUsernameBytes)
		if len(a.username) != len(username) {
			a.identityTruncated++
		}
	}
}

func recordAuditUnattempted(r *http.Request, count int) {
	if a := requestAuditFrom(r); a != nil && count > 0 {
		a.unattempted += count
	}
}

func recordAuditIncompleteResponse(r *http.Request) {
	if a := requestAuditFrom(r); a != nil {
		a.responseIncomplete = true
	}
}

func recordAuditOperation(r *http.Request, source, destination string, success, possiblePartialChange bool) {
	a := requestAuditFrom(r)
	if a == nil {
		return
	}
	if success {
		a.succeeded++
	} else {
		a.failed++
	}
	a.partialChanges = a.partialChanges || possiblePartialChange
	if len(a.operations) >= auditMaxItems || (a.operationTextBytes >= auditMaxTextBytes && (source != "" || destination != "")) {
		a.omittedOperations++
		return
	}
	bounded := func(value string) string {
		limit := min(auditMaxFieldBytes, auditMaxTextBytes-a.operationTextBytes)
		v := auditText(value, limit)
		if len(v) != len(value) {
			a.truncatedFields++
		}
		a.operationTextBytes += len(v)
		return v
	}
	entry := auditOperation{Source: bounded(source), Destination: bounded(destination), Outcome: "failed", PossiblePartialChange: possiblePartialChange}
	entry.SourceTruncated = len(entry.Source) != len(source)
	entry.DestinationTruncated = len(entry.Destination) != len(destination)
	if success {
		entry.Outcome = "succeeded"
	}
	a.operations = append(a.operations, entry)
}

func (a *requestAudit) fields(status int) []any {
	outcome := "succeeded"
	if status >= 400 {
		outcome = "failed"
	}
	if a.failed > 0 || a.unattempted > 0 {
		outcome = "failed"
		if a.succeeded > 0 {
			outcome = "partial"
		}
	}
	if a.responseIncomplete {
		outcome = "incomplete"
	}
	fields := []any{"request_id", a.id, "outcome", outcome}
	if a.responseIncomplete {
		fields = append(fields, "response_incomplete", true)
	}
	if a.attemptedUsername != "" || a.identityTruncated > 0 {
		fields = append(fields, "attempted_username", a.attemptedUsername)
	}
	if a.identityTruncated > 0 {
		fields = append(fields, "identity_fields_truncated", a.identityTruncated)
	}
	if a.succeeded+a.failed+a.unattempted > 0 {
		fields = append(fields, "operations", a.operations, "operation_summary", map[string]any{
			"scope": "top_level_operations", "succeeded": a.succeeded, "failed": a.failed,
			"unattempted": a.unattempted, "items_omitted": a.omittedOperations,
			"fields_truncated": a.truncatedFields, "possible_partial_changes": a.partialChanges,
		})
	}
	return fields
}

// responseAudit counts bytes accepted by the HTTP writer. It cannot prove that
// the remote client persisted the response, and intentionally omits request bodies.
type responseAudit struct {
	http.ResponseWriter
	status            int
	bytes             int64
	writeFailed       bool
	beforeWriteHeader func(int)
}

func (w *responseAudit) WriteHeader(status int) {
	if status >= 100 && status < 200 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if w.status == 0 {
		if status >= 200 && w.beforeWriteHeader != nil {
			w.beforeWriteHeader(status)
		}
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *responseAudit) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, e := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	if e != nil || n != len(b) {
		w.writeFailed = true
	}
	return n, e
}

func (w *responseAudit) FlushError() error {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if err != nil {
		w.writeFailed = true
	}
	return err
}

func (w *responseAudit) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func auditTargets(p Params) map[string]any {
	out := map[string]any{}
	used, truncated := 0, 0
	bounded := func(value string) string {
		v := auditText(value, min(auditMaxFieldBytes, auditMaxTextBytes-used))
		if len(v) != len(value) {
			truncated++
		}
		used += len(v)
		return v
	}
	for _, k := range []string{"file", "dir", "name", "target"} {
		if v, ok := p[k].(string); ok && v != "" {
			out[k] = bounded(v)
		}
	}
	// Do not clone or marshal the whole request. In particular, text/password
	// fields and untrusted extra item properties must never enter an audit event.
	items := []Item{}
	total := 0
	add := func(item Item) {
		if len(items) < auditMaxItems && (used < auditMaxTextBytes || item.Path == "") {
			item.Path = bounded(item.Path)
			items = append(items, item)
		}
	}
	switch value := p["items"].(type) {
	case []Item:
		total = len(value)
		for _, item := range value[:min(len(value), auditMaxItems)] {
			add(item)
		}
	case []any:
		total = len(value)
		for _, raw := range value[:min(len(value), auditMaxItems)] {
			if item, ok := raw.(map[string]any); ok {
				name, _ := item["path"].(string)
				dir, _ := item["is_dir"].(bool)
				add(Item{Path: name, IsDir: dir})
			}
		}
	case []map[string]any:
		total = len(value)
		for _, item := range value[:min(len(value), auditMaxItems)] {
			name, _ := item["path"].(string)
			dir, _ := item["is_dir"].(bool)
			add(Item{Path: name, IsDir: dir})
		}
	case string:
		if len(value) <= 64<<10 {
			var decoded []Item
			if json.Unmarshal([]byte(value), &decoded) == nil {
				total = len(decoded)
				for _, item := range decoded[:min(len(decoded), auditMaxItems)] {
					add(item)
				}
			}
		} else {
			out["items_omitted_unparsed"] = true
		}
	}
	if total > 0 {
		out["items"] = items
		if total > len(items) {
			out["total_items"] = total
			out["items_omitted"] = total - len(items)
		}
	}
	if truncated > 0 {
		out["fields_truncated"] = truncated
	}
	return out
}

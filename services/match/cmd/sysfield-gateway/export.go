package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"io"
	"net/http"
	"strings"
	"time"
)

type exportCursor struct {
	Kind       string                     `json:"kind"`
	Assignment string                     `json:"assignment"`
	Topology   string                     `json:"topology"`
	Generation int                        `json:"generation"`
	Snapshot   observationexport.Snapshot `json:"snapshot"`
	Position   observationexport.Position `json:"position"`
}

func (h *handler) signExport(cursor exportCursor) string {
	b, _ := json.Marshal(cursor)
	mac := hmac.New(sha256.New, h.cursorKey)
	mac.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// errCursorExpired means the token cannot be verified by this gateway: malformed, or signed with a
// different key (the master key was rotated). The caller did nothing wrong and should restart the
// export from the beginning. A token that verifies but does not fit the request stays a plain 400.
var errCursorExpired = errors.New("cursor_expired")

func (h *handler) parseExport(token string) (exportCursor, error) {
	var c exportCursor
	if len(token) > 4096 {
		return c, errCursorExpired
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return c, errCursorExpired
	}
	raw, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		return c, errCursorExpired
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return c, errCursorExpired
	}
	mac := hmac.New(sha256.New, h.cursorKey)
	mac.Write(raw)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return c, errCursorExpired
	}
	if json.Unmarshal(raw, &c) != nil || (c.Kind != "archive-export-v1" && c.Kind != "archive-resume-v1") || len(c.Snapshot.PrefixDigest) != 64 || c.Snapshot.TailSequence == 0 || c.Snapshot.TailBytes < 0 || c.Position.Offset < 0 {
		return c, errors.New("invalid export cursor")
	}
	return c, nil
}
func (h *handler) handleObservationExport(w http.ResponseWriter, r *http.Request) {
	row, _, ok := h.authorizeAction(w, r, authorization.ObservationsExport)
	if !ok {
		return
	}
	generation, e := h.selectedGeneration(r.Context(), r.PathValue("assignment_id"), row.Assignment.Generation, r.URL.Query().Get("generation"))
	if e != nil {
		writeError(w, 400, e)
		return
	}
	topology, e := row.Assignment.TopologyForGeneration(generation)
	if e != nil {
		writeError(w, 500, errors.New("invalid assignment topology"))
		return
	}
	cursor := exportCursor{Kind: "archive-export-v1", Assignment: r.PathValue("assignment_id"), Topology: topology, Generation: generation}
	var snapshot *observationexport.Snapshot
	if token := r.URL.Query().Get("cursor"); token != "" {
		cursor, e = h.parseExport(token)
		if errors.Is(e, errCursorExpired) {
			writeError(w, http.StatusGone, errCursorExpired)
			return
		}
		if e != nil || cursor.Assignment != r.PathValue("assignment_id") || cursor.Topology != topology || cursor.Generation != generation {
			writeError(w, 400, errors.New("invalid or mismatched export cursor"))
			return
		}
		snapshot = &cursor.Snapshot
		snapshot.Extend = cursor.Kind == "archive-resume-v1"
		cursor.Kind = "archive-export-v1"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	stream, e := h.exportService.Open(ctx, topology, snapshot, cursor.Position)
	if e != nil {
		status := 503
		if errors.Is(e, observationexport.ErrNotCaptured) {
			status = 404
		}
		if errors.Is(e, observationexport.ErrUnsupported) || errors.Is(e, observationexport.ErrChanged) {
			status = 409
		}
		writeError(w, status, errors.New("archive unavailable or snapshot unsupported/changed"))
		return
	}
	defer stream.Close()
	cursor.Snapshot = stream.Snapshot()
	controller := http.NewResponseController(w)
	if e = controller.SetWriteDeadline(time.Now().Add(30 * time.Second)); e != nil && !errors.Is(e, http.ErrNotSupported) {
		writeError(w, 503, errors.New("export write deadline unavailable"))
		return
	}
	defer controller.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	budget := observationexport.Budget{}
	complete := false
	for {
		record, err := stream.Next(ctx)
		if errors.Is(err, io.EOF) {
			complete = true
			break
		}
		if err != nil || ctx.Err() != nil {
			return
		}
		if !budget.Accept(len(record.JSON)) {
			break
		}
		prefix, e := json.Marshal(struct {
			Type     string `json:"type"`
			EventID  string `json:"event_id"`
			Sequence uint64 `json:"sequence"`
			Offset   int64  `json:"offset"`
		}{"event", record.EventID, record.Sequence, record.Offset})
		if e != nil {
			return
		}
		if _, e = w.Write(append(prefix[:len(prefix)-1], []byte(`,"event":`)...)); e != nil {
			return
		}
		if _, e = w.Write(record.JSON); e != nil {
			return
		}
		if _, e = io.WriteString(w, "}\n"); e != nil {
			return
		}
		cursor.Position = record.Next
	}
	if ctx.Err() != nil {
		return
	}
	next := ""
	resume := ""
	if complete && r.Header.Get("Prefer") == "sysfield-incremental" {
		cursor.Kind = "archive-resume-v1"
		cursor.Position = observationexport.Position{Sequence: cursor.Snapshot.TailSequence, Offset: cursor.Snapshot.TailBytes}
		resume = h.signExport(cursor)
	} else if !complete {
		next = h.signExport(cursor)
	}
	trailer := struct {
		Type         string                     `json:"type"`
		Complete     bool                       `json:"complete"`
		NextCursor   string                     `json:"next_cursor,omitempty"`
		ResumeCursor string                     `json:"resume_cursor,omitempty"`
		Count        int                        `json:"count"`
		Snapshot     observationexport.Snapshot `json:"snapshot"`
	}{"checkpoint", complete, next, resume, budget.Records, cursor.Snapshot}
	if e = json.NewEncoder(w).Encode(trailer); e != nil {
		return
	}
	_ = controller.Flush()
}

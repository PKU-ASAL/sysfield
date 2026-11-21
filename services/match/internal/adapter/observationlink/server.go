package observationlink

import (
	"bufio"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
)

// Handler serves one host's committed archive to the control plane. It makes
// no competition decision: whoever holds the link token may read any topology
// archived on this host.
type Handler struct {
	reader      observationexport.Reader
	token       []byte
	recordLimit int // test hook: records per response; 0 uses the byte/record budget
	mux         *http.ServeMux
}

func NewHandler(reader observationexport.Reader, token string) (*Handler, error) {
	if reader == nil {
		return nil, errors.New("observation link: archive reader required")
	}
	if err := validateToken(token); err != nil {
		return nil, err
	}
	h := &Handler{reader: reader, token: []byte(token), mux: http.NewServeMux()}
	h.mux.HandleFunc("GET "+recordsPath, h.records)
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

func (h *Handler) authorized(r *http.Request) bool {
	const prefix = "Bearer "
	value := r.Header.Get("Authorization")
	if len(value) <= len(prefix) || value[:len(prefix)] != prefix {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(value[len(prefix):]), h.token) == 1
}

func (h *Handler) records(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	position, snapshot, err := parseQuery(r)
	if err != nil {
		http.Error(w, "invalid archive position", http.StatusBadRequest)
		return
	}
	stream, err := h.reader.Open(r.Context(), r.PathValue("topology"), snapshot, position)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, observationexport.ErrNotCaptured):
			status = http.StatusNotFound
		case errors.Is(err, observationexport.ErrChanged):
			status = http.StatusConflict
		case errors.Is(err, observationexport.ErrUnsupported):
			status = http.StatusUnprocessableEntity
		}
		// Local paths and I/O details stay on this host.
		http.Error(w, "archive unavailable", status)
		return
	}
	defer stream.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	if snapshot != nil && snapshot.Extend {
		w.Header().Set("X-Sysfield-Archive-Extended", "1")
	}
	out := bufio.NewWriter(w)
	encoder := json.NewEncoder(out)
	pinned := stream.Snapshot()
	// Sent at once so the reader learns the snapshot before the records are produced.
	if encoder.Encode(frame{Snapshot: &pinned}) != nil || out.Flush() != nil {
		panic(http.ErrAbortHandler)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	budget := observationexport.Budget{}
	for sent := 0; ; sent++ {
		next, err := stream.Next(r.Context())
		end := ""
		switch {
		case errors.Is(err, io.EOF):
			end = endComplete
		case err != nil:
			// Cut the connection: the reader must not mistake this for the tail.
			panic(http.ErrAbortHandler)
		case h.recordLimit > 0 && sent == h.recordLimit, h.recordLimit == 0 && !budget.Accept(len(next.JSON)):
			if sent == 0 {
				panic(http.ErrAbortHandler) // a single record over the budget cannot make progress
			}
			end = endMore
		}
		if end != "" {
			if encoder.Encode(frame{End: end}) != nil || out.Flush() != nil {
				panic(http.ErrAbortHandler)
			}
			return
		}
		if encoder.Encode(frame{Record: &record{EventID: next.EventID, Sequence: next.Sequence, Offset: next.Offset, Next: next.Next, Line: next.JSON}}) != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

func parseQuery(r *http.Request) (observationexport.Position, *observationexport.Snapshot, error) {
	q := r.URL.Query()
	var position observationexport.Position
	var err error
	if v := q.Get("sequence"); v != "" {
		if position.Sequence, err = strconv.ParseUint(v, 10, 64); err != nil {
			return position, nil, err
		}
	}
	if v := q.Get("offset"); v != "" {
		if position.Offset, err = strconv.ParseInt(v, 10, 64); err != nil || position.Offset < 0 {
			return position, nil, errors.New("invalid offset")
		}
	}
	if !q.Has("tail_sequence") && !q.Has("tail_bytes") && !q.Has("prefix_digest") {
		return position, nil, nil
	}
	snapshot := &observationexport.Snapshot{PrefixDigest: q.Get("prefix_digest"), Extend: q.Get("extend") == "1"}
	if snapshot.TailSequence, err = strconv.ParseUint(q.Get("tail_sequence"), 10, 64); err != nil {
		return position, nil, err
	}
	if snapshot.TailBytes, err = strconv.ParseInt(q.Get("tail_bytes"), 10, 64); err != nil || snapshot.TailBytes < 0 || snapshot.PrefixDigest == "" {
		return position, nil, errors.New("invalid snapshot")
	}
	return position, snapshot, nil
}

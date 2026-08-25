package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
)

type roomSnapshotEvent struct {
	ID   string
	Data json.RawMessage
}

func newRoomSnapshotEvent(room RoomSnapshot) (roomSnapshotEvent, error) {
	data, err := json.Marshal(room)
	if err != nil {
		return roomSnapshotEvent{}, err
	}
	digest := sha256.Sum256(data)
	return roomSnapshotEvent{ID: hex.EncodeToString(digest[:12]), Data: data}, nil
}

func (s *server) streamTeamRoom(w http.ResponseWriter, r *http.Request) {
	assignment, err := s.competition.GetAssignment(r.Context(), r.PathValue("assignment"))
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.requireTeam(w, r, assignment.TeamID) || !s.requireCompetitionRunning(w, r, assignment.ID) {
		return
	}
	s.streamRoom(w, r, assignment, roomRoleTeam)
}

func (s *server) streamAdminRoom(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	assignment, err := s.competition.GetAssignment(r.Context(), r.PathValue("assignment"))
	if err != nil {
		writeError(w, err)
		return
	}
	s.streamRoom(w, r, assignment, roomRoleAdmin)
}

func (s *server) streamRoom(w http.ResponseWriter, r *http.Request, assignment competition.Assignment, role roomRole) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, fmt.Errorf("streaming unsupported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	lastID := r.Header.Get("Last-Event-ID")
	poll := time.NewTicker(2 * time.Second)
	keepalive := time.NewTicker(15 * time.Second)
	defer poll.Stop()
	defer keepalive.Stop()
	for {
		room, err := s.loadRoomSnapshot(r, assignment, role)
		if err != nil {
			fmt.Fprintf(w, "event: degraded\ndata: {\"reason\":\"projection_unavailable\"}\n\n")
			flusher.Flush()
		} else {
			event, marshalErr := newRoomSnapshotEvent(room)
			if marshalErr != nil {
				return
			}
			if event.ID != lastID {
				fmt.Fprintf(w, "id: %s\nevent: snapshot\ndata: %s\n\n", event.ID, event.Data)
				flusher.Flush()
				lastID = event.ID
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-poll.C:
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

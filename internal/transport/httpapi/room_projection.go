package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type roomRole string

const (
	roomRoleTeam  roomRole = "team"
	roomRoleAdmin roomRole = "admin"
)

// RoomSnapshot is the stable, provider-neutral projection consumed by the web console.
// It intentionally contains no provider handles, credentials, or host information.
type RoomSnapshot struct {
	SchemaVersion   string                 `json:"schema_version"`
	RoomID          string                 `json:"room_id"`
	AssignmentID    string                 `json:"assignment_id"`
	ChallengeID     string                 `json:"challenge_id"`
	Revision        string                 `json:"revision"`
	Topology        RoomTopology           `json:"topology"`
	Events          []RoomEvent            `json:"events"`
	Capabilities    map[string]bool        `json:"capabilities"`
	ObservationRefs []ObservationReference `json:"observation_refs,omitempty"`
	LastObservedAt  string                 `json:"last_observed_at,omitempty"`
}

type RoomTopology struct {
	Nodes []RoomNode `json:"nodes"`
	Links []RoomLink `json:"links"`
}

type RoomNode struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	State      string `json:"state"`
	Generation int64  `json:"generation"`
}

type RoomLink struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	State  string `json:"state,omitempty"`
}

type RoomEvent struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	NodeID     string `json:"node_id,omitempty"`
	State      string `json:"state,omitempty"`
	OccurredAt string `json:"occurred_at"`
}

type ObservationReference struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Summary string `json:"summary,omitempty"`
}

func buildRoomSnapshot(assignment competition.Assignment, box sandbox.Sandbox, conn *access.Connection, role roomRole) RoomSnapshot {
	return buildRoomSnapshotWithTopology(assignment, box, conn, role, nil)
}

func buildRoomSnapshotWithTopology(assignment competition.Assignment, box sandbox.Sandbox, conn *access.Connection, role roomRole, metadata *scenario.TopologyMetadata) RoomSnapshot {
	updated := box.UpdatedAt().UTC()
	state := string(box.State())
	topology := roomTopologyFromSandbox(box)
	if metadata != nil {
		topology = roomTopologyFromMetadata(*metadata, state, box.Generation())
	}
	room := RoomSnapshot{
		SchemaVersion: "1", RoomID: assignment.ID, AssignmentID: assignment.ID, ChallengeID: assignment.ChallengeID, Revision: box.RevisionID(),
		Topology:       topology,
		Events:         []RoomEvent{{ID: "sandbox:" + box.ID() + ":" + updated.Format(time.RFC3339Nano), Type: "sandbox.state", NodeID: box.ID(), State: state, OccurredAt: updated.Format(time.RFC3339Nano)}},
		Capabilities:   map[string]bool{"topology": true, "profile": false, "canary": true},
		LastObservedAt: updated.Format(time.RFC3339Nano),
	}
	if conn != nil {
		switch conn.State {
		case access.ConnectionConfiguring, access.ConnectionActive, access.ConnectionRotating:
			room.Capabilities["profile"] = true
		}
	}
	if role == roomRoleAdmin {
		room.Capabilities["admin_observations"] = true
		room.ObservationRefs = []ObservationReference{{ID: "sandbox:" + box.ID(), Kind: "sandbox", State: state, Summary: box.QuarantineReason()}}
	}
	return room
}

func roomTopologyFromSandbox(box sandbox.Sandbox) RoomTopology {
	node := RoomNode{ID: box.ID(), Label: "Sandbox", Kind: "sandbox", State: string(box.State()), Generation: box.Generation()}
	return RoomTopology{Nodes: []RoomNode{node}, Links: []RoomLink{}}
}

func roomTopologyFromMetadata(metadata scenario.TopologyMetadata, state string, generation int64) RoomTopology {
	nodes := make([]RoomNode, 0, len(metadata.Nodes))
	for _, node := range metadata.Nodes {
		nodes = append(nodes, RoomNode{ID: node.ID, Label: node.Label, Kind: node.Kind, State: state, Generation: generation})
	}
	links := make([]RoomLink, 0, len(metadata.Links))
	for _, link := range metadata.Links {
		links = append(links, RoomLink{ID: link.ID, Source: link.Source, Target: link.Target, State: "active"})
	}
	return RoomTopology{Nodes: nodes, Links: links}
}

func (s *server) getTeamRoom(w http.ResponseWriter, r *http.Request) {
	assignment, err := s.competition.GetAssignment(r.Context(), r.PathValue("assignment"))
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.requireTeam(w, r, assignment.TeamID) || !s.requireCompetitionRunning(w, r, assignment.ID) {
		return
	}
	s.writeRoom(w, r, assignment, roomRoleTeam)
}

func (s *server) getAdminRoom(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	assignment, err := s.competition.GetAssignment(r.Context(), r.PathValue("assignment"))
	if err != nil {
		writeError(w, err)
		return
	}
	s.writeRoom(w, r, assignment, roomRoleAdmin)
}

func (s *server) writeRoom(w http.ResponseWriter, r *http.Request, assignment competition.Assignment, role roomRole) {
	room, err := s.loadRoomSnapshot(r, assignment, role)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

type contextRequest interface{ Context() context.Context }

func (s *server) loadRoomSnapshot(r contextRequest, assignment competition.Assignment, role roomRole) (RoomSnapshot, error) {
	box, err := s.sandboxes.GetSandbox(r.Context(), assignment.SandboxID)
	if err != nil {
		return RoomSnapshot{}, err
	}
	var conn *access.Connection
	if s.connectionQueries != nil {
		if item, getErr := s.connectionQueries.GetConnectionByAssignment(r.Context(), assignment.ID); getErr == nil {
			conn = &item
		} else if !errors.Is(getErr, sandbox.ErrNotFound) {
			return RoomSnapshot{}, getErr
		}
	}
	var metadata *scenario.TopologyMetadata
	if s.topology != nil {
		item, getErr := s.topology.GetRevisionTopologyMetadata(r.Context(), box.RevisionID())
		if getErr == nil {
			metadata = &item
		} else if !errors.Is(getErr, scenario.ErrNotFound) {
			return RoomSnapshot{}, getErr
		}
	}
	room := buildRoomSnapshotWithTopology(assignment, box, conn, role, metadata)
	sources, err := s.assignmentObservationSources(r.Context(), assignment)
	if err != nil {
		return RoomSnapshot{}, err
	}
	room.ObservationRefs = append(room.ObservationRefs, observationReferencesFromSources(sources)...)
	return room, nil
}

func observationReferencesFromSources(sources []observation.Source) []ObservationReference {
	refs := make([]ObservationReference, 0, len(sources))
	for _, source := range sources {
		refs = append(refs, ObservationReference{
			ID:      source.ID,
			Kind:    string(source.Type),
			State:   string(source.Status),
			Summary: "External observation reference is available to administrators.",
		})
	}
	return refs
}

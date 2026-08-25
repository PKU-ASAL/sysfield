package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type teamRequest struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type teamResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	AccessToken string `json:"access_token,omitempty"`
}
type challengeRequest struct {
	ID              string                      `json:"id"`
	Name            string                      `json:"name"`
	RevisionID      string                      `json:"revision_id"`
	PreparationLane competition.PreparationLane `json:"preparation_lane,omitempty"`
}
type assignmentRequest struct {
	ID          string `json:"id"`
	TeamID      string `json:"team_id"`
	ChallengeID string `json:"challenge_id"`
	SandboxID   string `json:"sandbox_id"`
}

type connectionResponse struct {
	ID           string                 `json:"id"`
	AssignmentID string                 `json:"assignment_id"`
	SandboxID    string                 `json:"sandbox_id"`
	State        access.ConnectionState `json:"state"`
	ExpiresAt    string                 `json:"expires_at"`
	ProfileToken string                 `json:"profile_token,omitempty"`
}

func (s *server) createTeam(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var body teamRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		writeError(w, err)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "team.create", ResourceType: "team", ResourceID: body.ID})
	err := s.competition.CreateTeam(ctx, competition.Team{ID: body.ID, Name: body.Name, TokenHash: hash[:]})
	if err != nil {
		writeError(w, err)
		return
	}
	writeSecretJSON(w, http.StatusCreated, teamResponse{ID: body.ID, Name: body.Name, AccessToken: token})
}
func (s *server) createChallenge(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var body challengeRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "challenge.create", ResourceType: "challenge", ResourceID: body.ID})
	err := s.competition.CreateChallenge(ctx, competition.Challenge{ID: body.ID, Name: body.Name, RevisionID: body.RevisionID, PreparationLane: body.PreparationLane})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, body)
}
func (s *server) createAssignment(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var body assignmentRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "assignment.create", ResourceType: "assignment", ResourceID: body.ID})
	err := s.competition.CreateAssignment(ctx, competition.Assignment{ID: body.ID, TeamID: body.TeamID, ChallengeID: body.ChallengeID, SandboxID: body.SandboxID})
	if err != nil {
		writeError(w, err)
		return
	}
	assignment, err := s.competition.GetAssignment(r.Context(), body.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.registerAssignmentObservationSources(r.Context(), assignment); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, assignment)
}
func (s *server) listAssignments(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	items, err := s.competition.ListAssignments(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"assignments": items})
}

func (s *server) listMyAssignments(w http.ResponseWriter, r *http.Request) {
	team, ok := s.authenticateTeam(w, r)
	if !ok {
		return
	}
	items, err := s.competition.ListAssignments(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]competition.Assignment, 0, len(items))
	for _, assignment := range items {
		if assignment.TeamID != team.ID {
			continue
		}
		c, stateErr := s.competitionState.GetCompetitionForAssignment(r.Context(), assignment.ID)
		if stateErr != nil {
			writeError(w, stateErr)
			return
		}
		if c.State == competition.CompetitionRunning {
			out = append(out, assignment)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"assignments": out})
}

func (s *server) getMyAssignment(w http.ResponseWriter, r *http.Request) {
	assignment, err := s.competition.GetAssignment(r.Context(), r.PathValue("assignment"))
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.requireTeam(w, r, assignment.TeamID) {
		return
	}
	if !s.requireCompetitionRunning(w, r, assignment.ID) {
		return
	}
	writeJSON(w, http.StatusOK, assignment)
}

func (s *server) createConnection(w http.ResponseWriter, r *http.Request) {
	assignment, err := s.competition.GetAssignment(r.Context(), r.PathValue("assignment"))
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.requireTeam(w, r, assignment.TeamID) {
		return
	}
	if !s.requireCompetitionRunning(w, r, assignment.ID) {
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader))
	if key == "" || len(key) > 256 {
		writeInvalid(w, idempotencyKeyHeader+" header is required and must be at most 256 bytes")
		return
	}
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "team", ActorID: assignment.TeamID, Action: "connection.create", ResourceType: "connection"})
	result, err := s.connections.Create(ctx, r.PathValue("assignment"), key)
	if err != nil {
		writeError(w, err)
		return
	}
	writeSecretJSON(w, http.StatusAccepted, presentConnection(result.Connection, result.Token))
}
func (s *server) getConnection(w http.ResponseWriter, r *http.Request) {
	c, err := s.connectionQueries.GetConnection(r.Context(), r.PathValue("connection"))
	if err != nil {
		writeError(w, err)
		return
	}
	assignment, err := s.competition.GetAssignment(r.Context(), c.AssignmentID)
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.requireTeam(w, r, assignment.TeamID) {
		return
	}
	if !s.requireCompetitionRunning(w, r, assignment.ID) {
		return
	}
	writeJSON(w, http.StatusOK, presentConnection(c, ""))
}
func (s *server) rotateConnection(w http.ResponseWriter, r *http.Request) {
	c, assignment, ok := s.authorizeConnection(w, r)
	if !ok {
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader))
	if key == "" || len(key) > 256 {
		writeInvalid(w, idempotencyKeyHeader+" header is required and must be at most 256 bytes")
		return
	}
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "team", ActorID: assignment.TeamID, Action: "connection.rotate", ResourceType: "connection", ResourceID: c.ID})
	result, err := s.connections.Rotate(ctx, r.PathValue("connection"), key)
	if err != nil {
		writeError(w, err)
		return
	}
	writeSecretJSON(w, http.StatusAccepted, presentConnection(result.Connection, result.Token))
}
func (s *server) revokeConnection(w http.ResponseWriter, r *http.Request) {
	c, assignment, ok := s.authorizeConnection(w, r)
	if !ok {
		return
	}
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "team", ActorID: assignment.TeamID, Action: "connection.revoke", ResourceType: "connection", ResourceID: c.ID})
	c, err := s.connections.Revoke(ctx, r.PathValue("connection"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, presentConnection(c, ""))
}
func (s *server) downloadConnectionProfile(w http.ResponseWriter, r *http.Request) {
	setSecretResponseHeaders(w)
	c, err := s.connectionQueries.GetConnection(r.Context(), r.PathValue("connection"))
	if err != nil {
		writeError(w, err)
		return
	}
	assignment, err := s.competition.GetAssignment(r.Context(), c.AssignmentID)
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.requireTeam(w, r, assignment.TeamID) {
		return
	}
	if !s.requireCompetitionRunning(w, r, assignment.ID) {
		return
	}
	if c.State != access.ConnectionActive {
		writeError(w, sandbox.ErrConflict)
		return
	}
	token := profileToken(r)
	if token == "" {
		writeInvalid(w, profileTokenHeader+" header is required")
		return
	}
	if s.profileStore == nil {
		writeError(w, errors.New("profile store unavailable"))
		return
	}
	profile, err := s.profileStore.ConsumeAccessProfile(r.Context(), c.CurrentLeaseID, token, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusGone, errorEnvelope{Code: "profile_unavailable", Message: "profile is expired or already consumed"})
		return
	}
	w.Header().Set("Content-Type", "application/wireguard")
	w.Header().Set("Content-Disposition", "attachment; filename=cyberfield.conf")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(profile))
}
func (s *server) listConnections(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	items, err := s.connectionQueries.ListConnections(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]connectionResponse, 0, len(items))
	for _, c := range items {
		out = append(out, presentConnection(c, ""))
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": out})
}

func (s *server) retryConnectionAsAdmin(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader))
	if key == "" || len(key) > 256 {
		writeInvalid(w, idempotencyKeyHeader+" header is required and must be at most 256 bytes")
		return
	}
	connectionID := r.PathValue("connection")
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "connection.retry", ResourceType: "connection", ResourceID: connectionID})
	result, err := s.connections.Retry(ctx, connectionID, key)
	if err != nil {
		writeError(w, err)
		return
	}
	writeSecretJSON(w, http.StatusAccepted, presentConnection(result.Connection, result.Token))
}

func (s *server) revokeConnectionAsAdmin(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	connectionID := r.PathValue("connection")
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "connection.revoke", ResourceType: "connection", ResourceID: connectionID})
	c, err := s.connections.Revoke(ctx, connectionID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, presentConnection(c, ""))
}

func (s *server) registerAssignmentObservationSources(ctx context.Context, assignment competition.Assignment) error {
	if s.observations == nil || s.observationManifests == nil || s.competitionState == nil {
		return nil
	}
	box, err := s.sandboxes.GetSandbox(ctx, assignment.SandboxID)
	if err != nil {
		return err
	}
	raw, err := s.observationManifests.GetRevisionObservationManifest(ctx, box.RevisionID())
	if errors.Is(err, scenario.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	manifest, err := observation.ParseManifest(raw)
	if err != nil {
		return err
	}
	c, err := s.competitionState.GetCompetitionForAssignment(ctx, assignment.ID)
	if err != nil {
		return err
	}
	generation := assignment.SandboxGeneration
	if generation < 1 {
		generation = box.Generation()
	}
	_, err = (&observation.Service{Store: s.observations, Health: s.observationHealth, ExternalRefTemplates: s.observationExternalRefs}).RegisterSandboxSources(ctx, observation.SandboxBinding{
		CompetitionID: c.ID,
		TeamID:        assignment.TeamID,
		ChallengeID:   assignment.ChallengeID,
		AssignmentID:  assignment.ID,
		SandboxID:     assignment.SandboxID,
		Generation:    generation,
		Manifest:      manifest,
		StartedAt:     assignment.CreatedAt,
		UpdatedAt:     time.Now().UTC(),
	})
	return err
}

type observationResponse struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Status        string `json:"status"`
	ExternalRef   string `json:"external_ref,omitempty"`
	CorrelationID string `json:"correlation_id"`
	NodeID        string `json:"node_id"`
	WindowStart   string `json:"window_start"`
	WindowEnd     string `json:"window_end"`
}

func (s *server) listAssignmentObservations(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	assignment, err := s.competition.GetAssignment(r.Context(), r.PathValue("assignment"))
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := s.assignmentObservationSources(r.Context(), assignment)
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]observationResponse, 0, len(items))
	for _, item := range items {
		out = append(out, presentObservation(item, true))
	}
	writeJSON(w, http.StatusOK, map[string]any{"observations": out})
}

func (s *server) assignmentObservationSources(ctx context.Context, assignment competition.Assignment) ([]observation.Source, error) {
	if s.observations == nil || s.competitionState == nil {
		return nil, nil
	}
	c, err := s.competitionState.GetCompetitionForAssignment(ctx, assignment.ID)
	if err != nil {
		return nil, err
	}
	items, err := s.observations.ListObservationSources(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	out := make([]observation.Source, 0, len(items))
	for _, item := range items {
		if item.AssignmentID == assignment.ID {
			out = append(out, item)
		}
	}
	return out, nil
}

func presentObservation(source observation.Source, includeExternalRef bool) observationResponse {
	response := observationResponse{
		ID:            source.ID,
		Type:          string(source.Type),
		Status:        string(source.Status),
		CorrelationID: source.CorrelationID,
		NodeID:        source.NodeID,
		WindowStart:   formatOptionalTime(source.WindowStart),
		WindowEnd:     formatOptionalTime(source.WindowEnd),
	}
	if includeExternalRef {
		response.ExternalRef = source.ExternalRef
	}
	return response
}

func formatOptionalTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func bearerToken(r *http.Request) string {
	value := r.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "Bearer "))
}
func (s *server) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	provided := bearerToken(r)
	if s.adminToken == "" || provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(s.adminToken)) != 1 {
		writeJSON(w, http.StatusUnauthorized, errorEnvelope{Code: "unauthorized", Message: "valid administrator token required"})
		return false
	}
	return true
}
func (s *server) requireTeam(w http.ResponseWriter, r *http.Request, teamID string) bool {
	token := bearerToken(r)
	hash := sha256.Sum256([]byte(token))
	team, err := s.competition.GetTeamByTokenHash(r.Context(), hash[:])
	if err != nil || team.ID != teamID {
		writeJSON(w, http.StatusForbidden, errorEnvelope{Code: "forbidden", Message: "connection does not belong to this team"})
		return false
	}
	return true
}
func (s *server) authorizeConnection(w http.ResponseWriter, r *http.Request) (access.Connection, competition.Assignment, bool) {
	c, err := s.connectionQueries.GetConnection(r.Context(), r.PathValue("connection"))
	if err != nil {
		writeError(w, err)
		return access.Connection{}, competition.Assignment{}, false
	}
	assignment, err := s.competition.GetAssignment(r.Context(), c.AssignmentID)
	if err != nil {
		writeError(w, err)
		return access.Connection{}, competition.Assignment{}, false
	}
	if !s.requireTeam(w, r, assignment.TeamID) {
		return access.Connection{}, competition.Assignment{}, false
	}
	if !s.requireCompetitionRunning(w, r, assignment.ID) {
		return access.Connection{}, competition.Assignment{}, false
	}
	return c, assignment, true
}

func (s *server) requireCompetitionRunning(w http.ResponseWriter, r *http.Request, assignmentID string) bool {
	if s.competitionState == nil {
		writeError(w, errors.New("competition state unavailable"))
		return false
	}
	c, err := s.competitionState.GetCompetitionForAssignment(r.Context(), assignmentID)
	if err != nil {
		writeError(w, err)
		return false
	}
	if c.State != competition.CompetitionRunning {
		writeError(w, sandbox.ErrConflict)
		return false
	}
	return true
}

func presentConnection(c access.Connection, token string) connectionResponse {
	return connectionResponse{ID: c.ID, AssignmentID: c.AssignmentID, SandboxID: c.SandboxID, State: c.State, ExpiresAt: c.ExpiresAt.UTC().Format(time.RFC3339), ProfileToken: token}
}

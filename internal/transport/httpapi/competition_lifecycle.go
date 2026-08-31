package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
)

type competitionCreateRequest struct {
	ID   string                      `json:"id"`
	Name string                      `json:"name"`
	Kind competition.CompetitionKind `json:"kind"`
}
type competitionVersionRequest struct {
	ExpectedVersion int64 `json:"expected_version"`
}
type competitionMemberRequest struct {
	ID              string `json:"id"`
	ExpectedVersion int64  `json:"expected_version"`
}
type competitionPrepareRequest struct {
	ExpectedVersion int64  `json:"expected_version"`
	PreflightID     string `json:"preflight_id"`
}
type competitionPreflightRunRequest struct {
	ExpectedVersion int64 `json:"expected_version"`
}
type competitionReadyRequest struct {
	ExpectedVersion int64  `json:"expected_version"`
	PreparationID   string `json:"preparation_id"`
}
type competitionArchiveRequest struct {
	ExpectedVersion int64 `json:"expected_version"`
	Clean           bool  `json:"clean"`
}
type competitionAbortRequest struct {
	ExpectedCompetitionVersion int64  `json:"expected_competition_version"`
	ExpectedPreparationVersion int64  `json:"expected_preparation_version"`
	Reason                     string `json:"reason"`
}
type competitionAbortRetryRequest struct {
	OperationID                string `json:"operation_id"`
	ExpectedCompetitionVersion int64  `json:"expected_competition_version"`
	ExpectedPreparationVersion int64  `json:"expected_preparation_version"`
	ExpectedOperationVersion   int64  `json:"expected_operation_version"`
}

func (s *server) lifecycleCommand(w http.ResponseWriter, r *http.Request, action string, fn func(context.Context) (any, error)) {
	if !s.requireAdmin(w, r) {
		return
	}
	if strings.TrimSpace(r.Header.Get(idempotencyKeyHeader)) == "" {
		writeInvalid(w, idempotencyKeyHeader+" header is required")
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader))
	subjectID := r.PathValue("competition")
	if s.competitionIdempotency != nil {
		if raw, found, err := s.competitionIdempotency.GetCompetitionCommand(r.Context(), action, subjectID, key); err != nil {
			writeError(w, err)
			return
		} else if found {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write(raw)
			return
		}
	}
	result, err := fn(competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: action, ResourceType: "competition", ResourceID: subjectID}))
	if err != nil {
		writeError(w, err)
		return
	}
	if s.competitionIdempotency != nil {
		raw, marshalErr := json.Marshal(result)
		if marshalErr != nil {
			writeError(w, marshalErr)
			return
		}
		if saveErr := s.competitionIdempotency.SaveCompetitionCommand(r.Context(), action, subjectID, key, raw); saveErr != nil {
			writeError(w, saveErr)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (s *server) createCompetition(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if strings.TrimSpace(r.Header.Get(idempotencyKeyHeader)) == "" {
		writeInvalid(w, idempotencyKeyHeader+" header is required")
		return
	}
	var body competitionCreateRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader))
	if s.competitionIdempotency != nil {
		if raw, found, err := s.competitionIdempotency.GetCompetitionCommand(r.Context(), "competition.create", body.ID, key); err != nil {
			writeError(w, err)
			return
		} else if found {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(raw)
			return
		}
	}
	kind := body.Kind
	if kind == "" {
		kind = competition.CompetitionKindCompetition
	}
	if kind != competition.CompetitionKindCompetition && kind != competition.CompetitionKindTrial {
		writeInvalid(w, "invalid competition kind")
		return
	}
	c, err := s.competitionLifecycle.Create(r.Context(), body.ID, body.Name, kind)
	if err != nil {
		writeError(w, err)
		return
	}
	if s.competitionIdempotency != nil {
		raw, marshalErr := json.Marshal(c)
		if marshalErr != nil {
			writeError(w, marshalErr)
			return
		}
		if saveErr := s.competitionIdempotency.SaveCompetitionCommand(r.Context(), "competition.create", body.ID, key, raw); saveErr != nil {
			writeError(w, saveErr)
			return
		}
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *server) getCompetition(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	c, err := s.competitionLifecycle.Get(r.Context(), r.PathValue("competition"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *server) listCompetitions(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	list, err := s.competitionLifecycle.List(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"competitions": list})
}

func (s *server) getCompetitionPreparationView(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	view, err := s.competitionLifecycle.GetPreparationView(r.Context(), r.PathValue("competition"), r.PathValue("preparation"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *server) getCompetitionPreparation(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	p, err := s.competitionLifecycle.GetPreparationByCompetition(r.Context(), r.PathValue("competition"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *server) replaceCompetitionPreparationItem(w http.ResponseWriter, r *http.Request) {
	s.lifecycleCommand(w, r, "competition.preparation.replace", func(ctx context.Context) (any, error) {
		result := map[string]string{"competition_id": r.PathValue("competition"), "preparation_id": r.PathValue("preparation"), "item_id": r.PathValue("item")}
		return result, s.competitionLifecycle.RequestReplacement(ctx, result["competition_id"], result["preparation_id"], result["item_id"])
	})
}

func (s *server) freezeCompetition(w http.ResponseWriter, r *http.Request) {
	var body competitionVersionRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	s.lifecycleCommand(w, r, "competition.freeze", func(ctx context.Context) (any, error) {
		return s.competitionLifecycle.Freeze(ctx, r.PathValue("competition"), body.ExpectedVersion)
	})
}

func (s *server) addCompetitionTeam(w http.ResponseWriter, r *http.Request) {
	var body competitionMemberRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	s.lifecycleCommand(w, r, "competition.team.add", func(ctx context.Context) (any, error) {
		return map[string]any{"competition_id": r.PathValue("competition"), "team_id": body.ID}, s.competitionLifecycle.AddTeam(ctx, r.PathValue("competition"), body.ID, body.ExpectedVersion)
	})
}

func (s *server) addCompetitionChallenge(w http.ResponseWriter, r *http.Request) {
	var body competitionMemberRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	s.lifecycleCommand(w, r, "competition.challenge.add", func(ctx context.Context) (any, error) {
		return map[string]any{"competition_id": r.PathValue("competition"), "challenge_id": body.ID}, s.competitionLifecycle.AddChallenge(ctx, r.PathValue("competition"), body.ID, body.ExpectedVersion)
	})
}

func (s *server) saveCompetitionPreflight(w http.ResponseWriter, r *http.Request) {
	var report competition.PreflightReport
	if err := decodeJSON(w, r, &report); err != nil {
		decodeError(w, err)
		return
	}
	s.lifecycleCommand(w, r, "competition.preflight", func(ctx context.Context) (any, error) {
		return map[string]any{"id": report.ID, "passed": report.Passed()}, s.competitionLifecycle.SavePreflight(ctx, r.PathValue("competition"), report)
	})
}

func (s *server) runCompetitionPreflight(w http.ResponseWriter, r *http.Request) {
	var body competitionPreflightRunRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	if body.ExpectedVersion < 1 {
		writeInvalid(w, "expected_version must be at least 1")
		return
	}
	s.lifecycleCommand(w, r, "competition.preflight.run", func(ctx context.Context) (any, error) {
		return s.competitionPreflight.Run(ctx, r.PathValue("competition"), body.ExpectedVersion)
	})
}

func (s *server) beginCompetitionPreparation(w http.ResponseWriter, r *http.Request) {
	var body competitionPrepareRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	s.lifecycleCommand(w, r, "competition.prepare", func(ctx context.Context) (any, error) {
		return s.competitionLifecycle.BeginPreparation(ctx, r.PathValue("competition"), body.ExpectedVersion, body.PreflightID)
	})
}

func (s *server) markCompetitionReady(w http.ResponseWriter, r *http.Request) {
	var body competitionReadyRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	s.lifecycleCommand(w, r, "competition.ready", func(ctx context.Context) (any, error) {
		return s.competitionLifecycle.MarkPreparationReady(ctx, r.PathValue("competition"), body.PreparationID, body.ExpectedVersion)
	})
}

func (s *server) openCompetition(w http.ResponseWriter, r *http.Request) {
	s.versionLifecycle(w, r, "competition.open", s.competitionLifecycle.Open)
}
func (s *server) endCompetition(w http.ResponseWriter, r *http.Request) {
	s.versionLifecycle(w, r, "competition.end", s.competitionLifecycle.End)
}
func (s *server) destroyCompetition(w http.ResponseWriter, r *http.Request) {
	s.versionLifecycle(w, r, "competition.destroy", s.competitionLifecycle.Destroy)
}
func (s *server) versionLifecycle(w http.ResponseWriter, r *http.Request, action string, fn func(context.Context, string, int64) (competition.Competition, error)) {
	var body competitionVersionRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	s.lifecycleCommand(w, r, action, func(ctx context.Context) (any, error) {
		return fn(ctx, r.PathValue("competition"), body.ExpectedVersion)
	})
}

func (s *server) archiveCompetition(w http.ResponseWriter, r *http.Request) {
	var body competitionArchiveRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	s.lifecycleCommand(w, r, "competition.archive", func(ctx context.Context) (any, error) {
		return s.competitionLifecycle.Archive(ctx, r.PathValue("competition"), body.ExpectedVersion, body.Clean)
	})
}

func (s *server) discardCompetition(w http.ResponseWriter, r *http.Request) {
	s.versionLifecycle(w, r, "competition.discard", s.competitionLifecycle.Discard)
}

func (s *server) abortCompetitionPreparation(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader))
	if key == "" || len(key) > 256 {
		writeInvalid(w, idempotencyKeyHeader+" header is required and must be at most 256 bytes")
		return
	}
	var body competitionAbortRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	command := competition.AbortPreparationCommand{
		CompetitionID: r.PathValue("competition"), PreparationID: r.PathValue("preparation"),
		ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, ExpectedPreparationVersion: body.ExpectedPreparationVersion,
		Reason: body.Reason, IdempotencyKey: key,
	}
	if strings.TrimSpace(command.Reason) == "" || len(strings.TrimSpace(command.Reason)) > competition.MaxAbortReasonBytes {
		writeInvalid(w, "reason is required and must be at most 512 bytes")
		return
	}
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: command.PreparationID})
	result, err := s.competitionAbort.AbortPreparation(ctx, command)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (s *server) retryCompetitionPreparationAbort(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader))
	if key == "" || len(key) > 256 {
		writeInvalid(w, idempotencyKeyHeader+" header is required and must be at most 256 bytes")
		return
	}
	var body competitionAbortRetryRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	command := competition.RetryPreparationAbortCommand{
		CompetitionID: r.PathValue("competition"), PreparationID: r.PathValue("preparation"), OperationID: body.OperationID,
		ExpectedCompetitionVersion: body.ExpectedCompetitionVersion, ExpectedPreparationVersion: body.ExpectedPreparationVersion,
		ExpectedOperationVersion: body.ExpectedOperationVersion, IdempotencyKey: key,
	}
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort.retry", ResourceType: "preparation", ResourceID: command.PreparationID})
	result, err := s.competitionAbort.RetryPreparationAbort(ctx, command)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (s *server) getCompetitionPreparationAbort(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	status, err := s.competitionAbort.GetPreparationAbortStatus(r.Context(), r.PathValue("competition"), r.PathValue("preparation"), r.PathValue("operation"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

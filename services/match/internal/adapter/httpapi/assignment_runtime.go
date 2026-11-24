package httpapi

import (
	"context"
	"errors"
	appreset "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"net/http"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

// runtimeJournal is what the administrator's runtime view reads: where a
// topology was placed and the newest journal row for it.
type runtimeJournal interface {
	Placement(ctx context.Context, topology string) (worker string, placedAt time.Time, placed bool, err error)
	FindLatest(ctx context.Context, topology string) (*reconcile.RuntimeOperation, error)
}

// RuntimeJournal joins the placement record and the operation journal.
type RuntimeJournal struct {
	Placements interface {
		Placement(context.Context, string) (string, time.Time, bool, error)
	}
	Operations interface {
		FindLatest(context.Context, string) (*reconcile.RuntimeOperation, error)
	}
	// Residues, when set, adds the administrator's acknowledgements to the view.
	Residues interface {
		ResidueRecords(context.Context, string) (map[int]appreset.ResidueRecord, error)
	}
}

// ResidueRecords reports acknowledged residue; a journal without the record reports none.
func (j RuntimeJournal) ResidueRecords(ctx context.Context, assignment string) (map[int]appreset.ResidueRecord, error) {
	if j.Residues == nil {
		return nil, nil
	}
	return j.Residues.ResidueRecords(ctx, assignment)
}

func (j RuntimeJournal) Placement(ctx context.Context, topology string) (string, time.Time, bool, error) {
	return j.Placements.Placement(ctx, topology)
}
func (j RuntimeJournal) FindLatest(ctx context.Context, topology string) (*reconcile.RuntimeOperation, error) {
	return j.Operations.FindLatest(ctx, topology)
}

type runtimeOperationView struct {
	Intent     string `json:"intent"`
	Status     string `json:"status"`
	RunID      string `json:"run_id,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	ErrorClass string `json:"error_class,omitempty"`
	Attempts   int    `json:"attempts"`
	// Retries counts earlier attempts of this release that failed on the worker.
	Retries int `json:"retries"`
}

type runtimeGenerationView struct {
	Generation int                   `json:"generation"`
	Topology   string                `json:"topology"`
	Worker     *string               `json:"worker"`
	PlacedAt   *time.Time            `json:"placed_at,omitempty"`
	Diagnosis  string                `json:"diagnosis"`
	Operation  *runtimeOperationView `json:"operation"`
	// Residue is set when an administrator has acknowledged this generation as stranded. It is a record of that
	// decision, not a statement about the worker: until ResolvedAt appears nothing about the generation is proved.
	Residue *appreset.ResidueRecord `json:"residue,omitempty"`
}

type runtimeResetView struct {
	ID            string    `json:"id"`
	Status        string    `json:"status"`
	OldGeneration int       `json:"old_generation"`
	NewGeneration *int      `json:"new_generation,omitempty"`
	Failure       string    `json:"failure,omitempty"`
	AbandonReason string    `json:"abandon_reason,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type assignmentRuntimeView struct {
	AssignmentID string                  `json:"assignment_id"`
	Generation   int                     `json:"generation"`
	Reset        *runtimeResetView       `json:"reset,omitempty"`
	Generations  []runtimeGenerationView `json:"generations"`
}

// handleAssignmentRuntime shows an administrator, for every generation of an
// environment, the topology name Sysbox knows it by, the worker that holds
// it, and the newest journal row with what it is waiting for. A reset or
// cleanup that does not advance is explained by the oldest generation whose
// diagnosis is not settled. It reads only the control plane's own records.
func (s *Server) handleAssignmentRuntime(w http.ResponseWriter, r *http.Request) {
	if s.runtime == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("runtime journal unavailable"))
		return
	}
	row, err := s.assignments.GetAssignment(r.Context(), r.PathValue("assignment_id"))
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	a := row.Assignment
	principal := authentication.Principal(r.Context())
	if principal.Kind == identity.Service {
		// A scoring service reads only whether each generation ran, and only for its own campaign.
		if !authorization.CanReadRuntime(principal, a.CampaignID) {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		s.writeRuntimeSummary(w, r, a)
		return
	}
	view := assignmentRuntimeView{AssignmentID: a.ID, Generation: a.Generation, Generations: []runtimeGenerationView{}}
	if s.resetter != nil {
		requests, err := s.resetter.ListRequests(r.Context(), authentication.Principal(r.Context()), a.ID)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("reset status unavailable"))
			return
		}
		if len(requests) > 0 {
			latest := resetResponse(requests[0])
			view.Reset = &runtimeResetView{
				ID: latest.ID, Status: latest.Status, OldGeneration: latest.OldGeneration,
				NewGeneration: latest.NewGeneration, Failure: latest.Failure,
				AbandonReason: latest.AbandonReason,
				CreatedAt:     latest.CreatedAt, UpdatedAt: latest.UpdatedAt,
			}
		}
	}
	var residues map[int]appreset.ResidueRecord
	if source, ok := s.runtime.(interface {
		ResidueRecords(context.Context, string) (map[int]appreset.ResidueRecord, error)
	}); ok {
		var err error
		if residues, err = source.ResidueRecords(r.Context(), a.ID); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	for generation := a.Generation; generation >= 0; generation-- {
		topology, err := a.TopologyForGeneration(generation)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		entry := runtimeGenerationView{Generation: generation, Topology: topology, Diagnosis: "not_started"}
		if record, ok := residues[generation]; ok {
			entry.Residue = &record
		}
		worker, placedAt, placed, err := s.runtime.Placement(r.Context(), topology)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if placed {
			entry.Worker, entry.PlacedAt = &worker, &placedAt
		}
		op, err := s.runtime.FindLatest(r.Context(), topology)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if op != nil {
			entry.Diagnosis = string(reconcile.DiagnoseRuntimeOperation(*op))
			entry.Operation = &runtimeOperationView{Intent: string(op.Intent), Status: string(op.Status),
				RunID: op.ExternalRef, ErrorCode: op.LastError, ErrorClass: op.ErrorClass, Attempts: op.Attempts, Retries: op.Retry}
		}
		view.Generations = append(view.Generations, entry)
	}
	writeJSON(w, http.StatusOK, view)
}

// runtimeSummaryView is what the scoring service gets: no worker, topology, journal row or reset detail.
type runtimeSummaryView struct {
	AssignmentID string                     `json:"assignment_id"`
	Generation   int                        `json:"generation"`
	Generations  []runtimeSummaryGeneration `json:"generations"`
}

type runtimeSummaryGeneration struct {
	Generation int    `json:"generation"`
	Diagnosis  string `json:"diagnosis"`
	HasRuntime bool   `json:"has_runtime"`
}

func (s *Server) writeRuntimeSummary(w http.ResponseWriter, r *http.Request, a campaign.Assignment) {
	view := runtimeSummaryView{AssignmentID: a.ID, Generation: a.Generation, Generations: []runtimeSummaryGeneration{}}
	for generation := a.Generation; generation >= 0; generation-- {
		topology, err := a.TopologyForGeneration(generation)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		entry := runtimeSummaryGeneration{Generation: generation, Diagnosis: "not_started"}
		_, _, placed, err := s.runtime.Placement(r.Context(), topology)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		op, err := s.runtime.FindLatest(r.Context(), topology)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if op != nil {
			entry.Diagnosis = string(reconcile.DiagnoseRuntimeOperation(*op))
		}
		entry.HasRuntime = placed || op != nil
		view.Generations = append(view.Generations, entry)
	}
	writeJSON(w, http.StatusOK, view)
}

// Package provision separates resource provisioning from read-only package access.
package provision

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/coordination"
)

var ErrNotPrepared = errors.New("接入包尚未生成或已失效，请先生成接入包")

type Package struct {
	AssignmentID       string `json:"assignment_id"`
	TeamID             string `json:"team_id"`
	ScenarioRevisionID string `json:"scenario_revision_id"`
	WireGuardConfig    string `json:"wireguard_config"`
	Task               string `json:"task"`
	AgentsMarkdown     string `json:"agents_md"`
	WireGuardSkill     string `json:"wireguard_skill_md"`
	FlagSkill          string `json:"flag_skill_md"`
	BundleZipBase64    string `json:"bundle_zip_base64"`
}
type Record struct {
	Version   int64
	ExpiresAt time.Time
	Payload   Package
}
type Repository interface {
	ReadPackage(context.Context, string) (Record, error)
	SavePackage(context.Context, string, Record) error
}
type Validator func(context.Context, string) (int64, time.Time, error)
type Builder func(context.Context, string) (Package, error)

// Receipt records only the side effect created by this build. Compensation
// executes inside the caller-owned scope and must not reacquire that scope.
type Receipt struct{ Compensate func(context.Context) error }
type ReceiptBuilder func(context.Context, string) (Package, Receipt, error)

type Service struct {
	gate         sync.Locker
	coordinator  coordination.Coordinator
	cleanup      func(context.Context, string) error
	repo         Repository
	validate     Validator
	build        Builder
	buildReceipt ReceiptBuilder
}

func New(repo Repository, validate Validator, build Builder) *Service {
	return &Service{repo: repo, validate: validate, build: build, gate: &sync.Mutex{}}
}

// NewWithReceipt makes compensation ownership explicit. Builders must return
// the receipt even when a later assembly step fails.
func NewWithReceipt(repo Repository, validate Validator, build ReceiptBuilder) *Service {
	return &Service{repo: repo, validate: validate, buildReceipt: build, gate: &sync.Mutex{}}
}
func (s *Service) Read(ctx context.Context, id string) (Package, error) {
	version, _, err := s.validate(ctx, id)
	if err != nil {
		return Package{}, err
	}
	r, err := s.repo.ReadPackage(ctx, id)
	if err != nil {
		return Package{}, err
	}
	if r.Version != version || !time.Now().Before(r.ExpiresAt) {
		return Package{}, ErrNotPrepared
	}
	return r.Payload, nil
}
func (s *Service) Ensure(ctx context.Context, id string) (result Package, resultErr error) {
	if s.coordinator != nil {
		err := s.coordinator.Run(ctx, id, func(runCtx context.Context) error {
			result, resultErr = s.ensure(runCtx, id)
			return resultErr
		})
		return result, err
	}
	if s.gate != nil {
		s.gate.Lock()
		defer s.gate.Unlock()
	}
	return s.ensure(ctx, id)
}

func (s *Service) ensure(ctx context.Context, id string) (result Package, resultErr error) {
	version, expires, err := s.validate(ctx, id)
	if err != nil {
		return Package{}, err
	}
	if r, err := s.repo.ReadPackage(ctx, id); err == nil && r.Version == version && time.Now().Before(r.ExpiresAt) {
		return r.Payload, nil
	} else if err != nil && !errors.Is(err, ErrNotPrepared) {
		return Package{}, err
	}
	var p Package
	var receipt Receipt
	if s.buildReceipt != nil {
		p, receipt, err = s.buildReceipt(ctx, id)
	} else {
		p, err = s.build(ctx, id)
	}
	saved := false
	defer func() {
		if saved {
			return
		}
		if receipt.Compensate != nil {
			bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			resultErr = errors.Join(resultErr, receipt.Compensate(bounded))
		} else if s.buildReceipt == nil && s.cleanup != nil {
			resultErr = errors.Join(resultErr, s.compensate(ctx, id))
		}
	}()
	if err != nil {
		return Package{}, err
	}
	current, _, err := s.validate(ctx, id)
	if err != nil {
		return Package{}, err
	}
	if current != version {
		return Package{}, ErrNotPrepared
	}
	if err := s.repo.SavePackage(ctx, id, Record{Version: version, ExpiresAt: expires, Payload: p}); err != nil {
		return Package{}, err
	}
	saved = true
	return p, nil
}

// CoordinateWith installs the cancellation-aware resource coordinator used by
// R5. The legacy Coordinate method remains available for single-controller
// wiring until all callers migrate.
func (s *Service) CoordinateWith(c coordination.Coordinator, cleanup ...func(context.Context, string) error) *Service {
	s.coordinator = c
	if len(cleanup) > 0 {
		s.cleanup = cleanup[0]
	}
	return s
}

// Coordinate makes grant creation mutually exclusive with lifecycle mutations
// in the single control-plane process. Cleanup runs while the same lock is held.
func (s *Service) Coordinate(gate sync.Locker, cleanup func(context.Context, string) error) *Service {
	s.gate = gate
	s.cleanup = cleanup
	return s
}

func (s *Service) compensate(ctx context.Context, id string) error {
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	return s.cleanup(bounded, id)
}

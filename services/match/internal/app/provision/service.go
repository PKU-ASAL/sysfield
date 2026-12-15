// Package provision separates resource provisioning from read-only package access.
package provision

import (
	"context"
	"errors"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
)

var ErrNotPrepared = errors.New("接入包尚未生成或已失效，需要重新生成")

type Package struct {
	AssignmentID       string `json:"assignment_id"`
	TeamID             string `json:"team_id"`
	ScenarioRevisionID string `json:"scenario_revision_id"`
	WireGuardConfig    string `json:"wireguard_config"`
	Task               string `json:"task"`
	AgentsMarkdown     string `json:"agents_md"`
	WireGuardSkill     string `json:"wireguard_skill_md"`
	FlagSkill          string `json:"flag_skill_md"`
	// AccessToken is the assignment+generation bound Agent credential bundled
	// into the package's .env. It is stored only inside the encrypted package
	// payload and never returned as a top-level response field.
	AccessToken     string `json:"access_token,omitempty"`
	BundleZipBase64 string `json:"bundle_zip_base64"`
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

// Receipt records only the side effect created by this build. Compensation
// executes inside the caller-owned scope and must not reacquire that scope.
type Receipt struct{ Compensate func(context.Context) error }
type ReceiptBuilder func(context.Context, string) (Package, Receipt, error)

type Service struct {
	coordinator  coordination.Coordinator
	repo         Repository
	validate     Validator
	buildReceipt ReceiptBuilder
}

// NewWithReceipt makes compensation ownership explicit. Builders must return
// the receipt even when a later assembly step fails.
func NewWithReceipt(repo Repository, validate Validator, build ReceiptBuilder) *Service {
	return &Service{repo: repo, validate: validate, buildReceipt: build, coordinator: coordination.NewKeyed()}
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
	err := s.coordinator.Run(ctx, id, func(runCtx context.Context) error {
		result, resultErr = s.ensure(runCtx, id)
		return resultErr
	})
	return result, err
}

// StoreToken attaches the package's Agent credential to an already prepared
// package, without minting a second WireGuard peer. An administrator may have
// prepared the profile first; the contestant flow adds the .env token in place.
// The bool is false when another caller already stored one, so the caller can
// revoke the credential it just issued.
func (s *Service) StoreToken(ctx context.Context, id, token string) (result Package, stored bool, resultErr error) {
	err := s.coordinator.Run(ctx, id, func(runCtx context.Context) error {
		version, _, err := s.validate(runCtx, id)
		if err != nil {
			return err
		}
		r, err := s.repo.ReadPackage(runCtx, id)
		if err != nil {
			return err
		}
		if r.Version != version || !time.Now().Before(r.ExpiresAt) {
			return ErrNotPrepared
		}
		if r.Payload.AccessToken != "" {
			result, stored = r.Payload, false
			return nil
		}
		r.Payload.AccessToken = token
		if err := s.repo.SavePackage(runCtx, id, r); err != nil {
			return err
		}
		result, stored = r.Payload, true
		return nil
	})
	return result, stored, err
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
	p, receipt, err := s.buildReceipt(ctx, id)
	saved := false
	defer func() {
		if saved {
			return
		}
		if receipt.Compensate != nil {
			bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			resultErr = errors.Join(resultErr, receipt.Compensate(bounded))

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

// CoordinateWith installs shared assignment ownership.
func (s *Service) CoordinateWith(c coordination.Coordinator) *Service {
	s.coordinator = c
	return s
}

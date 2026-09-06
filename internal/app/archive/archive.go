// Package archive is the app-layer use case for C6
// (docs/design/agent-native-and-access.md): the "归档" step that closes a
// campaign out cleanly. It does nothing but flip the campaign's state machine
// to archived; every topology destroy and every unfinished-assignment abandon
// happens on the reconciler's next round through campaign.decideArchived, not
// here.
//
// The use case never touches assignments, never derives anything, and never
// decides a terminal outcome. Those all belong to campaign.Decide, so an
// archived campaign's cleanup is derived from storage by the reconciler the
// same way everything else is.
package archive

import (
	"context"
	"errors"
	"fmt"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// ErrCampaignNotFound reports that a campaign id resolves to no campaign — a
// client mistake (404), distinct from the internal errors that should surface
// as 500.
var ErrCampaignNotFound = errors.New("archive: campaign not found")

// ErrInvalidState reports a campaign whose state cannot move to archived:
// draft never committed, committed never opened, and discarded already ended
// without ever opening. The HTTP adapter maps it to 409.
var ErrInvalidState = errors.New("archive: campaign cannot be archived from its current state")

// CampaignCatalog resolves a campaign id back to its current state and
// optimistic version.
type CampaignCatalog interface {
	GetCampaign(ctx context.Context, campaignID string) (campaign.Campaign, int64, error)
}

// CampaignStateStore moves a campaign to `to` using an optimistic version
// check: ok=false when another writer already changed it (not an error).
type CampaignStateStore interface {
	UpdateCampaignState(ctx context.Context, campaignID string, to campaign.State, expectedVersion int64) (ok bool, err error)
}

// UseCase is the archive orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type UseCase struct {
	catalog CampaignCatalog
	store   CampaignStateStore
}

// New builds a UseCase over the given ports.
func New(catalog CampaignCatalog, store CampaignStateStore) *UseCase {
	return &UseCase{catalog: catalog, store: store}
}

// Archive moves a campaign to archived. It touches only the campaign's own
// state: an open campaign is closed first (open → closed → archived), a
// closed one archives directly, and an already-archived one is a no-op.
// draft, committed and discarded campaigns cannot be archived because none of
// them ever opened.
func (u *UseCase) Archive(ctx context.Context, campaignID string) (campaign.State, error) {
	c, version, err := u.catalog.GetCampaign(ctx, campaignID)
	if errors.Is(err, ErrCampaignNotFound) {
		return "", fmt.Errorf("%w: %s", ErrCampaignNotFound, campaignID)
	}
	if err != nil {
		return "", fmt.Errorf("archive: get campaign %s: %w", campaignID, err)
	}

	switch c.State {
	case campaign.StateArchived:
		// Idempotent: archiving an already-archived campaign succeeds without
		// touching the store.
		return campaign.StateArchived, nil
	case campaign.StateOpen:
		if err := c.TransitionTo(campaign.StateClosed); err != nil {
			return "", invalidState(c.State)
		}
		if err := c.TransitionTo(campaign.StateArchived); err != nil {
			return "", invalidState(c.State)
		}
	case campaign.StateClosed:
		if err := c.TransitionTo(campaign.StateArchived); err != nil {
			return "", invalidState(c.State)
		}
	default:
		return "", invalidState(c.State)
	}

	ok, err := u.store.UpdateCampaignState(ctx, campaignID, campaign.StateArchived, version)
	if err != nil {
		return "", fmt.Errorf("archive: update campaign %s state: %w", campaignID, err)
	}
	if !ok {
		// A lost CAS means another writer archived first; the outcome is
		// identical, so this is a benign no-op, not an error.
		return campaign.StateArchived, nil
	}
	return campaign.StateArchived, nil
}

// invalidState wraps the current state in ErrInvalidState so callers (and the
// HTTP adapter) can recognise "cannot archive" without inspecting the state
// string.
func invalidState(s campaign.State) error {
	return fmt.Errorf("%w: %s", ErrInvalidState, s)
}

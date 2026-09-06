// Package open is the app-layer use case for C4
// (docs/design/agent-native-and-access.md): the "开赛" step that moves a
// committed campaign to open, so grantAccess will hand out credentials. It is
// the mirror image of archive — archive closes a campaign out, open begins its
// access window. The use case only flips one campaign's state machine; nothing
// else happens here.
package open

import (
	"context"
	"errors"
	"fmt"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// ErrInvalidState reports a campaign whose state cannot move to open: only a
// committed campaign can open — draft never committed, open already open, and
// closed/archived/discarded are already past. The HTTP adapter maps it to 409.
var ErrInvalidState = errors.New("open: campaign cannot be opened from its current state")

// CampaignCatalog resolves a campaign id back to its current state and
// optimistic version.
type CampaignCatalog interface {
	GetCampaign(ctx context.Context, campaignID string) (campaign.Campaign, int64, error)
}

// CampaignStateStore moves a campaign to `to` using an optimistic version
// check: ok=false when another writer already changed it (not an error).
type CampaignStateStore interface {
	UpdateCampaignState(ctx context.Context, campaignID string, to campaign.State, expectedVersion int64) (bool, error)
}

// UseCase is the open orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type UseCase struct {
	catalog CampaignCatalog
	store   CampaignStateStore
}

// New builds a UseCase over the given ports.
func New(catalog CampaignCatalog, store CampaignStateStore) *UseCase {
	return &UseCase{catalog: catalog, store: store}
}

// Open moves a committed campaign to open. An already-open campaign is a no-op
// and never touches the store; any other state (draft, closed, archived,
// discarded) cannot open.
func (u *UseCase) Open(ctx context.Context, campaignID string) (campaign.State, error) {
	c, version, err := u.catalog.GetCampaign(ctx, campaignID)
	if errors.Is(err, campaign.ErrNotFound) {
		return "", fmt.Errorf("%w: %s", campaign.ErrNotFound, campaignID)
	}
	if err != nil {
		return "", fmt.Errorf("open: get campaign %s: %w", campaignID, err)
	}

	switch c.State {
	case campaign.StateOpen:
		// Idempotent: opening an already-open campaign succeeds without
		// touching the store.
		return campaign.StateOpen, nil
	case campaign.StateCommitted:
		if err := c.TransitionTo(campaign.StateOpen); err != nil {
			return "", invalidState(c.State)
		}
	default:
		return "", invalidState(c.State)
	}

	ok, err := u.store.UpdateCampaignState(ctx, campaignID, campaign.StateOpen, version)
	if err != nil {
		return "", fmt.Errorf("open: update campaign %s state: %w", campaignID, err)
	}
	if !ok {
		// A lost CAS means another writer opened first; the outcome is
		// identical, so this is a benign no-op, not an error.
		return campaign.StateOpen, nil
	}
	return campaign.StateOpen, nil
}

// invalidState wraps the current state in ErrInvalidState so callers (and the
// HTTP adapter) can recognise "cannot open" without inspecting the state
// string.
func invalidState(s campaign.State) error {
	return fmt.Errorf("%w: %s", ErrInvalidState, s)
}

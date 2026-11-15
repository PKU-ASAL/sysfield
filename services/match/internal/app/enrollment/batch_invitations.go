package enrollment

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
)

var ErrBatchInvitations = errors.New("invalid batch invitation request")

const MaxBatchInvitations = 500

type InvitationDraft struct{ TeamID, Digest string }
type IssuedInvitation struct {
	TeamID     string    `json:"team_id"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Invitation string    `json:"invitation"`
	ExpiresAt  time.Time `json:"expires_at"`
}
type SkippedInvitation struct {
	TeamID string `json:"team_id"`
	Reason string `json:"reason"`
}
type BatchInvitations struct {
	Issued  []IssuedInvitation  `json:"issued"`
	Skipped []SkippedInvitation `json:"skipped"`
}
type BatchInvitationStore interface {
	ReissueInvitations(context.Context, string, string, []InvitationDraft) (BatchInvitations, error)
}

// IssueBatch exposes plaintext only after the digest-only transaction succeeds.
func IssueBatch(ctx context.Context, store BatchInvitationStore, campaign, actor string, ids []string) (BatchInvitations, error) {
	if len(ids) == 0 || len(ids) > MaxBatchInvitations {
		return BatchInvitations{}, ErrBatchInvitations
	}
	ids = append([]string(nil), ids...)
	sort.Strings(ids)
	for i, id := range ids {
		if strings.TrimSpace(id) != id || id == "" || len(id) > 128 || (i > 0 && id == ids[i-1]) {
			return BatchInvitations{}, ErrBatchInvitations
		}
	}
	drafts := make([]InvitationDraft, 0, len(ids))
	raws := map[string]string{}
	for _, id := range ids {
		raw, err := secret("invite_")
		if err != nil {
			return BatchInvitations{}, err
		}
		raws[id] = raw
		drafts = append(drafts, InvitationDraft{TeamID: id, Digest: Digest(raw)})
	}
	result, err := store.ReissueInvitations(ctx, campaign, actor, drafts)
	if err != nil {
		return BatchInvitations{}, err
	}
	for i := range result.Issued {
		result.Issued[i].Invitation = raws[result.Issued[i].TeamID]
	}
	return result, nil
}

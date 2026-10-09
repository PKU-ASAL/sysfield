// Package matches defines read contracts for finalized competition pairings.
package matches

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

type Reader interface {
	ListMatches(context.Context, string) ([]campaign.Match, error)
}

package enrollment

import (
	"context"
	"errors"
	"strings"
)

type NameChange struct{ CampaignID, TeamID, Name, ExpectedName, ActorID string }
type NameStore interface {
	Rename(context.Context, NameChange) error
}
type Names struct{ Store NameStore }

func (s Names) Rename(ctx context.Context, input NameChange) error {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 128 {
		return errors.New("队名不能为空且最多 128 字节")
	}
	return s.Store.Rename(ctx, input)
}

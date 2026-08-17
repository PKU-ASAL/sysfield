package competition

import (
	"context"
)

type CompetitionRepository interface {
	CreateTeam(context.Context, Team) error
	GetTeamByTokenHash(context.Context, []byte) (Team, error)
	CreateChallenge(context.Context, Challenge) error
	CreateAssignment(context.Context, Assignment) error
	GetAssignment(context.Context, string) (Assignment, error)
	ListAssignments(context.Context) ([]Assignment, error)
	AppendAuditEvent(context.Context, string, string, string, string, string) error
}

package httpapi

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/adapter/ctfd"
	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/scoring"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"time"
)

type CampaignReader interface {
	GetCampaignDetail(context.Context, string) (postgres.CampaignDetailRow, error)
	ListCampaigns(context.Context) ([]postgres.CampaignRow, error)
}
type AssignmentReader interface {
	ListAssignments(context.Context, string) ([]postgres.AssignmentRow, error)
	GetAssignment(context.Context, string) (postgres.AssignmentRow, error)
	ListAssignmentsForTeam(context.Context, string, string) ([]postgres.AssignmentRow, error)
	GetAssignmentByTriple(context.Context, string, string, string) (postgres.AssignmentRow, error)
	ListEvents(context.Context, string) ([]postgres.EventRow, error)
	ListObservations(context.Context, string) ([]postgres.ObservationRow, error)
	ListCanaryCandidates(context.Context) ([]canary.Candidate, error)
	ActivateAssignment(context.Context, string, string, string) ([]string, error)
}
type ParticipantStore interface {
	TeamName(context.Context, string, string) (string, error)
	UpsertUsers(context.Context, []postgres.UserProfile) error
}
type AccessCodeStore interface {
	ReadAccessCode(context.Context, string) (postgres.AccessCode, error)
	SaveAccessCode(context.Context, string, string, string, bool) (postgres.AccessCode, error)
}
type observer interface {
	Observe(ctx context.Context, topologyName string) (*campaign.TopologyStatus, error)
}

type scenarioReader interface {
	ListScenarios(ctx context.Context) ([]scenario.Revision, error)
	GetScenario(ctx context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error)
}

type publisher interface {
	Publish(ctx context.Context, files scenario.BundleFiles, metadata map[string]string, flags []campaign.FlagSpec) (scenario.Revision, error)
}

type builder interface {
	Build(ctx context.Context, masterKey []byte, input buildcampaign.Input) (buildcampaign.Result, error)
	AddTeam(ctx context.Context, masterKey []byte, input buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error)
}

type archiver interface {
	Archive(ctx context.Context, campaignID string) (campaign.State, error)
}

type opener interface {
	Open(ctx context.Context, campaignID string) (campaign.State, error)
}

type accessUseCase interface {
	GrantAccess(ctx context.Context, assignmentID string) (appaccess.Grant, error)
	RevokeAccess(ctx context.Context, assignmentID string) error
}

type resetter interface {
	Reset(ctx context.Context, assignmentID string) (int, error)
}

type scoreboardSource interface {
	Standings(ctx context.Context) ([]dashboards.Standing, error)
	TeamSolves(ctx context.Context, accountID int) ([]dashboards.Solve, error)
}

type slaSource interface {
	ProbeSeries(ctx context.Context, campaignID string, start, end time.Time, step time.Duration) ([]dashboards.ProbeSeries, error)
}

type ctfdSource interface {
	EnsureScenario(context.Context, ctfd.ScenarioScoring) (map[string]int, error)
	ChallengeID(ctx context.Context, campaignID, revisionID string) (int, error)
	Access(ctx context.Context, challengeID int, username, password string) (ctfd.Bundle, error)
	Attempt(ctx context.Context, teamToken string, challengeID int, submission string) (string, error)
	EnsureCaptain(ctx context.Context, campaignID, teamID, teamName string) error
}

type scoringService interface {
	Submit(context.Context, string, string, string, string) (scoring.Result, error)
}

type teamTokenStore interface {
	SaveTeamToken(ctx context.Context, assignmentID, token string, challenges map[string]int) error
	GetTeamToken(ctx context.Context, assignmentID string) (postgres.TeamToken, error)
}

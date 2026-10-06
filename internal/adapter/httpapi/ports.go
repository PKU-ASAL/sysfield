package httpapi

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/scoring"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"time"
)

type announcementStore interface {
	List(context.Context, string, bool) ([]postgres.Announcement, error)
	Create(context.Context, string, string, string, string, bool) (postgres.Announcement, error)
	Update(context.Context, int64, string, string, bool) (postgres.Announcement, error)
	Archive(context.Context, int64) error
}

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
}
type ParticipantStore interface {
	TeamName(context.Context, string, string) (string, error)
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
	GrantAccess(ctx context.Context, p identity.Principal, assignmentID string) (appaccess.Grant, error)
	RevokeAccess(ctx context.Context, assignmentID string) error
}

type resetter interface {
	Reset(ctx context.Context, p identity.Principal, assignmentID string) (int, error)
}

type scoreboardSource interface {
	Standings(ctx context.Context) ([]dashboards.Standing, error)
	TeamSolves(ctx context.Context, accountID int) ([]dashboards.Solve, error)
}

type slaSource interface {
	ProbeSeries(ctx context.Context, campaignID string, start, end time.Time, step time.Duration) ([]dashboards.ProbeSeries, error)
}

type teamEnrollmentStore interface {
	IssueTeamToken(context.Context, string, string, string, time.Time) (postgres.TeamEnrollment, error)
	RevokeTeamToken(context.Context, string, string) error
	RedeemTeamToken(context.Context, string, string) (postgres.TeamEnrollment, error)
	Session(context.Context, string) (postgres.TeamSession, error)
	RevokeSession(context.Context, string) error
	RevokeTeamSessions(context.Context, string, string) error
}

type scoringService interface {
	Progress(context.Context, identity.Principal, string) (scoring.Progress, error)
	Submit(context.Context, identity.Principal, string, string) (scoring.Result, error)
}

type adminStore interface {
	List(context.Context) ([]postgres.AdminInvite, error)
	Invite(context.Context, string, string) error
	Revoke(context.Context, string) error
}

// assignmentActivator owns switching, authorization and reliable revocation.
type assignmentActivator interface {
	Activate(context.Context, identity.Principal, string) error
}

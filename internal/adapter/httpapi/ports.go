package httpapi

import (
	"context"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	appreset "github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/app/scoring"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
)

type observer interface {
	Observe(ctx context.Context, topologyName string) (*campaign.TopologyStatus, error)
}

type scenarioReader interface {
	ListScenarios(ctx context.Context) ([]scenario.Revision, error)
	GetScenario(ctx context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error)
	DeleteScenarios(ctx context.Context, revisionIDs []string) error
}

type publisher interface {
	Publish(ctx context.Context, files scenario.BundleFiles, metadata map[string]string, flags []campaign.FlagSpec) (scenario.Revision, error)
}

type builder interface {
	Build(ctx context.Context, masterKey []byte, input buildcampaign.Input) (buildcampaign.Result, error)
	AddTeam(ctx context.Context, masterKey []byte, input buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error)
	CreateMatch(context.Context, []byte, buildcampaign.MatchInput) (buildcampaign.MatchResult, error)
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
	ListRequests(context.Context, identity.Principal, string) ([]appreset.Request, error)
	Submit(context.Context, identity.Principal, string, string, string) (appreset.Request, error)
	GetRequest(context.Context, identity.Principal, string) (appreset.Request, error)
	DecideRequest(context.Context, identity.Principal, string, bool) (appreset.Request, error)
}

type scoreboardSource interface {
	Standings(ctx context.Context) ([]dashboards.Standing, error)
	TeamSolves(ctx context.Context, accountID int) ([]dashboards.Solve, error)
}

type slaSource interface {
	ProbeSeries(ctx context.Context, campaignID string, start, end time.Time, step time.Duration) ([]dashboards.ProbeSeries, error)
}

type scoringService interface {
	Progress(context.Context, identity.Principal, string) (scoring.Progress, error)
	Submit(context.Context, identity.Principal, string, string) (scoring.Result, error)
}

// assignmentActivator owns switching, authorization and reliable revocation.
type assignmentActivator interface {
	Activate(context.Context, identity.Principal, string) error
}

// PackageAccess contains explicit inner operations; callers already own the
// lifecycle scope. No optional runtime assertion can bypass this contract.
type PackageAccess interface {
	GrantAccessWithinScope(context.Context, identity.Principal, string) (appaccess.Grant, error)
	RevokePeerWithinScope(context.Context, string) error
}

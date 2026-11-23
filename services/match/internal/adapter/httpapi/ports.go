package httpapi

import (
	"context"
	corescoring "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scoring"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/dashboards"
	appaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	appreset "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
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
	UpdateScenarios(context.Context, string, []string, []buildcampaign.ScenarioInput) error
	Build(ctx context.Context, masterKey []byte, input buildcampaign.Input) (buildcampaign.Result, error)
	AddTeam(ctx context.Context, masterKey []byte, input buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error)
}

type archiver interface {
	Archive(ctx context.Context, campaignID string) (campaign.State, error)
}

type opener interface {
	Open(ctx context.Context, campaignID string, policy ...corescoring.Policy) (campaign.State, error)
}

type accessUseCase interface {
	GrantAccess(ctx context.Context, p identity.Principal, assignmentID string) (appaccess.Grant, error)
	RevokeAccess(ctx context.Context, assignmentID string) error
}

type resetter interface {
	ListRequests(context.Context, identity.Principal, string) ([]appreset.Request, error)
	Submit(context.Context, identity.Principal, string, string, string, appreset.Placement) (appreset.Request, error)
	GetRequest(context.Context, identity.Principal, string) (appreset.Request, error)
	DecideRequest(context.Context, identity.Principal, string, bool) (appreset.Request, error)
	AbandonRequest(context.Context, identity.Principal, string, string) (appreset.Request, error)
	AcknowledgeResidue(ctx context.Context, p identity.Principal, assignmentID string, generation int, reason string) error
}

type scoreboardSource interface {
	Snapshot(context.Context, string) (dashboards.Snapshot, error)
	Standings(ctx context.Context, campaignID string) ([]dashboards.Standing, error)
	TeamSolves(ctx context.Context, campaignID, teamID string) ([]dashboards.Solve, error)
}

type slaSource interface {
	ProbeSeries(ctx context.Context, campaignID string, start, end time.Time, step time.Duration) ([]dashboards.ProbeSeries, error)
}

type scoringService interface {
	Submissions(context.Context, identity.Principal, string, string) (scoring.Submissions, error)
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

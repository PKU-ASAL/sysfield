package main

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/activate"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/lifecycle"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"time"
)

type resourceExecution interface {
	coordination.Coordinator
	coordination.ResourceCoordinator
}

// wireResourceExecution shares one campaign/team ownership graph across all mutations.
func wireResourceExecution(reader access.AssignmentReader, loop *reconcile.Loop, life *lifecycle.Service, resetter *reset.UseCase, activator *activate.Service, peers *access.UseCase, workers int, builders ...*buildcampaign.UseCase) resourceExecution {
	resources := coordination.NewResources()
	for _, builder := range builders {
		builder.CoordinateScenarios(resources)
	}
	assignments := coordination.AssignmentScopes(resources, func(ctx context.Context, id string) (coordination.ParticipantScope, error) {
		a, err := reader.GetAssignment(ctx, id)
		return coordination.ParticipantScope{CampaignID: a.CampaignID, TeamIDs: a.ParticipantTeams}, err
	})
	peers.CoordinateWith(assignments)
	inner := peers.WithinScope()
	// Switching can suspend other matches with a different partner. Own the
	// campaign exclusively instead of recursively acquiring target/old scopes.
	switches := coordination.Func(func(ctx context.Context, id string, fn func(context.Context) error) error {
		a, err := reader.GetAssignment(ctx, id)
		if err != nil {
			return err
		}
		return resources.RunCampaign(ctx, a.CampaignID, fn)
	})
	activator.CoordinateWith(switches).WithAccessRevoker(inner)
	resetter.CoordinateWith(assignments).WithAccessRevocation(inner)
	life.CoordinateResources(resources)
	loop.CoordinateResources(resources).WithWorkers(workers).WithStepTimeout(10 * time.Second).WithAccessReleaser(inner)
	return struct {
		coordination.Coordinator
		coordination.ResourceCoordinator
	}{assignments, resources}
}

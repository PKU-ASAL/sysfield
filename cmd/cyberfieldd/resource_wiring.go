package main

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/app/access"
	"github.com/pku-asal/cyberfield/internal/app/activate"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/app/lifecycle"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/app/reset"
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

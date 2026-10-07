package main

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/app/access"
	"github.com/pku-asal/cyberfield/internal/app/activate"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/app/lifecycle"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/app/reset"
	"time"
)

// wireResourceExecution is the complete experimental application assembly.
// Startup admission remains closed in validateResourceExecution; tests invoke
// this assembly directly. Never install it alongside the legacy HTTP gate.
func wireResourceExecution(reader access.AssignmentReader, loop *reconcile.Loop, life *lifecycle.Service, resetter *reset.UseCase, activator *activate.Service, peers *access.UseCase, workers int, pending reset.PendingWork) coordination.Coordinator {
	resources := coordination.NewResources()
	assignments := coordination.AssignmentScopes(resources, func(ctx context.Context, id string) (coordination.TeamScope, error) {
		a, err := reader.GetAssignment(ctx, id)
		return coordination.TeamScope{CampaignID: a.CampaignID, TeamID: a.TeamID}, err
	})
	peers.CoordinateWith(assignments).CoordinateRecoveryWith(assignments)
	inner := peers.WithinScope()
	activator.CoordinateWith(assignments).WithAccessRevoker(inner)
	resetter.CoordinateWith(assignments, pending).WithAccessRevocation(inner)
	life.CoordinateResources(resources)
	loop.CoordinateResources(resources).WithWorkers(workers).WithStepTimeout(10 * time.Second).WithAccessReleaser(inner)
	return assignments
}

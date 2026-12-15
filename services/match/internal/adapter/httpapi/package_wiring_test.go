package httpapi

import (
	"context"
	"errors"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
)

type packageAssignments struct {
	assignmentquery.Reader
	a campaign.Assignment
}

func (p packageAssignments) GetAssignment(context.Context, string) (assignmentquery.Assignment, error) {
	return assignmentquery.Assignment{Release: release.Evaluate(release.Auto, true, nil), Assignment: p.a, Version: 1}, nil
}

type packageAccessAssignments struct{ a campaign.Assignment }

func (p packageAccessAssignments) GetAssignment(context.Context, string) (campaign.Assignment, error) {
	return p.a, nil
}

type packageCampaign struct {
	campaignquery.Reader
	c campaign.Campaign
}

func (p packageCampaign) GetCampaignDetail(context.Context, string) (campaignquery.Detail, error) {
	return campaignquery.Detail{Campaign: p.c}, nil
}
func (p packageCampaign) GetCampaignState(context.Context, string) (campaign.Campaign, error) {
	return p.c, nil
}

type packageScenario struct{}

func (packageScenario) GetScenario(context.Context, string) (scenario.Revision, []campaign.FlagSpec, error) {
	return scenario.Revision{Metadata: map[string]string{
		"contestant_view":        "full",
		"contestant_observation": "assignment",
	}}, nil, nil
}

type packageTopology struct{}

func (packageTopology) Observe(context.Context, string) (*campaign.TopologyStatus, error) {
	return &campaign.TopologyStatus{Nodes: []campaign.Node{{Address: "10.42.0.2"}}}, nil
}

type packageLeases struct {
	access.AccessLeaseStore
	created, revoked, marked []string
}

func (p *packageLeases) ReserveLease(_ context.Context, l coreaccess.AccessLease) (coreaccess.AccessLease, error) {
	p.created = append(p.created, l.PeerID)
	l.TunnelIP = "100.64.0.2"
	return l, nil
}
func (p *packageLeases) RevokePeer(_ context.Context, id string) error {
	p.revoked = append(p.revoked, id)
	return nil
}
func (p *packageLeases) MarkDeregistered(_ context.Context, ids []string) error {
	p.marked = append(p.marked, ids...)
	return nil
}

type packageDataplane struct{ removed []string }

func (*packageDataplane) Info(context.Context) (string, string, error) {
	return "serverkey", "127.0.0.1:51820", nil
}
func (*packageDataplane) RegisterPeer(context.Context, coreaccess.PeerAccess) error { return nil }
func (p *packageDataplane) DeregisterPeer(_ context.Context, id string) error {
	p.removed = append(p.removed, id)
	return nil
}

type packageRepository struct {
	fail   bool
	record *provision.Record
}

func (p *packageRepository) ReadPackage(context.Context, string) (provision.Record, error) {
	if p.record != nil {
		return *p.record, nil
	}
	return provision.Record{}, provision.ErrNotPrepared
}
func (p *packageRepository) SavePackage(_ context.Context, _ string, record provision.Record) error {
	if p.fail {
		return errors.New("save failure")
	}
	p.record = &record
	return nil
}

// Exercise real New→provision→assemble→access wiring. The inner access method
// must not reacquire the outer scope, and failed saves revoke exactly the peer
// created by that build, never an assignment-wide lease set.
func TestProductionPackageWiringCompletesAndCompensates(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "save failure"}[fail], func(t *testing.T) {
			ready := campaign.OutcomeReady
			a := campaign.Assignment{ID: "assignment", CampaignID: "campaign", TeamID: "naming-team", RedTeamID: "red-team", ScenarioRevisionID: "revision", Active: true, Outcome: &ready}
			c := packageCampaign{c: campaign.Campaign{State: campaign.StateOpen, WindowOpenAt: time.Now().Add(-time.Hour), WindowCloseAt: time.Now().Add(time.Hour)}}
			leases := &packageLeases{}
			dp := &packageDataplane{}
			usecase := access.New(packageAccessAssignments{a}, c, packageScenario{}, packageTopology{}, leases, dp, access.ClockFunc(time.Now))
			srv := New(Dependencies{Assignments: packageAssignments{a: a}, Campaigns: c, Access: usecase, PackageAccess: usecase, Packages: &packageRepository{fail: fail}})
			// Configure both outer services with the same non-reentrant scope.
			// Package assembly must use the explicit inner access port.
			scope := coordination.NewKeyed()
			usecase.CoordinateWith(scope)
			srv.packages.CoordinateWith(scope)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			ctx = authentication.WithPrincipal(ctx, identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"})
			done := make(chan error, 1)
			var generated provision.Package
			go func() { var err error; generated, err = srv.packages.Ensure(ctx, a.ID); done <- err }()
			select {
			case err := <-done:
				if (err != nil) != fail {
					t.Fatalf("failure=%v err=%v", fail, err)
				}
			case <-ctx.Done():
				t.Fatal("production package wiring deadlocked")
			}
			if len(leases.created) != 1 {
				t.Fatalf("created=%v", leases.created)
			}
			if fail {
				if len(dp.removed) != 1 || dp.removed[0] != leases.created[0] || len(leases.marked) != 1 {
					t.Fatalf("compensation=%v marked=%v", dp.removed, leases.marked)
				}
			} else {
				if len(dp.removed) != 0 {
					t.Fatal("successful grant compensated")
				}
				if generated.TeamID != "red-team" {
					t.Fatalf("generated package team = %q, want red seat", generated.TeamID)
				}
				request := httptest.NewRequest(http.MethodGet, "/v1/contestant/assignments/assignment/package", nil)
				request = request.WithContext(ctx)
				read, err := srv.packageOperation(request, a.ID, false)
				if err != nil || read.TeamID != "red-team" {
					t.Fatalf("read package team = %q, err = %v; want red seat", read.TeamID, err)
				}
			}
		})
	}
}

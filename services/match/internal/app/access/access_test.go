package access

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"testing"
	"time"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// fakeAssignments returns one fixed assignment (or error).
type fakeAssignments struct {
	assignment campaign.Assignment
	err        error
}

func (f *fakeAssignments) GetAssignment(context.Context, string) (campaign.Assignment, error) {
	return f.assignment, f.err
}

// fakeCampaigns returns one fixed campaign state and window (or error). The
// default window spans 2000-2100 so a state-open campaign passes the window
// gate; tests pin a narrower window to exercise the gate.
type fakeCampaigns struct {
	state      campaign.State
	disclosure string
	err        error
	openAt     time.Time
	closeAt    time.Time
}

func (f *fakeCampaigns) GetCampaignState(context.Context, string) (campaign.Campaign, error) {
	openAt := f.openAt
	closeAt := f.closeAt
	if openAt.IsZero() {
		openAt = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if closeAt.IsZero() {
		closeAt = time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return campaign.Campaign{State: f.state, Disclosure: f.disclosure, WindowOpenAt: openAt, WindowCloseAt: closeAt}, f.err
}

// fakeScenarios returns one fixed scenario revision (or error).
type fakeScenarios struct {
	rev scenario.Revision
	err error
}

func (f *fakeScenarios) GetScenario(context.Context, string) (scenario.Revision, []campaign.FlagSpec, error) {
	return f.rev, nil, f.err
}

// fakeTopologies returns one fixed topology status (or error).
type fakeTopologies struct {
	status *campaign.TopologyStatus
	err    error
}

func (f *fakeTopologies) Observe(context.Context, string) (*campaign.TopologyStatus, error) {
	return f.status, f.err
}

// fakeLeases records SaveLease and RevokeLease calls.
type fakeLeases struct {
	marked       []string
	peerRevoked  []string
	saved        []coreaccess.AccessLease
	revoked      []string
	saveErr      error
	revokeErr    error
	revokePeerID string
}

func (f *fakeLeases) ReserveLease(_ context.Context, lease coreaccess.AccessLease) (coreaccess.AccessLease, error) {
	lease.TunnelIP = "100.64.0.2"
	f.saved = append(f.saved, lease)
	return lease, f.saveErr
}

func (f *fakeLeases) RevokePeer(_ context.Context, id string) error {
	f.peerRevoked = append(f.peerRevoked, id)
	return nil
}

func (f *fakeLeases) RevokeLease(_ context.Context, assignmentID string) ([]string, error) {
	f.revoked = append(f.revoked, assignmentID)
	if f.revokePeerID == "" {
		return nil, f.revokeErr
	}
	return []string{f.revokePeerID}, f.revokeErr
}
func (f *fakeLeases) MarkDeregistered(_ context.Context, ids []string) error {
	f.marked = append(f.marked, ids...)
	return nil
}
func (f *fakeLeases) PendingDeregistration(context.Context) ([]coreaccess.AccessLease, error) {
	return nil, nil
}
func (f *fakeLeases) ExpiredAssignments(context.Context, time.Time) ([]string, error) {
	return nil, nil
}

// fakeDataplane records the data-plane calls and returns fixed answers.
type fakeDataplane struct {
	serverPublicKey string
	endpoint        string
	infoErr         error
	registerErr     error
	deregisterErr   error

	registered           []string
	registeredAllowedIPs []string
	deregistered         []string
}

func (f *fakeDataplane) Info(context.Context) (string, string, error) {
	return f.serverPublicKey, f.endpoint, f.infoErr
}

func (f *fakeDataplane) RegisterPeer(_ context.Context, peer coreaccess.PeerAccess) error {
	peerPublicKey := peer.PublicKey
	allowedIPs := []string{peer.TunnelIP + "/32"}
	f.registered = append(f.registered, peerPublicKey)
	f.registeredAllowedIPs = append(f.registeredAllowedIPs, allowedIPs...)
	return f.registerErr
}

func (f *fakeDataplane) DeregisterPeer(_ context.Context, peerPublicKey string) error {
	f.deregistered = append(f.deregistered, peerPublicKey)
	return f.deregisterErr
}

func readyAssignment() campaign.Assignment {
	outcome := campaign.OutcomeReady
	return campaign.Assignment{
		ID:                 "assign-1",
		Active:             true,
		CampaignID:         "camp1",
		TeamID:             "team1",
		ScenarioRevisionID: "rev1",
		Generation:         0,
		Outcome:            &outcome,
	}
}

func readyTopology() *campaign.TopologyStatus {
	return &campaign.TopologyStatus{
		Phase: campaign.PhaseReady,
		Nodes: []campaign.Node{
			{Name: "web", Address: "10.0.1.10", State: "running"},
			{Name: "db", Address: "10.0.1.11", State: "running"},
		},
	}
}

func readyDataplane() *fakeDataplane {
	return &fakeDataplane{serverPublicKey: "server-pub", endpoint: "10.0.0.1:51820"}
}

func newUseCase(a AssignmentReader, c CampaignStateReader, t TopologyObserver, l AccessLeaseStore, d Dataplane, clock Clock) *UseCase {
	return New(a, c, &fakeScenarios{rev: scenario.Revision{Metadata: map[string]string{
		"task":                   "test task",
		"contestant_view":        "full",
		"contestant_observation": "assignment",
	}}}, t, l, d, clock)
}

func TestGrantAccessReturnsGrantAndSavesLease(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	fixed := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(func() time.Time { return fixed }),
	)

	grant, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.NoError(t, err)

	profile := grant.Profile
	require.NotEmpty(t, profile.PeerPublicKey)
	require.NotEmpty(t, profile.PeerPrivateKey)
	require.Equal(t, []string{"10.0.1.0/24"}, profile.AllowedIPs)
	require.Equal(t, "100.64.0.2", profile.TunnelIP)

	require.Equal(t, "server-pub", grant.ServerPublicKey)
	require.Equal(t, "10.0.0.1:51820", grant.Endpoint)
	require.Equal(t, wgConfig(profile.PeerPrivateKey, profile.TunnelIP, "server-pub", profile.AllowedIPs, "10.0.0.1:51820"), grant.WireGuardConfig)
	require.Equal(t, "test task", grant.Task, "the scenario's task text must travel with the credential")

	require.Equal(t, []string{profile.PeerPublicKey}, dataplane.registered)
	require.Equal(t, []string{profile.TunnelIP + "/32"}, dataplane.registeredAllowedIPs,
		"the server-side peer's allowed_ip must be the contestant's tunnel IP, not the environment subnet")
	require.Len(t, leases.saved, 1)
	saved := leases.saved[0]
	require.Equal(t, "assign-1", saved.AssignmentID)
	require.Equal(t, profile.PeerPublicKey, saved.PeerID)
	require.Equal(t, fixed, saved.GrantedAt)
	require.Equal(t, coreaccess.LeaseGranted, saved.State)
	require.False(t, saved.Revoked())
}

func TestGrantAccessSelectsTaskByDisclosure(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	scenarios := &fakeScenarios{rev: scenario.Revision{Metadata: map[string]string{
		"task_low":               "low task",
		"task_mid":               "mid task",
		"task_high":              "high task",
		"contestant_view":        "full",
		"contestant_observation": "assignment",
	}}}
	u := New(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen, disclosure: "low"},
		scenarios,
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	grant, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.NoError(t, err)
	require.Equal(t, "low task", grant.Task, "disclosure=low must select task_low")
}

func TestGrantAccessFallsBackToLegacyTask(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	// scenario 只写了旧版单档 task，没有 task_low/mid/high
	scenarios := &fakeScenarios{rev: scenario.Revision{Metadata: map[string]string{
		"task":                   "legacy task",
		"contestant_view":        "full",
		"contestant_observation": "assignment",
	}}}
	u := New(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen, disclosure: "high"},
		scenarios,
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	grant, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.NoError(t, err)
	require.Equal(t, "legacy task", grant.Task, "missing task_high must fall back to legacy task")
}

func TestGrantAccessPersistsLeaseAndRegistersPeer(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	grant, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.NoError(t, err)
	require.NotEmpty(t, dataplane.registered)
	require.NotEmpty(t, leases.saved, "the peer must have a persisted lease")
	_ = grant
}

func TestGrantAccessRefusesNotReadyAssignment(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	assignment := readyAssignment()
	failed := campaign.OutcomeFailed
	assignment.Outcome = &failed
	u := newUseCase(
		&fakeAssignments{assignment: assignment},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.ErrorIs(t, err, ErrNotReady)
	require.Empty(t, leases.saved, "a not-ready assignment must not reach the lease store")
	require.Empty(t, dataplane.registered, "a not-ready assignment must not reach the data plane")
}

func TestGrantAccessRefusesMissingOutcome(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	assignment := readyAssignment()
	assignment.Outcome = nil
	u := newUseCase(
		&fakeAssignments{assignment: assignment},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.ErrorIs(t, err, ErrNotReady)
	require.Empty(t, leases.saved)
}

func TestGrantAccessRefusesClosedWindow(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateClosed},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.ErrorIs(t, err, ErrWindowClosed)
	require.Empty(t, leases.saved, "a closed window must not reach the lease store")
}

func TestGrantAccessRefusesBeforeWindowOpens(t *testing.T) {
	fixed := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen, openAt: fixed.Add(time.Hour), closeAt: fixed.Add(2 * time.Hour)},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(func() time.Time { return fixed }),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.ErrorIs(t, err, ErrWindowClosed)
	require.Empty(t, leases.saved, "an open-but-not-yet-started window must not reach the lease store")
}

func TestGrantAccessRefusesAfterWindowCloses(t *testing.T) {
	fixed := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen, openAt: fixed.Add(-2 * time.Hour), closeAt: fixed.Add(-time.Hour)},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(func() time.Time { return fixed }),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.ErrorIs(t, err, ErrWindowClosed)
	require.Empty(t, leases.saved, "an open-but-already-ended window must not reach the lease store")
}

func TestGrantAccessRefusesMissingAssignment(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{err: campaign.ErrNotFound},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "missing")
	require.ErrorIs(t, err, ErrNotFound)
	require.Empty(t, leases.saved)
}

func TestGrantAccessRefusesVanishedTopology(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: nil},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.ErrorIs(t, err, ErrNotReady)
	require.Empty(t, leases.saved)
}

func TestGrantAccessPropagatesStoreError(t *testing.T) {
	leases := &fakeLeases{saveErr: errors.New("db down")}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.Error(t, err)
	// Allocation failure must occur before any peer is registered.
	require.Empty(t, dataplane.registered)
	require.Empty(t, dataplane.deregistered)
}

func TestGrantAccessFailsWhenRegisterPeerFails(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	dataplane.registerErr = errors.New("data plane down")
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.Error(t, err)
	require.Len(t, leases.saved, 1, "an ambiguous registration has a revocable reservation")
	require.Len(t, dataplane.deregistered, 1)
}

func TestGrantAccessFailsWhenInfoFailsAndDeregisters(t *testing.T) {
	leases := &fakeLeases{}
	dataplane := readyDataplane()
	dataplane.infoErr = errors.New("info down")
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.Error(t, err)
	require.Empty(t, leases.saved, "a failed info must not save a lease")
	require.Empty(t, dataplane.deregistered, "info fails before creating a peer")
	require.Equal(t, dataplane.registered, dataplane.deregistered)
}

func TestRevokeAccessDeregistersPeer(t *testing.T) {
	leases := &fakeLeases{revokePeerID: "peer-pub-key"}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	require.NoError(t, u.RevokeAccess(t.Context(), "assign-1"))
	require.Equal(t, []string{"assign-1"}, leases.revoked)
	require.Equal(t, []string{"peer-pub-key"}, dataplane.deregistered)
}

func TestRevokeAccessSkipsDeregisterWhenNoActiveLease(t *testing.T) {
	leases := &fakeLeases{} // revokePeerID == "" means already revoked / absent
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	require.NoError(t, u.RevokeAccess(t.Context(), "assign-1"))
	require.Empty(t, dataplane.deregistered, "no active lease means no peer to deregister")
}

func TestRevokeAccessPropagatesStoreError(t *testing.T) {
	leases := &fakeLeases{revokeErr: errors.New("db down")}
	dataplane := readyDataplane()
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	require.Error(t, u.RevokeAccess(t.Context(), "assign-1"))
	require.Empty(t, dataplane.deregistered, "a failed revoke must not deregister")
}

func TestRevokeAccessPropagatesDeregisterError(t *testing.T) {
	leases := &fakeLeases{revokePeerID: "peer-pub-key"}
	dataplane := readyDataplane()
	dataplane.deregisterErr = errors.New("data plane down")
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		dataplane,
		ClockFunc(time.Now),
	)

	require.Error(t, u.RevokeAccess(t.Context(), "assign-1"))
	require.Equal(t, []string{"peer-pub-key"}, dataplane.deregistered)
}

func TestGrantRejectsAnonymous(t *testing.T) {
	_, err := (&UseCase{}).GrantAccess(t.Context(), identity.Principal{}, "assign-1")
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
}

func TestAmbiguousRegistrationKeepsAddressWhenDeletionFails(t *testing.T) {
	leases := &fakeLeases{}
	data := readyDataplane()
	data.registerErr = errors.New("response lost")
	data.deregisterErr = errors.New("unreachable")
	u := newUseCase(&fakeAssignments{assignment: readyAssignment()}, &fakeCampaigns{state: campaign.StateOpen}, &fakeTopologies{status: readyTopology()}, leases, data, ClockFunc(time.Now))
	_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.Error(t, err)
	require.Len(t, leases.saved, 1)
	require.Len(t, leases.peerRevoked, 1)
	require.Empty(t, leases.marked, "unconfirmed deletion must keep its address reserved")
}

type pendingLeaseFake struct{ fakeLeases }

func (f *pendingLeaseFake) PendingDeregistration(context.Context) ([]coreaccess.AccessLease, error) {
	return []coreaccess.AccessLease{{PeerID: "bad"}, {PeerID: "good"}}, nil
}

type selectivePlane struct{ fakeDataplane }

func (d *selectivePlane) DeregisterPeer(_ context.Context, id string) error {
	d.deregistered = append(d.deregistered, id)
	if id == "bad" {
		return errors.New("first peer failed")
	}
	return nil
}
func TestRevocationReconcileContinuesAfterFirstFailure(t *testing.T) {
	leases := &pendingLeaseFake{}
	data := &selectivePlane{}
	u := newUseCase(nil, nil, nil, leases, data, ClockFunc(time.Now))
	require.Error(t, u.ReconcileRevocations(t.Context()))
	require.Equal(t, []string{"bad", "good"}, data.deregistered)
	require.Equal(t, []string{"good"}, leases.marked)
}

// hangingPlane answers the first deregistration only when its own context is
// done, standing in for a data plane that accepts the connection and never
// replies.
type hangingPlane struct{ fakeDataplane }

func (d *hangingPlane) DeregisterPeer(ctx context.Context, id string) error {
	d.deregistered = append(d.deregistered, id)
	if id != "bad" {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

// A data plane that stops answering must cost one item its slice, not the whole
// round: otherwise the first pending peer is retried forever and every peer
// behind it waits. This test deliberately spends one sweepItemTimeout.
func TestRevocationSweepBoundsOneUnresponsivePeer(t *testing.T) {
	leases := &pendingLeaseFake{}
	data := &hangingPlane{}
	u := newUseCase(nil, nil, nil, leases, data, ClockFunc(time.Now))
	require.Error(t, u.ReconcileRevocations(t.Context()))
	require.Equal(t, []string{"bad", "good"}, data.deregistered,
		"the peer behind an unresponsive one must still be attempted")
	require.Equal(t, []string{"good"}, leases.marked, "a timed-out peer is never marked deregistered")
}

func (f *fakeLeases) RecoveryCandidates(context.Context, time.Time) ([]string, error) {
	return nil, nil
}
func (f *fakeLeases) RecoverableLease(context.Context, string, time.Time) (coreaccess.AccessLease, bool, error) {
	return coreaccess.AccessLease{}, false, nil
}

func TestReceiptCleanupRetainsReservationUntilDeletionConfirmed(t *testing.T) {
	leases := &fakeLeases{}
	failure := errors.New("data plane unavailable")
	dp := &fakeDataplane{deregisterErr: failure}
	u := New(nil, nil, nil, nil, leases, dp, ClockFunc(time.Now))
	require.ErrorIs(t, u.RevokePeerWithinScope(context.Background(), "created-peer"), failure)
	require.Equal(t, []string{"created-peer"}, leases.peerRevoked)
	require.Empty(t, leases.revoked, "must not revoke assignment-wide leases")
	require.Empty(t, leases.marked, "unconfirmed peer address must remain reserved")
	dp.deregisterErr = nil
	require.NoError(t, u.RevokePeerWithinScope(context.Background(), "created-peer"))
	require.Equal(t, []string{"created-peer"}, leases.marked)
}

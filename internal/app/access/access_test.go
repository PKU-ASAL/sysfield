package access

import (
	"context"
	"errors"
	"testing"
	"time"

	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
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

// fakeCampaigns returns one fixed campaign state (or error).
type fakeCampaigns struct {
	state campaign.State
	err   error
}

func (f *fakeCampaigns) GetCampaignState(context.Context, string) (campaign.State, error) {
	return f.state, f.err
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
	saved     []coreaccess.AccessLease
	revoked   []string
	saveErr   error
	revokeErr error
}

func (f *fakeLeases) SaveLease(_ context.Context, lease coreaccess.AccessLease) error {
	f.saved = append(f.saved, lease)
	return f.saveErr
}

func (f *fakeLeases) RevokeLease(_ context.Context, assignmentID string) error {
	f.revoked = append(f.revoked, assignmentID)
	return f.revokeErr
}

func readyAssignment() campaign.Assignment {
	outcome := campaign.OutcomeReady
	return campaign.Assignment{
		ID:                 "assign-1",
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

func newUseCase(a AssignmentReader, c CampaignStateReader, t TopologyObserver, l AccessLeaseStore, clock Clock) *UseCase {
	return New(a, c, t, l, clock)
}

func TestGrantAccessReturnsProfileAndSavesLease(t *testing.T) {
	leases := &fakeLeases{}
	fixed := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		ClockFunc(func() time.Time { return fixed }),
	)

	profile, err := u.GrantAccess(t.Context(), "assign-1")
	require.NoError(t, err)

	require.NotEmpty(t, profile.PeerPublicKey)
	require.NotEmpty(t, profile.PeerPrivateKey)
	require.Equal(t, []string{"10.0.1.0/24"}, profile.AllowedIPs)
	require.Equal(t, coreaccess.DeriveTunnelIP("assign-1"), profile.TunnelIP)

	require.Len(t, leases.saved, 1)
	saved := leases.saved[0]
	require.Equal(t, "assign-1", saved.AssignmentID)
	require.Equal(t, profile.PeerPublicKey, saved.PeerID)
	require.Equal(t, fixed, saved.GrantedAt)
	require.Equal(t, coreaccess.LeaseGranted, saved.State)
	require.False(t, saved.Revoked())
}

func TestGrantAccessRefusesNotReadyAssignment(t *testing.T) {
	leases := &fakeLeases{}
	assignment := readyAssignment()
	failed := campaign.OutcomeFailed
	assignment.Outcome = &failed
	u := newUseCase(
		&fakeAssignments{assignment: assignment},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), "assign-1")
	require.ErrorIs(t, err, ErrNotReady)
	require.Empty(t, leases.saved, "a not-ready assignment must not reach the lease store")
}

func TestGrantAccessRefusesMissingOutcome(t *testing.T) {
	leases := &fakeLeases{}
	assignment := readyAssignment()
	assignment.Outcome = nil
	u := newUseCase(
		&fakeAssignments{assignment: assignment},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), "assign-1")
	require.ErrorIs(t, err, ErrNotReady)
	require.Empty(t, leases.saved)
}

func TestGrantAccessRefusesClosedWindow(t *testing.T) {
	leases := &fakeLeases{}
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateClosed},
		&fakeTopologies{status: readyTopology()},
		leases,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), "assign-1")
	require.ErrorIs(t, err, ErrWindowClosed)
	require.Empty(t, leases.saved, "a closed window must not reach the lease store")
}

func TestGrantAccessRefusesMissingAssignment(t *testing.T) {
	leases := &fakeLeases{}
	u := newUseCase(
		&fakeAssignments{err: campaign.ErrNotFound},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), "missing")
	require.ErrorIs(t, err, ErrNotFound)
	require.Empty(t, leases.saved)
}

func TestGrantAccessRefusesVanishedTopology(t *testing.T) {
	leases := &fakeLeases{}
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: nil},
		leases,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), "assign-1")
	require.ErrorIs(t, err, ErrNotReady)
	require.Empty(t, leases.saved)
}

func TestGrantAccessPropagatesStoreError(t *testing.T) {
	leases := &fakeLeases{saveErr: errors.New("db down")}
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		ClockFunc(time.Now),
	)

	_, err := u.GrantAccess(t.Context(), "assign-1")
	require.Error(t, err)
}

func TestRevokeAccessDelegates(t *testing.T) {
	leases := &fakeLeases{}
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		ClockFunc(time.Now),
	)

	require.NoError(t, u.RevokeAccess(t.Context(), "assign-1"))
	require.Equal(t, []string{"assign-1"}, leases.revoked)
}

func TestRevokeAccessPropagatesStoreError(t *testing.T) {
	leases := &fakeLeases{revokeErr: errors.New("db down")}
	u := newUseCase(
		&fakeAssignments{assignment: readyAssignment()},
		&fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()},
		leases,
		ClockFunc(time.Now),
	)

	require.Error(t, u.RevokeAccess(t.Context(), "assign-1"))
}

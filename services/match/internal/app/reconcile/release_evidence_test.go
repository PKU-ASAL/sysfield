package reconcile

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

type releaseEvidenceObserver struct {
	absentTopology
	present map[string]bool
}

func (o releaseEvidenceObserver) Observe(_ context.Context, name string) (*campaign.TopologyStatus, error) {
	if o.present[name] {
		return &campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady}, nil
	}
	return nil, nil
}

func (o releaseEvidenceObserver) ObserveReleaseAbsence(_ context.Context, name string) (bool, error) {
	return !o.present[name], nil
}

// A normal observation's nil may mean only HTTP 404, not verified catalog absence.
type ordinaryAbsenceOnly struct{}

func (ordinaryAbsenceOnly) Observe(context.Context, string) (*campaign.TopologyStatus, error) {
	return nil, nil
}
func (ordinaryAbsenceOnly) ListManaged(context.Context, string) ([]string, error) { return nil, nil }

func TestReleaseRejectsOrdinaryObservationAbsence(t *testing.T) {
	op := RuntimeOperation{ID: "release", Topology: "topo", Intent: RuntimeIntentArchive, Status: RuntimeStatusPending, Version: 1}
	store := &archiveOps{ops: map[string]RuntimeOperation{op.ID: op}}
	resolved, err := (&Loop{runtimeStore: store, observer: ordinaryAbsenceOnly{}}).resolveAbsentRelease(context.Background(), op)
	require.Error(t, err)
	require.False(t, resolved)
	require.Equal(t, RuntimeStatusPending, store.ops[op.ID].Status)
}

func TestReleaseEvidenceRejectsPresentTopologyAndSuccessfulApply(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r"}
	name, err := a.TopologyForGeneration(0)
	require.NoError(t, err)
	for _, intent := range []RuntimeOperationIntent{RuntimeIntentArchive, RuntimeIntentApply} {
		t.Run(string(intent), func(t *testing.T) {
			op := RuntimeOperation{ID: "op", Topology: name, Intent: intent, Status: RuntimeStatusSucceeded}
			if intent == RuntimeIntentApply {
				op.ExternalRef = "apply-run"
			}
			store := &archiveOps{ops: map[string]RuntimeOperation{op.ID: op}}
			_, err := (&Loop{runtimeStore: store, observer: releaseEvidenceObserver{present: map[string]bool{name: true}}}).releaseReliedOnAbsence(context.Background(), AssignmentRecord{Assignment: a})
			require.Error(t, err, "contradictory evidence must block terminal cleanup")
		})
	}
}

func TestReleaseEvidenceChecksLaterGenerationsAfterAbsence(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", Generation: 1}
	store := &archiveOps{ops: map[string]RuntimeOperation{}}
	var current string
	for g := 0; g <= 1; g++ {
		name, err := a.TopologyForGeneration(g)
		require.NoError(t, err)
		store.ops[name] = RuntimeOperation{ID: name, Topology: name, Intent: RuntimeIntentArchive, Status: RuntimeStatusSucceeded}
		current = name
	}
	_, err := (&Loop{runtimeStore: store, observer: releaseEvidenceObserver{present: map[string]bool{current: true}}}).releaseReliedOnAbsence(context.Background(), AssignmentRecord{Assignment: a})
	require.Error(t, err, "first generation absence must not hide a later contradiction")
}

type changingReleaseObserver struct {
	absentTopology
	calls int
}

func (o *changingReleaseObserver) Observe(_ context.Context, name string) (*campaign.TopologyStatus, error) {
	o.calls++
	if o.calls == 1 {
		return nil, nil
	}
	return &campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady}, nil
}
func (o *changingReleaseObserver) ObserveReleaseAbsence(ctx context.Context, name string) (bool, error) {
	status, err := o.Observe(ctx, name)
	return status == nil, err
}

type terminalReleaseStore struct {
	AssignmentStore
	committed bool
}

func (s *terminalReleaseStore) CommitAbandoned(context.Context, string, int64, campaign.FailureClass, string, Event) (bool, error) {
	s.committed = true
	return true, nil
}
func (s *terminalReleaseStore) CommitDestroyed(context.Context, string, int64, Event) (bool, error) {
	s.committed = true
	return true, nil
}

func TestArchiveContradictionBlocksBothTerminalOutcomes(t *testing.T) {
	for _, ready := range []bool{false, true} {
		t.Run(map[bool]string{false: "abandoned", true: "destroyed"}[ready], func(t *testing.T) {
			a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", IntentRevision: 1}
			if ready {
				outcome := campaign.OutcomeReady
				a.Outcome = &outcome
			}
			store := &terminalReleaseStore{}
			journal := &archiveOps{ops: map[string]RuntimeOperation{}}
			loop := &Loop{runtimeStore: journal, observer: &changingReleaseObserver{}}
			err := loop.archiveDurable(context.Background(), &executor{store: store, clock: ClockFunc(time.Now)}, AssignmentRecord{Assignment: a, CampaignState: campaign.StateArchived})
			require.Error(t, err)
			require.False(t, store.committed, "neither cleanup nor subnet release may commit after contradictory evidence")
		})
	}
}

func TestRecoverPendingReleaseAfterRestartUsesExplicitEvidence(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", IntentRevision: 2}
	name, err := a.TopologyForGeneration(0)
	require.NoError(t, err)
	for _, present := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "unknown acceptance with retained topology"}[present], func(t *testing.T) {
			op := RuntimeOperation{ID: "release", AssignmentID: a.ID, Topology: name, Intent: RuntimeIntentSuspend, IntentRevision: 2, OperationKey: "suspend:a:0:2", Status: RuntimeStatusPending, Version: 1}
			journal := &archiveOps{ops: map[string]RuntimeOperation{op.ID: op}}
			runtime := &runtimeProbeRecovery{unknown: present}
			newLoop := func() *Loop {
				return (&Loop{observer: releaseEvidenceObserver{present: map[string]bool{name: present}}}).WithRuntimeOperations(journal, runtime, &cleanupRecovery{})
			}
			_, _, err := newLoop().recoverPriorOperations(context.Background(), nil, AssignmentRecord{Assignment: a})
			if !present {
				require.NoError(t, err)
				require.Empty(t, runtime.keys)
				require.Equal(t, RuntimeStatusSucceeded, journal.ops[op.ID].Status)
				return
			}
			require.ErrorContains(t, err, "lost response")
			require.Equal(t, RuntimeStatusPending, journal.ops[op.ID].Status)
			runtime.unknown = false
			_, _, err = newLoop().recoverPriorOperations(context.Background(), nil, AssignmentRecord{Assignment: a})
			require.NoError(t, err)
			require.Equal(t, []string{op.OperationKey, op.OperationKey}, runtime.keys)
			require.Equal(t, RuntimeStatusSubmitted, journal.ops[op.ID].Status)
		})
	}
}

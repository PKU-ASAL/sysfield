package campaign

import "time"

type ActionKind string

const (
	// ActionWait means the observed state is acceptable and time has not run
	// out. It is the only action that does nothing.
	ActionWait ActionKind = "wait"
	// ActionCreate applies the topology for the first time this generation.
	ActionCreate ActionKind = "create"
	// ActionRebuild destroys the current generation and applies the next one.
	ActionRebuild ActionKind = "rebuild"
	// ActionCommitReady writes the ready outcome. Terminal.
	ActionCommitReady ActionKind = "commit_ready"
	// ActionCommitFailed writes the failed outcome with a class and a message.
	// Terminal.
	ActionCommitFailed ActionKind = "commit_failed"
	// ActionDestroy releases the topology of an already terminal assignment.
	ActionDestroy ActionKind = "destroy"
	// ActionSuspend releases a suspended assignment's topology and revokes its
	// access, without writing a terminal outcome or releasing its subnet slot —
	// so it can be reactivated later.
	ActionSuspend ActionKind = "suspend"
)

// Action is what the reconciler should do about one assignment this pass. It
// carries no side effects; the executor interprets it.
type Action struct {
	Kind           ActionKind
	FailureClass   FailureClass
	FailureMessage string
	NextGeneration int
}

// DecisionInput aggregates everything Decide is allowed to look at. Anything
// absent from this struct cannot influence the decision, which is what makes
// the function exhaustively testable.
type DecisionInput struct {
	Assignment Assignment
	// Observed is nil when the topology does not exist at all.
	Observed        *TopologyStatus
	CampaignState   State
	RebuildBudget   int
	Now             time.Time
	CleanupComplete bool
	CleanupTracked  bool
	// WaitForStateDuringConverging is enabled by the Firecracker provider,
	// where the provider may report a converging VM before its state file is
	// visible. Docker keeps the historical artifact rebuild behavior.
	WaitForStateDuringConverging bool
}

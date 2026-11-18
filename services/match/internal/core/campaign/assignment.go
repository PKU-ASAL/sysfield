package campaign

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"
)

var ErrInvalidAssignment = errors.New("invalid assignment")

// TopologyNamePrefix marks every topology this control plane manages. Orphan
// detection lists topologies carrying it and subtracts the expected set.
const TopologyNamePrefix = "cf-"

// identifierPattern keeps derived names inside what DNS-like resource names
// accept: lowercase, digits and dashes, with no leading or trailing dash.
var identifierPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidateIdentifier checks identifiers that are embedded in topology names,
// URLs, and Docker and runtime resource names.
func ValidateIdentifier(value string) error {
	if !identifierPattern.MatchString(value) {
		return fmt.Errorf("invalid resource identifier %q", value)
	}
	return nil
}

// NewCampaignID creates an opaque, DNS-safe campaign identifier. The display
// name remains the human-facing label; this ID is only for stable references.
func NewCampaignID() (string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("generate campaign id: %w", err)
	}
	return "cf-" + hex.EncodeToString(random[:]), nil
}

type Outcome string

const (
	OutcomeReady  Outcome = "ready"
	OutcomeFailed Outcome = "failed"
	// OutcomeDestroyed is the terminal outcome an archived campaign's
	// reconciler writes over ready/failed once the topology has been released.
	// It is the one outcome that may overwrite another terminal outcome:
	// archiving outranks convergence, so "was ready, then archived" ends as
	// destroyed, not ready.
	OutcomeDestroyed Outcome = "destroyed"
)

type FailureClass string

const (
	FailureTimeout          FailureClass = "timeout"
	FailureAssertionFailed  FailureClass = "assertion_failed"
	FailureRebuildExhausted FailureClass = "rebuild_exhausted"
	FailureSubnetExhausted  FailureClass = "subnet_exhausted"
	FailureAbandoned        FailureClass = "abandoned"
)

// FlagSpec declares one canary flag a scenario asks to be placed: its variable
// name (the key of apply's sensitive inputs and of the flag instance), the
// node the scenario's flaglization places it on, and its scoring weight (the
// dynamic-scoring seed consumed by the scoring platform). It is deliberately
// neutral — "where is the flag, how much is it worth" — so the flag mechanism
// stays decoupled from any one scenario's attack-chain semantics; authors
// decide the layering when they write the scenario, not here.
type FlagSpec struct {
	Name  string `json:"name" yaml:"name"`
	Node  string `json:"node" yaml:"node"`
	Value int    `json:"value" yaml:"value"`
}

// Assignment is the only entity in the system with a lifecycle. It carries the
// expected state, written once at commit, and the terminal outcome, written
// once by the reconciler. It deliberately has no intermediate state field: the
// current phase is projected from the topology's conditions on every read.
type Assignment struct {
	RuntimeIdentity string
	Retired         bool
	AdminPaused     bool
	AdminArchived   bool
	SuspendPending  bool
	CleanupState    string
	ControlVersion  int64
	HistoryVisible  bool
	ID              string
	CampaignID      string
	TeamID          string
	// ParticipantTeams is read from the owning Match seats, never topology naming.
	ParticipantTeams   [2]string
	RedTeamID          string
	BlueTeamID         string
	ScenarioRevisionID string
	// RuntimeRevision is the revision an apply must target: the content
	// address of the bundle's topology project as the worker runtime published
	// it. It differs from ScenarioRevisionID, which is the whole bundle's
	// digest. Stored in the column sysbox_revision.
	RuntimeRevision string
	// CanaryFlags are the flags the scenario declared in canary.yaml. Each
	// flag's Name is the sensitive HCL variable the plaintext is injected into
	// (the key of apply's inputs map); Node and Value are the placement and
	// scoring metadata the scoring platform and tooling consume.
	CanaryFlags     []FlagSpec
	TopologyName    string
	InputsDigest    string
	ReadyDeadlineAt time.Time

	Outcome         *Outcome
	FailureClass    FailureClass
	FailureMessage  string
	IntentRevision  int64
	SuspendRevision int64
	Generation      int

	// Active marks this assignment as the team's currently-active problem. A
	// suspended (inactive) assignment releases its topology and revokes access,
	// but stays non-terminal so it can be reactivated later.
	Active bool
}

func (a Assignment) IsTerminal() bool { return a.Outcome != nil }

// AbandonmentMessage distinguishes scenario removal from campaign archival
// when cleanup terminates an assignment that never finished preparing.
func (a Assignment) AbandonmentMessage() string {
	if a.AdminArchived {
		return "environment archived by administrator before assignment completed"
	}
	if a.Retired {
		return "scenario removed before assignment completed"
	}
	return "campaign archived before the assignment converged"
}

// ReadyForAccess reports whether the assignment projection permits issuing a
// credential. It is deliberately pure; the application layer still checks the
// campaign window and observes the runtime topology before granting access.
func (a Assignment) ReadyForAccess() bool {
	return !a.Retired && a.Active && a.Outcome != nil && *a.Outcome == OutcomeReady
}

// CanExecuteGeneration reports whether an external apply or subnet claim may
// target generation. Database adapters repeat this invariant in their SQL so
// a stale caller cannot bypass it between a read and a write.
func (a Assignment) CanExecuteGeneration(generation int) bool {
	return !a.Retired && a.Active && !a.IsTerminal() && generation == a.Generation
}

// DeriveAssignmentID builds a deterministic assignment id from the triple that
// uniquely identifies one (campaign, team, scenario revision). Building the
// same campaign twice yields the same ids, which is what makes commit
// idempotent without an external id generator.
func DeriveAssignmentID(campaignID, teamID, scenarioRevisionID string) string {
	sum := sha256.Sum256([]byte(campaignID + "\x00" + teamID + "\x00" + scenarioRevisionID))
	return "assign-" + hex.EncodeToString(sum[:])[:16]
}

// DeriveOffensiveMatchID identifies one team's aggregate multi-scenario match in
// a campaign. Individual scenario environments keep their assignment IDs.
func DeriveOffensiveMatchID(campaignID, teamID string) string {
	sum := sha256.Sum256([]byte(campaignID + "\x00match-offensive\x00" + teamID))
	return "match-" + hex.EncodeToString(sum[:])[:16]
}

// DeriveAdversarialMatchID identifies one fixed red-blue pairing.
func DeriveAdversarialMatchID(campaignID, redTeamID, blueTeamID string) string {
	sum := sha256.Sum256([]byte(campaignID + "\x00match-pair\x00" + redTeamID + "\x00" + blueTeamID))
	return "match-" + hex.EncodeToString(sum[:])[:16]
}

// DeriveTopologyName builds the deterministic topology name for one
// generation of one assignment. This name is the only mapping between an
// assignment and its topology; no table records it.
func DeriveTopologyName(campaignID, teamID, scenarioRevisionID string, generation int) (string, error) {
	if err := ValidateIdentifier(campaignID); err != nil {
		return "", fmt.Errorf("%w: campaign id %q", ErrInvalidAssignment, campaignID)
	}
	if err := ValidateIdentifier(teamID); err != nil {
		return "", fmt.Errorf("%w: team id %q", ErrInvalidAssignment, teamID)
	}
	if scenarioRevisionID == "" {
		return "", fmt.Errorf("%w: empty scenario revision", ErrInvalidAssignment)
	}
	if generation < 0 {
		return "", fmt.Errorf("%w: negative generation %d", ErrInvalidAssignment, generation)
	}

	short := ShortRevisionID(scenarioRevisionID)

	return fmt.Sprintf("%s%s-%s-%s-g%d", TopologyNamePrefix, campaignID, teamID, short, generation), nil
}

// ShortRevisionID returns the 8-hex short form of a scenario revision id — the
// same short embedded in topology names by DeriveTopologyName. The revision id
// is a digest with a prefix and is far too long for a resource name, so it is
// hashed down; collisions across two revisions of the same scenario would need
// a 32-bit match and would only affect naming within one campaign.
func ShortRevisionID(scenarioRevisionID string) string {
	sum := sha256.Sum256([]byte(scenarioRevisionID))
	return hex.EncodeToString(sum[:])[:8]
}

// TopologyForGeneration uses the immutable runtime identity for imported incarnations.
func (a Assignment) TopologyForGeneration(generation int) (string, error) {
	revision := a.ScenarioRevisionID
	if a.RuntimeIdentity != "" {
		revision = a.RuntimeIdentity
	}
	return DeriveTopologyName(a.CampaignID, a.TeamID, revision, generation)
}

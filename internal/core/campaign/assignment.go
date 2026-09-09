package campaign

import (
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
// accept: lowercase, digits and dashes, never leading with a dash.
var identifierPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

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
	FailureAbandoned        FailureClass = "abandoned"
)

// Assignment is the only entity in the system with a lifecycle. It carries the
// expected state, written once at commit, and the terminal outcome, written
// once by the reconciler. It deliberately has no intermediate state field: the
// current phase is projected from the topology's conditions on every read.
type Assignment struct {
	ID                 string
	CampaignID         string
	TeamID             string
	ScenarioRevisionID string
	// SysboxRevision is the sysbox-side revision digest that apply must target
	// (the sysbox/ subtree's content address, returned by POST /v1/revisions).
	// It differs from ScenarioRevisionID, which is the whole bundle's digest.
	SysboxRevision string
	// CanaryVariable is the name of the sensitive HCL variable the canary is
	// injected into (from canary.yaml). It is the key of apply's inputs map.
	CanaryVariable  string
	TopologyName    string
	InputsDigest    string
	ReadyDeadlineAt time.Time

	Outcome        *Outcome
	FailureClass   FailureClass
	FailureMessage string
	Generation     int
}

func (a Assignment) IsTerminal() bool { return a.Outcome != nil }

// DeriveAssignmentID builds a deterministic assignment id from the triple that
// uniquely identifies one (campaign, team, scenario revision). Building the
// same campaign twice yields the same ids, which is what makes commit
// idempotent without an external id generator.
func DeriveAssignmentID(campaignID, teamID, scenarioRevisionID string) string {
	sum := sha256.Sum256([]byte(campaignID + "\x00" + teamID + "\x00" + scenarioRevisionID))
	return "assign-" + hex.EncodeToString(sum[:])[:16]
}

// DeriveTopologyName builds the deterministic sysbox topology name for one
// generation of one assignment. This name is the only mapping between an
// assignment and its topology; no table records it.
func DeriveTopologyName(campaignID, teamID, scenarioRevisionID string, generation int) (string, error) {
	if !identifierPattern.MatchString(campaignID) {
		return "", fmt.Errorf("%w: campaign id %q", ErrInvalidAssignment, campaignID)
	}
	if !identifierPattern.MatchString(teamID) {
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

// DeriveTeamIndex builds the deterministic per-team subnet index (1..254) for
// one assignment's environment. It is derived from the assignment id — never
// persisted — so every apply of the same assignment gets the same index
// (rebuilds and re-applies do not drift) and two teams never collide. The
// scenario HCL places the index into a base CIDR via cidrsubnet(base, 8,
// index), so the subnet layout is the scenario author's concern; this only
// supplies the unique index.
func DeriveTeamIndex(assignmentID string) int {
	sum := sha256.Sum256([]byte("team:" + assignmentID))
	return int(sum[0])%254 + 1
}

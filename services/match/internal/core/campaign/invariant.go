package campaign

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var ErrDeadlineLayering = errors.New("deadline layering violated")

// OrphanTopologies returns the managed topologies that no expected assignment
// claims, sorted for stable reporting. Names without TopologyNamePrefix belong
// to someone else and are never reported.
//
// It reports rather than deletes: an orphan may be a superseded generation
// still being kept for forensics, or a human debugging by hand.
func OrphanTopologies(managed []string, expected []Assignment) []string {
	claimed := make(map[string]bool, len(expected))
	for _, assignment := range expected {
		claimed[assignment.TopologyName] = true
	}

	orphans := make([]string, 0, len(managed))
	for _, name := range managed {
		if !strings.HasPrefix(name, TopologyNamePrefix) {
			continue
		}
		if claimed[name] {
			continue
		}
		orphans = append(orphans, name)
	}

	sort.Strings(orphans)
	return orphans
}

// ValidateDeadlineLayering enforces that the innermost budget expires first, so
// that the layer reporting the failure is the one that knows the most about it.
//
// The scenario's own check timeout must expire before the topology's convergence
// budget, which must expire before the assignment's readiness deadline. When the
// order is inverted, the operator receives the outermost layer's generic error
// and the actual cause is lost.
func ValidateDeadlineLayering(checkTimeout, topologyBudget, assignmentBudget time.Duration) error {
	if checkTimeout <= 0 {
		return fmt.Errorf("%w: check timeout must be positive, got %s", ErrDeadlineLayering, checkTimeout)
	}
	if topologyBudget <= checkTimeout {
		return fmt.Errorf("%w: topology budget %s must exceed check timeout %s",
			ErrDeadlineLayering, topologyBudget, checkTimeout)
	}
	if assignmentBudget <= topologyBudget {
		return fmt.Errorf("%w: assignment budget %s must exceed topology budget %s",
			ErrDeadlineLayering, assignmentBudget, topologyBudget)
	}
	return nil
}

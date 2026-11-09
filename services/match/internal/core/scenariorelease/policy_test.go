package scenariorelease

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGraphValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules []Scenario
		valid bool
	}{
		{"branch", []Scenario{{"a", Rule{}}, {"b", Rule{}}, {"c", Rule{Prerequisites: []string{"a", "b"}}}}, true},
		{"cycle even overridden", []Scenario{{"a", Rule{Mode: ForceOpen, Prerequisites: []string{"b"}}}, {"b", Rule{Prerequisites: []string{"a"}}}}, false},
		{"self", []Scenario{{"a", Rule{Prerequisites: []string{"a"}}}}, false},
		{"missing", []Scenario{{"a", Rule{Prerequisites: []string{"b"}}}}, false},
		{"duplicate", []Scenario{{"a", Rule{}}, {"b", Rule{Prerequisites: []string{"a", "a"}}}}, false},
		{"bad mode", []Scenario{{"a", Rule{Mode: "other"}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.rules)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}
func TestModesNeverOverrideMembership(t *testing.T) {
	for _, mode := range []Mode{Auto, ForceOpen, ForceClosed} {
		require.False(t, Evaluate(mode, false, nil).Available)
	}
	require.True(t, Evaluate(Auto, true, nil).Available)
	require.False(t, Evaluate(Auto, true, []string{"b"}).Available)
	require.True(t, Evaluate(ForceOpen, true, []string{"b"}).Available)
	require.False(t, Evaluate(ForceClosed, true, nil).Available)
	require.Error(t, (Decision{}).Check(), "unknown policy fails closed")
}

package scenario_test

import (
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// An environment runs on one worker. A bundle that asks Sysbox to split it
// across hosts is refused at import, whatever its fragments contain.
func TestABundleSplitAcrossHostsIsRefused(t *testing.T) {
	files := scenario.BundleFiles{
		"sysbox/field.sysbox.hcl":        []byte(`check "root" { assert { condition = true } }`),
		"sysbox/fragments/a.hcl":         []byte(`check "a" { assert { condition = true } }`),
		"sysbox/fragments/b.hcl":         []byte(`check "b" { assert { condition = true } }`),
		"sysbox/distributed.sysbox.json": []byte(`{"schema_version":1,"fragments":[{"id":"a","entrypoint":"fragments/a.hcl"},{"id":"b","entrypoint":"fragments/b.hcl"}]}`),
	}
	err := scenario.RequireChecks(files)
	require.ErrorIs(t, err, scenario.ErrSplitTopology)
	require.ErrorIs(t, err, scenario.ErrIncompleteBundle, "import maps it like any other rejected bundle")

	delete(files, "sysbox/distributed.sysbox.json")
	require.NoError(t, scenario.RequireChecks(files))
}

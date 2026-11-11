package scenario_test

import (
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestDistributedBundleRequiresChecksInEveryFragment(t *testing.T) {
	for _, variant := range []string{"valid", "unchecked child", "parent cannot mask child", "bad schema", "missing file", "unsafe path", "duplicate fragment", "empty manifest", "invalid JSON"} {
		t.Run(variant, func(t *testing.T) {
			files := scenario.BundleFiles{"sysbox/field.sysbox.hcl": []byte("# coordinator owns no host resources\n"), "sysbox/fragments/a.hcl": []byte("check \"a\" { assert { condition = true } }"), "sysbox/fragments/b.hcl": []byte("check \"b\" { assert { condition = true } }")}
			fragments := []map[string]string{{"id": "a", "entrypoint": "fragments/a.hcl"}, {"id": "b", "entrypoint": "fragments/b.hcl"}}
			manifest := map[string]any{"schema_version": 1, "fragments": fragments}
			switch variant {
			case "unchecked child":
				files["sysbox/fragments/b.hcl"] = []byte("# check \"fake\" {}")
			case "parent cannot mask child":
				files["sysbox/field.sysbox.hcl"] = []byte("check \"parent\" { assert { condition = true } }")
				delete(files, "sysbox/fragments/b.hcl")
			case "bad schema":
				manifest["schema_version"] = 2
			case "missing file":
				delete(files, "sysbox/fragments/b.hcl")
			case "unsafe path":
				fragments[1]["entrypoint"] = "../fragments/a.hcl"
			case "duplicate fragment":
				fragments[1]["id"] = "a"
			case "empty manifest":
				manifest["fragments"] = []any{}
			}
			raw, err := json.Marshal(manifest)
			require.NoError(t, err)
			if variant == "invalid JSON" {
				raw = []byte("{")
			}
			files["sysbox/distributed.sysbox.json"] = raw
			err = scenario.RequireChecks(files)
			if variant == "valid" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, scenario.ErrIncompleteBundle)
			}
		})
	}
}

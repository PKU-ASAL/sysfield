package scenario_test

import (
	"errors"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

func TestHasRootCheckBlock(t *testing.T) {
	cases := map[string]struct {
		src  string
		want bool
	}{
		"plain block": {
			src:  "check \"web_up\" {\n  assert {\n    condition = true\n  }\n}\n",
			want: true,
		},
		"label and brace on separate lines": {
			src:  "check \"web_up\"\n{\n  assert {\n    condition = true\n  }\n}\n",
			want: true,
		},
		"indented block": {
			src:  "  check \"web_up\" {\n    assert {}\n  }\n",
			want: true,
		},
		"line comment": {
			src:  "# check \"commented_out\" {}\nresource \"x\" \"y\" {}\n",
			want: false,
		},
		"slash comment": {
			src:  "// check \"commented_out\" {}\nresource \"x\" \"y\" {}\n",
			want: false,
		},
		"block comment": {
			src:  "/*\ncheck \"commented_out\" {}\n*/\nresource \"x\" \"y\" {}\n",
			want: false,
		},
		"inside a quoted string": {
			src:  "locals {\n  note = \"check \\\"fake\\\" {}\"\n}\n",
			want: false,
		},
		"inside a heredoc": {
			src:  "locals {\n  script = <<-EOF\ncheck \"fake\" {}\nEOF\n}\n",
			want: false,
		},
		"nested inside another block": {
			src:  "resource \"x\" \"y\" {\n  check \"nested\" {}\n}\n",
			want: false,
		},
		"attribute named check": {
			src:  "locals {\n  check = \"not a block\"\n}\n",
			want: false,
		},
		"plural checks": {
			src:  "locals {\n  checks = [\"a\"]\n}\n",
			want: false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			files := scenario.BundleFiles{"sysbox/field.sysbox.hcl": []byte(tc.src)}
			got := scenario.RequireChecks(files) == nil
			require.Equal(t, tc.want, got)
		})
	}
}

func TestRequireChecks(t *testing.T) {
	rootWithCheck := scenario.BundleFiles{
		"sysbox/field.sysbox.hcl": []byte("check \"web_up\" {\n  assert { condition = true }\n}\n"),
		"metadata.yaml":           []byte("task_low: x\n"),
	}
	require.NoError(t, scenario.RequireChecks(rootWithCheck))

	moduleOnlyCheck := scenario.BundleFiles{
		"sysbox/field.sysbox.hcl": []byte("module \"m\" {\n  source = \"./modules/m\"\n}\n"),
		"sysbox/modules/m/main.hcl": []byte(
			"check \"module_check\" {\n  assert { condition = true }\n}\n"),
	}
	err := scenario.RequireChecks(moduleOnlyCheck)
	require.ErrorIs(t, err, scenario.ErrNoChecks)
	require.ErrorIs(t, err, scenario.ErrIncompleteBundle)

	var userMessage interface{ UserMessage() string }
	require.ErrorAs(t, err, &userMessage)
	require.Contains(t, userMessage.UserMessage(), "check")

	noHCL := scenario.BundleFiles{"sysbox/assets/readme.txt": []byte("no topology")}
	require.True(t, errors.Is(scenario.RequireChecks(noHCL), scenario.ErrNoChecks))
}

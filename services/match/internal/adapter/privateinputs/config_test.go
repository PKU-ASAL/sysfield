package privateinputs

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestPrivateInputsAreBoundAndNotShared(t *testing.T) {
	rev := "sha256:" + strings.Repeat("1", 64)
	raw, _ := json.Marshal(map[string]binding{"assign-one": {Revision: rev, Inputs: map[string]string{"db_password": "example-test-value"}}})
	c, err := New(string(raw))
	require.NoError(t, err)
	values, err := c.Inputs(t.Context(), "assign-one", rev)
	require.NoError(t, err)
	require.Equal(t, "example-test-value", values["db_password"])
	values["db_password"] = "mutated"
	again, err := c.Inputs(t.Context(), "assign-one", rev)
	require.NoError(t, err)
	require.Equal(t, "example-test-value", again["db_password"])
	other, err := c.Inputs(t.Context(), "assign-two", rev)
	require.NoError(t, err)
	require.Nil(t, other)
	_, err = c.Inputs(t.Context(), "assign-one", "sha256:"+strings.Repeat("2", 64))
	require.Error(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.Inputs(ctx, "assign-one", rev)
	require.Error(t, err)
}

func TestPrivateInputConfigurationErrorsDoNotEchoValues(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"a":{"revision":"private-example","inputs":{}}}`, `{"a":{"secret":"private-example"}}`, `{} {}`, `{} junk`} {
		_, err := New(raw)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-example")
	}
	c, err := New("")
	require.NoError(t, err)
	values, err := c.Inputs(t.Context(), "any", "any")
	require.NoError(t, err)
	require.Nil(t, values)
}

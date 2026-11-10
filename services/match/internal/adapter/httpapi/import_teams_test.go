package httpapi

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestTeamCSVUsesNamesAndAuxiliaryEmail(t *testing.T) {
	rows, err := parseTeamCSV("队名,邮箱\n第一队,a@example.com\n第二队,\n")
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "第一队", rows[0].Name)
	require.Equal(t, "a@example.com", rows[0].Email)
	for _, raw := range []string{"", "a", "a,x\na,y", ",a@example.com"} {
		_, err = parseTeamCSV(raw)
		require.Error(t, err)
	}
}

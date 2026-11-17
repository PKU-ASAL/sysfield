package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"

	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"github.com/stretchr/testify/require"
)

func TestBScoreObjectiveRequest(t *testing.T) {
	var command bs.Command
	r := httptest.NewRequest("POST", "/v1/scoring-adjustments", strings.NewReader(`{"request_id":"one","assignment_id":"a","scenario_revision_id":"r","generation":0,"objective_key":"second","version":1,"deduction_basis_points":2000}`))
	w := httptest.NewRecorder()
	require.True(t, readBScoreJSON(w, r, &command), w.Body.String())
	require.Equal(t, "second", command.ObjectiveKey)
	require.NotNil(t, command.BPS)
	require.Equal(t, 2000, *command.BPS)
}

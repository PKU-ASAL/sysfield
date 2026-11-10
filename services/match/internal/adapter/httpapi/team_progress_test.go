package httpapi

import (
	"context"
	"encoding/csv"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/teamprogress"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

type progressStub struct{ page teamprogress.Page }

func (p progressStub) ProgressTeams(context.Context, string, string, string, int) (teamprogress.Page, error) {
	return p.page, nil
}
func TestTeamProgressCSVPreservesUnpairedTeamAndEscapesFormula(t *testing.T) {
	s := &Server{teamProgress: progressStub{page: teamprogress.Page{Teams: []teamprogress.Team{{ID: "t1", Name: "=SUM(1)", Matches: []teamprogress.Match{}}}}}}
	r := httptest.NewRequest("GET", "/?format=csv", nil)
	r.SetPathValue("campaign_id", "c")
	w := httptest.NewRecorder()
	s.handleTeamProgress(w, r)
	require.Equal(t, 200, w.Code)
	records, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Len(t, records[0], 13)
	require.Len(t, records[1], 13)
	require.Equal(t, "'=SUM(1)", records[1][4])
}

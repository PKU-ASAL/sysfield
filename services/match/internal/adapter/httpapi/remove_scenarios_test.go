package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

type removeScenarioCatalog struct {
	err     error
	removed []string
}

func (c *removeScenarioCatalog) ListScenarios(context.Context) ([]scenario.Revision, error) {
	return nil, nil
}

func (c *removeScenarioCatalog) GetScenario(context.Context, string) (scenario.Revision, []campaign.FlagSpec, error) {
	return scenario.Revision{}, nil, nil
}

func (c *removeScenarioCatalog) DeleteScenarios(_ context.Context, revisionIDs []string) error {
	c.removed = append([]string(nil), revisionIDs...)
	return c.err
}

func TestRemoveScenariosReturnsRemovedRevisions(t *testing.T) {
	catalog := &removeScenarioCatalog{}
	s := &Server{scenarios: catalog}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "/v1/scenarios", strings.NewReader(`{"revision_ids":["rev-1","rev-2"]}`))

	s.handleRemoveScenarios(w, r)

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, []string{"rev-1", "rev-2"}, catalog.removed)
	require.JSONEq(t, `{"removed":["rev-1","rev-2"]}`, w.Body.String())
}

func TestRemoveScenariosRejectsInvalidRequests(t *testing.T) {
	for name, body := range map[string]string{
		"malformed": `{`,
		"empty":     `{"revision_ids":[]}`,
		"blank id":  `{"revision_ids":[""]}`,
		"duplicate": `{"revision_ids":["rev-1","rev-1"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			catalog := &removeScenarioCatalog{}
			s := &Server{scenarios: catalog}
			w := httptest.NewRecorder()
			s.handleRemoveScenarios(w, httptest.NewRequest(http.MethodDelete, "/v1/scenarios", strings.NewReader(body)))

			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Empty(t, catalog.removed)
		})
	}
}

func TestRemoveScenariosMapsCatalogErrors(t *testing.T) {
	for name, testCase := range map[string]struct {
		err    error
		status int
	}{
		"missing": {fmtError(scenario.ErrNotFound), http.StatusNotFound},
		"in use":  {fmtError(scenario.ErrInUse), http.StatusConflict},
		"storage": {errors.New("database unavailable"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := &removeScenarioCatalog{err: testCase.err}
			s := &Server{scenarios: catalog}
			w := httptest.NewRecorder()
			s.handleRemoveScenarios(w, httptest.NewRequest(http.MethodDelete, "/v1/scenarios", strings.NewReader(`{"revision_ids":["rev-1"]}`)))

			require.Equal(t, testCase.status, w.Code)
		})
	}
}

func fmtError(err error) error {
	return errors.Join(errors.New("catalog operation failed"), err)
}

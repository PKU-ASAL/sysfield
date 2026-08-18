package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/competition"
	"github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/stretchr/testify/require"
)

type lifecycleStub struct{ created competition.Competition }

func (s *lifecycleStub) Create(_ context.Context, id, name string) (competition.Competition, error) {
	c, err := competition.NewCompetition(id, name, time.Now().UTC())
	s.created = c
	return c, err
}
func (s *lifecycleStub) Freeze(_ context.Context, _ string, _ int64) (competition.Competition, error) {
	c := s.created
	_ = c.Freeze(time.Now().UTC())
	return c, nil
}
func (*lifecycleStub) SavePreflight(context.Context, string, competition.PreflightReport) error {
	return nil
}
func (*lifecycleStub) BeginPreparation(context.Context, string, int64, string) (competition.Preparation, error) {
	return competition.Preparation{}, nil
}
func (*lifecycleStub) MarkPreparationReady(context.Context, string, string, int64) (competition.Competition, error) {
	return competition.Competition{}, nil
}
func (*lifecycleStub) Open(context.Context, string, int64) (competition.Competition, error) {
	return competition.Competition{}, nil
}
func (*lifecycleStub) End(context.Context, string, int64) (competition.Competition, error) {
	return competition.Competition{}, nil
}
func (*lifecycleStub) Archive(context.Context, string, int64, bool) (competition.Competition, error) {
	return competition.Competition{}, nil
}

func TestCompetitionLifecycleAPIRequiresAdminAndIdempotency(t *testing.T) {
	stub := &lifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, AdminToken: "admin"})
	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions", strings.NewReader(`{"id":"trial","name":"Trial"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.Contains(t, response.Body.String(), "Idempotency-Key")

	request = httptest.NewRequest(http.MethodPost, "/v1/admin/competitions", strings.NewReader(`{"id":"trial","name":"Trial"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "create-trial")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())

	request = httptest.NewRequest(http.MethodPost, "/v1/admin/competitions/trial/freeze", strings.NewReader(`{"expected_version":1}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "freeze-trial")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
}

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/app/activate"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type activationStub struct {
	principal identity.Principal
	id        string
	err       error
}

func (s *activationStub) Activate(_ context.Context, p identity.Principal, id string) error {
	s.principal = p
	s.id = id
	return s.err
}
func TestActivationHTTPDelegatesPrincipalAndMapsErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{nil, 200}, {campaign.ErrNotFound, 404}, {identity.ErrForbidden, 403}, {activate.ErrUnavailable, 409}, {errors.New("database failed"), 500}} {
		stub := &activationStub{err: tc.err}
		s := &Server{activator: stub}
		p := identity.Principal{SubjectID: "user", Kind: identity.User, CampaignID: "camp", TeamID: "team"}
		r := httptest.NewRequest("POST", "/v1/contestant/assignments/a/activate", nil)
		r.SetPathValue("assignment_id", "a")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		s.handleContestantActivate(w, r)
		require.Equal(t, tc.status, w.Code)
		require.Equal(t, p, stub.principal)
		require.Equal(t, "a", stub.id)
		if tc.err == nil {
			require.JSONEq(t, `{"activated":"a"}`, w.Body.String())
		}
	}
}

func TestActivationUnavailableHasUsefulMessage(t *testing.T) {
	message := activate.ErrUnavailable.(interface{ UserMessage() string }).UserMessage()
	for _, err := range []error{activate.ErrUnavailable, fmt.Errorf("private context: %w", activate.ErrUnavailable)} {
		s := &Server{activator: &activationStub{err: err}}
		r := httptest.NewRequest("POST", "/v1/contestant/assignments/a/activate", nil)
		r.SetPathValue("assignment_id", "a")
		w := httptest.NewRecorder()
		s.handleContestantActivate(w, r)
		require.Equal(t, 409, w.Code)
		var result struct {
			Error string `json:"error"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, message, result.Error)
	}
}

func TestActivationRejectionsPreserveConcreteMessages(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{activate.ErrNotStarted, 409},
		{activate.ErrClosed, 409},
		{activate.ErrArchived, 409},
		{activate.ErrExpired, 409},
		{activate.ErrResetting, 409},
		{activate.ErrPaused, 409},
		{activate.ErrRetired, 409},
		{activate.ErrDestroyed, 409},
		{campaign.ErrNotFound, 404},
		{context.DeadlineExceeded, 503},
		{context.Canceled, 503},
		{errors.New("private database error"), 500},
	} {
		t.Run(tc.err.Error(), func(t *testing.T) {
			s := &Server{activator: &activationStub{err: tc.err}}
			r := httptest.NewRequest("POST", "/v1/contestant/assignments/a/activate", nil)
			r.SetPathValue("assignment_id", "a")
			w := httptest.NewRecorder()
			s.handleContestantActivate(w, r)
			require.Equal(t, tc.status, w.Code)
			var result struct {
				Error string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			var message interface{ UserMessage() string }
			if errors.As(tc.err, &message) {
				require.Equal(t, message.UserMessage(), result.Error)
			} else {
				require.NotEmpty(t, result.Error)
				require.NotEqual(t, tc.err.Error(), result.Error, "internal diagnostics must not be exposed")
				require.Contains(t, result.Error, "刷新", "technical failures should give a recovery action")
			}
			require.NotEqual(t, "操作失败", result.Error)
			require.NotEqual(t, "服务暂不可用", result.Error)
		})
	}
}

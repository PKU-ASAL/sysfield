package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
)

func TestResetErrorIncludesSpecificRejectionCode(t *testing.T) {
	for _, tc := range []struct {
		err    *reset.Rejection
		parent error
		status int
	}{
		{reset.ErrNotStarted, reset.ErrPolicy, 409},
		{reset.ErrClosed, reset.ErrPolicy, 409},
		{reset.ErrInactive, reset.ErrPolicy, 409},
		{reset.ErrSuspending, reset.ErrPolicy, 409},
		{reset.ErrRemoved, reset.ErrPolicy, 409},
		{reset.ErrDisabled, reset.ErrPolicy, 409},
		{reset.ErrQuotaExhausted, reset.ErrPolicy, 409},
		{reset.ErrCooldown, reset.ErrPolicy, 409},
		{reset.ErrAwaitingApproval, reset.ErrConflict, 409},
		{reset.ErrPending, reset.ErrConflict, 409},
		{reset.ErrRunning, reset.ErrConflict, 409},
		{reset.ErrPayloadChanged, reset.ErrConflict, 409},
		{reset.ErrDecided, reset.ErrConflict, 409},
		{reset.ErrNotAbandonable, reset.ErrConflict, 409},
		{reset.ErrReasonRequired, reset.ErrInvalidRequest, 400},
		{reset.ErrReasonTooLong, reset.ErrInvalidRequest, 400},
	} {
		t.Run(tc.err.Code(), func(t *testing.T) {
			wrapped := fmt.Errorf("admission: %w", tc.err)
			if !errors.Is(wrapped, tc.parent) {
				t.Fatal("lost existing error category")
			}
			w := httptest.NewRecorder()
			resetError(w, wrapped)
			var body struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if w.Code != tc.status || body.Code != tc.err.Code() || body.Error != tc.err.UserMessage() {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestResetUnavailableIsNotAStateConflict(t *testing.T) {
	w := httptest.NewRecorder()
	resetError(w, reset.ErrUnavailable)
	if w.Code != 503 {
		t.Fatalf("got %d want 503", w.Code)
	}
}

func TestResetResponseKeepsPublicFailuresAndHidesStoredDiagnostics(t *testing.T) {
	for _, message := range []string{reset.ErrQuotaExhausted.UserMessage(), "新环境启动失败", "database password=private"} {
		original := reset.Request{Failure: message}
		out := resetResponse(original)
		want := message
		if message == "database password=private" {
			want = "重置失败"
		}
		if out.Failure != want || original.Failure != message {
			t.Fatalf("unexpected failure projection: %#v", out)
		}
	}
}

func TestPlacementErrorsAreForbiddenForTeamsAndBadRequestsForNamesOrModes(t *testing.T) {
	for err, want := range map[error]int{reset.ErrPlacementForbidden: 403, reset.ErrPlacementInvalid: 400} {
		w := httptest.NewRecorder()
		resetError(w, err)
		if w.Code != want {
			t.Errorf("%v: got %d want %d", err, w.Code, want)
		}
	}
}

func TestResidueRejectionsAreConflictsWithTheirOwnCodes(t *testing.T) {
	for _, err := range []*reset.Rejection{reset.ErrResidueNotNeeded, reset.ErrResidueWrongWorker, reset.ErrResidueNoWaitingReset, reset.ErrWorkerAnswering} {
		w := httptest.NewRecorder()
		resetError(w, err)
		var body map[string]string
		if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil || w.Code != 409 || body["code"] != err.Code() || body["code"] == "" {
			t.Errorf("%v: %d %s", err, w.Code, w.Body.String())
		}
	}
}

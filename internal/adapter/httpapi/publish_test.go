package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// fakePublisher is an in-memory stand-in for the publish use case. It records
// the decoded bundle it was handed and returns a fixed revision (or a fixed
// error), so a handler test never touches a database or a sysbox server.
type fakePublisher struct {
	rev scenario.Revision
	err error

	gotFiles    scenario.BundleFiles
	gotMetadata map[string]string
	gotFlags    []campaign.FlagSpec
}

func (f *fakePublisher) Publish(_ context.Context, files scenario.BundleFiles, metadata map[string]string, flags []campaign.FlagSpec) (scenario.Revision, error) {
	f.gotFiles = files
	f.gotMetadata = metadata
	f.gotFlags = flags
	if f.err != nil {
		return scenario.Revision{}, f.err
	}
	return f.rev, nil
}

// b64 base64-encodes s the way the request contract expects each file value.
func b64(t *testing.T, s string) string {
	t.Helper()
	return base64.StdEncoding.EncodeToString([]byte(s))
}

// publishBody builds the POST /v1/scenarios JSON body from a path → base64 map.
func publishBody(t *testing.T, files map[string]string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"files": files})
	require.NoError(t, err)
	return string(raw)
}

func TestPublishScenarioReturnsRevision(t *testing.T) {
	publisher := &fakePublisher{rev: scenario.Revision{RevisionID: "sha256:abc", Digest: "sha256:abc"}}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: publisher, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	files := map[string]string{
		"sysbox/main.hcl": b64(t, `variable "flag" { sensitive = true }`),
		"canary.yaml":     b64(t, "canary:\n  flags:\n    - name: flag\n"),
		"metadata.yaml":   b64(t, "name: demo\ndifficulty: medium\n"),
	}

	rec := doRequest(t, srv, http.MethodPost, "/v1/scenarios", publishBody(t, files))
	require.Equal(t, http.StatusCreated, rec.Code)

	var result publishScenarioResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, "sha256:abc", result.RevisionID)
	require.Equal(t, "sha256:abc", result.Digest)

	require.Equal(t, []campaign.FlagSpec{{Name: "flag"}}, publisher.gotFlags)
	require.Equal(t, map[string]string{"name": "demo", "difficulty": "medium"}, publisher.gotMetadata)
	require.Equal(t, []byte(`variable "flag" { sensitive = true }`), publisher.gotFiles["sysbox/main.hcl"])
}

func TestPublishScenarioOptionalFilesAreEmptyNotError(t *testing.T) {
	publisher := &fakePublisher{rev: scenario.Revision{RevisionID: "sha256:x", Digest: "sha256:x"}}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: publisher, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	files := map[string]string{
		"sysbox/main.hcl": b64(t, "resource \"sysbox_node\" \"web\" {}"),
	}
	rec := doRequest(t, srv, http.MethodPost, "/v1/scenarios", publishBody(t, files))
	require.Equal(t, http.StatusCreated, rec.Code)
	require.Empty(t, publisher.gotFlags, "a missing canary.yaml must mean no flags")
	require.Empty(t, publisher.gotMetadata, "a missing metadata.yaml must mean empty metadata")
}

func TestPublishScenarioStoresSlaInMetadata(t *testing.T) {
	publisher := &fakePublisher{rev: scenario.Revision{RevisionID: "sha256:x", Digest: "sha256:x"}}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: publisher, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	slaYAML := "sla:\n  external:\n    - service: web-http\n      node: web\n"
	files := map[string]string{
		"sysbox/main.hcl": b64(t, "resource \"sysbox_node\" \"web\" {}"),
		"sla.yaml":        b64(t, slaYAML),
	}
	rec := doRequest(t, srv, http.MethodPost, "/v1/scenarios", publishBody(t, files))
	require.Equal(t, http.StatusCreated, rec.Code)
	require.Equal(t, slaYAML, publisher.gotMetadata["sla"],
		"sla.yaml must be stored verbatim under metadata[\"sla\"] for the reverse-look-up")
}

func TestPublishScenarioMalformedCanaryReturns400(t *testing.T) {
	publisher := &fakePublisher{rev: scenario.Revision{RevisionID: "sha256:x", Digest: "sha256:x"}}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: publisher, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	files := map[string]string{
		"sysbox/main.hcl": b64(t, "resource {}"),
		"canary.yaml":     b64(t, "canary: [\n"),
	}
	rec := doRequest(t, srv, http.MethodPost, "/v1/scenarios", publishBody(t, files))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Nil(t, publisher.gotFiles, "a malformed canary.yaml must never reach the use case")
}

func TestPublishScenarioInvalidBase64Returns400(t *testing.T) {
	publisher := &fakePublisher{}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: publisher, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	rec := doRequest(t, srv, http.MethodPost, "/v1/scenarios", `{"files": {"sysbox/main.hcl": "!!not-base64!!"}}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestPublishScenarioIncompleteBundleReturns400(t *testing.T) {
	publisher := &fakePublisher{err: &scenario.ShapeError{Missing: []string{scenario.SysboxDirectoryPrefix}}}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: publisher, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	files := map[string]string{"canary.yaml": b64(t, "canary:\n  flags:\n    - name: flag\n")}
	rec := doRequest(t, srv, http.MethodPost, "/v1/scenarios", publishBody(t, files))
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestPublishScenarioPublisherErrorReturns500(t *testing.T) {
	publisher := &fakePublisher{err: errors.New("sysbox down")}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: publisher, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	files := map[string]string{"sysbox/main.hcl": b64(t, "resource {}")}
	rec := doRequest(t, srv, http.MethodPost, "/v1/scenarios", publishBody(t, files))
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}

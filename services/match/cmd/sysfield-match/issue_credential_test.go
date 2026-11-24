package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type fakeService struct {
	issued   []string
	revoked  []string
	known    map[string]identity.Principal // raw token -> principal
	issueErr error
	onIssue  func()
}

func (f *fakeService) IssueProfile(_ context.Context, issuer identity.Principal, campaign, profile string, days int) (credentials.Token, string, error) {
	if f.issueErr != nil {
		return credentials.Token{}, "", f.issueErr
	}
	f.issued = append(f.issued, profile+"@"+campaign)
	if f.onIssue != nil {
		f.onIssue()
	}
	raw := "cf_secret-" + profile
	if f.known == nil {
		f.known = map[string]identity.Principal{}
	}
	f.known[raw] = identity.Principal{Kind: identity.Service, SubjectID: profile, Bounds: identity.Bounds{CampaignID: campaign}}
	return credentials.Token{ID: "id-" + profile, ExpiresAt: time.Now().Add(time.Hour)}, raw, nil
}
func (f *fakeService) Authenticate(_ context.Context, raw string) (identity.Principal, error) {
	if p, ok := f.known[raw]; ok {
		return p, nil
	}
	return identity.Principal{}, identity.ErrUnauthenticated
}
func (f *fakeService) Revoke(_ context.Context, _ identity.Principal, id string) error {
	f.revoked = append(f.revoked, id)
	return nil
}

type fakeAdmins struct{ err error }

func (a fakeAdmins) ApprovedAdmin(_ context.Context, ref string) (identity.Principal, error) {
	if a.err != nil {
		return identity.Principal{}, a.err
	}
	return identity.Principal{Kind: identity.User, SubjectID: ref, Role: "admin"}, nil
}

func args(out string, extra ...string) []string {
	return append([]string{"--campaign", "c1", "--profile", "scorer", "--admin", "ops@example.org", "--out", out}, extra...)
}

func TestIssueWritesTheTokenToTheFileOnlyAndNeverPrintsIt(t *testing.T) {
	out := filepath.Join(t.TempDir(), "scorer-platform-token")
	var stdout bytes.Buffer
	svc := &fakeService{}
	require.NoError(t, issueServiceCredential(t.Context(), args(out), svc, fakeAdmins{}, &stdout))
	body, err := os.ReadFile(out)
	require.NoError(t, err)
	require.Equal(t, "cf_secret-scorer\n", string(body))
	info, err := os.Stat(out)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o640), info.Mode().Perm())
	require.NotContains(t, stdout.String(), "cf_secret", "the token must not appear on stdout")
	require.Contains(t, stdout.String(), "id-scorer")
	entries, _ := os.ReadDir(filepath.Dir(out))
	require.Len(t, entries, 1, "no temporary file may be left behind")
}

func TestASecondRunWithTheSameFileIssuesNothing(t *testing.T) {
	out := filepath.Join(t.TempDir(), "token")
	svc := &fakeService{}
	require.NoError(t, issueServiceCredential(t.Context(), args(out), svc, fakeAdmins{}, &bytes.Buffer{}))
	var stdout bytes.Buffer
	require.NoError(t, issueServiceCredential(t.Context(), args(out), svc, fakeAdmins{}, &stdout))
	require.Equal(t, []string{"scorer@c1"}, svc.issued, "the credential must not be issued twice")
	require.Contains(t, stdout.String(), "nothing issued")
}

func TestAFileHoldingAnotherCredentialIsNeverOverwritten(t *testing.T) {
	for name, tc := range map[string]struct{ content, campaign string }{
		"garbage":        {"not-a-token", "c1"},
		"other campaign": {"cf_secret-scorer", "c2"},
	} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "token")
			svc := &fakeService{}
			if tc.content == "cf_secret-scorer" {
				_, _, _ = svc.IssueProfile(t.Context(), identity.Principal{}, "c1", "scorer", 1)
				svc.issued = nil
			}
			require.NoError(t, os.WriteFile(out, []byte(tc.content+"\n"), 0o640))
			err := issueServiceCredential(t.Context(), []string{"--campaign", tc.campaign, "--profile", "scorer", "--admin", "a", "--out", out}, svc, fakeAdmins{}, &bytes.Buffer{})
			require.ErrorContains(t, err, "already exists but is not a valid")
			require.Empty(t, svc.issued)
			body, _ := os.ReadFile(out)
			require.Equal(t, tc.content+"\n", string(body))
		})
	}
}

func TestOnlyFixedProfilesAreAccepted(t *testing.T) {
	out := filepath.Join(t.TempDir(), "token")
	svc := &fakeService{}
	err := issueServiceCredential(t.Context(), []string{"--campaign", "c1", "--profile", "评分服务scorer", "--admin", "a", "--out", out}, svc, fakeAdmins{}, &bytes.Buffer{})
	require.ErrorIs(t, err, credentials.ErrUnknownProfile)
	require.Empty(t, svc.issued)
	require.NoFileExists(t, out)
}

func TestMissingFlagsAndUnknownAdminsAreRefusedBeforeAnythingIsIssued(t *testing.T) {
	dir := t.TempDir()
	svc := &fakeService{}
	require.Error(t, issueServiceCredential(t.Context(), []string{"--campaign", "c1"}, svc, fakeAdmins{}, &bytes.Buffer{}))
	err := issueServiceCredential(t.Context(), args(filepath.Join(dir, "t")), svc, fakeAdmins{err: identity.ErrForbidden}, &bytes.Buffer{})
	require.ErrorContains(t, err, "approved administrator")
	require.Empty(t, svc.issued)
	entries, _ := os.ReadDir(dir)
	require.Empty(t, entries)
}

func TestAnUnwritableDestinationFailsBeforeIssuing(t *testing.T) {
	svc := &fakeService{}
	err := issueServiceCredential(t.Context(), args(filepath.Join(t.TempDir(), "missing", "token")), svc, fakeAdmins{}, &bytes.Buffer{})
	require.Error(t, err)
	require.Empty(t, svc.issued, "a credential nobody can receive must not be created")
}

func TestAFailedIssueLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	svc := &fakeService{issueErr: errors.New("database unavailable")}
	require.Error(t, issueServiceCredential(t.Context(), args(filepath.Join(dir, "t")), svc, fakeAdmins{}, &bytes.Buffer{}))
	entries, _ := os.ReadDir(dir)
	require.Empty(t, entries)
}

func TestAFailureAfterIssuingRevokesTheCredential(t *testing.T) {
	dir := t.TempDir()
	svc := &fakeService{}
	// The temporary file vanishes after issuing, so the final rename fails.
	svc.onIssue = func() {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	err := issueServiceCredential(t.Context(), args(filepath.Join(dir, "t")), svc, fakeAdmins{}, &bytes.Buffer{})
	require.ErrorContains(t, err, "the credential was revoked")
	require.Equal(t, []string{"id-scorer"}, svc.revoked, "a token nobody received must not stay valid")
	require.NoFileExists(t, filepath.Join(dir, "t"))
}

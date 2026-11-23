package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type pagedLister struct {
	pages  []credentials.ServicePage
	filter []credentials.ServiceFilter
}

func (l *pagedLister) ListServices(_ context.Context, _ identity.Principal, f credentials.ServiceFilter) (credentials.ServicePage, error) {
	l.filter = append(l.filter, f)
	return l.pages[len(l.filter)-1], nil
}

func TestStatusPrintsMetadataOnlyAcrossPages(t *testing.T) {
	exp := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	l := &pagedLister{pages: []credentials.ServicePage{
		{Credentials: []credentials.ManagedService{{ID: "a", SubjectID: "scorer", CampaignID: "c1", ExpiresAt: exp, Status: "active"}}, Next: "a"},
		{Credentials: []credentials.ManagedService{{ID: "b", SubjectID: "detector", CampaignID: "c1", ExpiresAt: exp, Status: "revoked"}}},
	}}
	var out bytes.Buffer
	require.NoError(t, serviceCredentialStatus(t.Context(), []string{"--campaign", "c1", "--admin", "ops"}, l, fakeAdmins{}, &out))
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 2)
	require.Contains(t, lines[0], `"subject":"scorer"`)
	require.Contains(t, lines[1], `"status":"revoked"`)
	require.Equal(t, "a", l.filter[1].After, "the second page continues after the first")
	require.Equal(t, "c1", l.filter[0].CampaignID)
	require.NotContains(t, out.String(), "token")
}

func TestStatusRequiresAnApprovedAdministratorAndFlags(t *testing.T) {
	l := &pagedLister{}
	require.Error(t, serviceCredentialStatus(t.Context(), []string{"--campaign", "c1"}, l, fakeAdmins{}, &bytes.Buffer{}))
	err := serviceCredentialStatus(t.Context(), []string{"--campaign", "c1", "--admin", "x"}, l, fakeAdmins{err: identity.ErrForbidden}, &bytes.Buffer{})
	require.ErrorContains(t, err, "approved administrator")
	require.Empty(t, l.filter)
}

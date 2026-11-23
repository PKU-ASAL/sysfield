package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

// credentialService is the part of the credential use case this command needs.
type credentialService interface {
	IssueProfile(ctx context.Context, issuer identity.Principal, campaignID, profile string, days int) (credentials.Token, string, error)
	Authenticate(ctx context.Context, raw string) (identity.Principal, error)
	Revoke(ctx context.Context, p identity.Principal, id string) error
}

type adminResolver interface {
	ApprovedAdmin(ctx context.Context, ref string) (identity.Principal, error)
}

func runIssueServiceCredential(args []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	store := postgres.NewSecurityStore(pool)
	return issueServiceCredential(ctx, args, credentials.New(store), store, os.Stdout)
}

// issueServiceCredential issues one campaign-bound service credential for a
// fixed profile and writes the token to a file. The token is never printed and
// never passes through a shell argument. Running it again with the same file is
// a no-op while that file holds a valid credential for the same profile and
// campaign.
func issueServiceCredential(ctx context.Context, args []string, svc credentialService, admins adminResolver, stdout io.Writer) error {
	fs := flag.NewFlagSet("issue-service-credential", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	campaign := fs.String("campaign", "", "campaign id the credential is bound to")
	profile := fs.String("profile", "", "service profile: "+strings.Join(credentials.ProfileNames(), " or "))
	admin := fs.String("admin", "", "approved administrator (user id or e-mail) the credential is issued under")
	days := fs.Int("days", 30, "validity in days (1-30)")
	out := fs.String("out", "", "file the token is written to (mode 0640); must not already hold another token")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w; usage: issue-service-credential --campaign ID --profile {%s} --admin USER --out FILE [--days N]", err, strings.Join(credentials.ProfileNames(), "|"))
	}
	if *campaign == "" || *profile == "" || *admin == "" || *out == "" || fs.NArg() != 0 {
		return errors.New("usage: issue-service-credential --campaign ID --profile {" + strings.Join(credentials.ProfileNames(), "|") + "} --admin USER --out FILE [--days N]")
	}
	if !slices.Contains(credentials.ProfileNames(), *profile) {
		return fmt.Errorf("%w %q (want one of %v)", credentials.ErrUnknownProfile, *profile, credentials.ProfileNames())
	}

	if existing, err := os.ReadFile(*out); err == nil {
		return confirmExisting(ctx, svc, *campaign, *profile, strings.TrimSpace(string(existing)), *out, stdout)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	issuer, err := admins.ApprovedAdmin(ctx, *admin)
	if err != nil {
		return fmt.Errorf("--admin must name an approved administrator: %w", err)
	}
	// Create the destination first: a directory problem must not leave a
	// credential whose token nobody received.
	temp, err := os.OpenFile(filepath.Join(filepath.Dir(*out), "."+filepath.Base(*out)+".tmp"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	tempName := temp.Name()
	keep := false
	defer func() {
		temp.Close()
		if !keep {
			os.Remove(tempName)
		}
	}()
	if err := temp.Chmod(0o640); err != nil {
		return err
	}
	token, raw, err := svc.IssueProfile(ctx, issuer, *campaign, *profile, *days)
	if err != nil {
		return err
	}
	revoke := func(cause error) error {
		if rerr := svc.Revoke(ctx, issuer, token.ID); rerr != nil {
			return fmt.Errorf("%w; the credential %s could not be revoked and must be revoked by hand: %v", cause, token.ID, rerr)
		}
		return fmt.Errorf("%w; the credential was revoked", cause)
	}
	if _, err := io.WriteString(temp, raw+"\n"); err != nil {
		return revoke(err)
	}
	if err := temp.Sync(); err != nil {
		return revoke(err)
	}
	if err := temp.Close(); err != nil {
		return revoke(err)
	}
	if err := os.Rename(tempName, *out); err != nil {
		return revoke(err)
	}
	keep = true
	fmt.Fprintf(stdout, "issued %s credential %s for campaign %s, expires %s; token written to %s\n", *profile, token.ID, *campaign, token.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z"), *out)
	return nil
}

// confirmExisting makes a second run harmless: the file stays and nothing is
// issued, but only if it holds a credential for exactly this profile and campaign.
func confirmExisting(ctx context.Context, svc credentialService, campaign, profile, raw, out string, stdout io.Writer) error {
	p, err := svc.Authenticate(ctx, raw)
	if err != nil || p.Kind != identity.Service || p.SubjectID != profile || p.Bounds.CampaignID != campaign {
		return fmt.Errorf("%s already exists but is not a valid %s credential for campaign %s; move it away to issue a new one", out, profile, campaign)
	}
	fmt.Fprintf(stdout, "%s already holds a valid %s credential for campaign %s; nothing issued\n", out, profile, campaign)
	return nil
}

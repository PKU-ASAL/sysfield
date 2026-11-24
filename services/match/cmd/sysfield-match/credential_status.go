package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5/pgxpool"
)

type serviceLister interface {
	ListServices(ctx context.Context, p identity.Principal, f credentials.ServiceFilter) (credentials.ServicePage, error)
}

func runServiceCredentialStatus(args []string) error {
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
	return serviceCredentialStatus(ctx, args, credentials.New(store), store, os.Stdout)
}

// serviceCredentialStatus prints one campaign's service credentials as JSON lines: identity, expiry and the
// platform's own status (active, expired, revoked, issuer_disabled). Read only; it never reads or prints a
// token (the platform stores only hashes) and it is what `sysfield doctor` asks instead of guessing expiry.
func serviceCredentialStatus(ctx context.Context, args []string, svc serviceLister, admins adminResolver, stdout io.Writer) error {
	fs := flag.NewFlagSet("service-credential-status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	campaign := fs.String("campaign", "", "campaign id")
	admin := fs.String("admin", "", "approved administrator (user id or e-mail) the listing is read as")
	if err := fs.Parse(args); err != nil || *campaign == "" || *admin == "" || fs.NArg() != 0 {
		return errors.New("usage: service-credential-status --campaign ID --admin USER")
	}
	issuer, err := admins.ApprovedAdmin(ctx, *admin)
	if err != nil {
		return fmt.Errorf("--admin must name an approved administrator: %w", err)
	}
	encoder := json.NewEncoder(stdout)
	after := ""
	for {
		page, err := svc.ListServices(ctx, issuer, credentials.ServiceFilter{CampaignID: *campaign, After: after, Limit: 100})
		if err != nil {
			return err
		}
		for _, c := range page.Credentials {
			if err := encoder.Encode(map[string]any{"id": c.ID, "subject": c.SubjectID, "campaign": c.CampaignID,
				"scopes": c.Scopes, "expires_at": c.ExpiresAt, "status": c.Status}); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		after = page.Next
	}
}

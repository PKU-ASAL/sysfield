package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"github.com/jackc/pgx/v5/pgxpool"
)

// workerAdmin is what the one-shot worker commands need from the database registry.
type workerAdmin interface {
	Snapshot(context.Context) (workerregistry.Snapshot, error)
	ImportAll(context.Context, []workerregistry.Entry, string) error
	SetState(context.Context, string, workerregistry.State, string, string, int) error
	SetCapacity(context.Context, string, int, string, string) error
	Retire(ctx context.Context, name, reason, actor string, carryResidue bool) (int, error)
	Insert(context.Context, workerregistry.Entry, string) error
	NeededRevisions(context.Context) ([]postgres.Revision, error)
}

func runWorkerRegistry(args []string) error {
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
	store, err := postgres.NewWorkerStore(pool, cfg.masterKey)
	if err != nil {
		return err
	}
	return workerRegistryCommand(ctx, args, store, postgres.NewSecurityStore(pool), os.Getenv, os.Stdin, os.Stdout)
}

const workerUsage = "usage: worker-registry {import|list|revisions|add|activate NAME|cordon NAME|uncordon NAME|retire NAME|capacity NAME N} --admin USER [--reason TEXT] [--join-file FILE] [--carry-residue] [--dry-run]"

// workerRegistryCommand changes or shows the worker registry. Every change names an approved administrator and a
// reason, which are stored with the change; nothing prints a token.
func workerRegistryCommand(ctx context.Context, args []string, store workerAdmin, admins adminResolver, env func(string) string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(workerUsage)
	}
	action, rest := args[0], args[1:]
	var positional []string
	for len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		positional, rest = append(positional, rest[0]), rest[1:]
	}
	fs := flag.NewFlagSet("worker-registry", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	admin := fs.String("admin", "", "approved administrator (user id or e-mail)")
	reason := fs.String("reason", "", "why (stored with the change)")
	joinFile := fs.String("join-file", "", "worker join record (add)")
	dryRun := fs.Bool("dry-run", false, "show what an import would register without writing (import)")
	carry := fs.Bool("carry-residue", false, "retire over generations whose residue was acknowledged (retire)")
	if err := fs.Parse(rest); err != nil || fs.NArg() != 0 || *admin == "" {
		return errors.New(workerUsage)
	}
	who, err := admins.ApprovedAdmin(ctx, *admin)
	if err != nil {
		return fmt.Errorf("--admin must name an approved administrator: %w", err)
	}
	actor := "admin:" + who.SubjectID
	needReason := func() (string, error) {
		if strings.TrimSpace(*reason) == "" {
			return "", errors.New("--reason is required: it is stored with the change")
		}
		return strings.TrimSpace(*reason), nil
	}
	switch action {
	case "list":
		return listWorkers(ctx, store, out)
	case "revisions":
		return listRevisions(ctx, store, out)
	case "add":
		if *joinFile == "" {
			return errors.New("--join-file is required")
		}
		var data []byte
		var err error
		if *joinFile == "-" {
			// The control-plane CLI sends the record on standard input so no file permission has to match the
			// user this image runs as, and the tokens stay off the command line.
			data, err = io.ReadAll(io.LimitReader(in, 1<<20))
		} else {
			data, err = os.ReadFile(*joinFile)
		}
		if err != nil {
			return fmt.Errorf("read join record: %w", err)
		}
		entry, err := workerregistry.FromJoin(data)
		if err != nil {
			return err
		}
		if err := store.Insert(ctx, entry, actor); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s registered as pending: it receives no environments and is not read from until its scenario revisions are in place and it is activated\n", entry.Name)
		return nil
	case "activate":
		if len(positional) != 1 {
			return errors.New(workerUsage)
		}
		why, err := needReason()
		if err != nil {
			return err
		}
		if err := store.SetState(ctx, positional[0], workerregistry.Active, why, actor, 0); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s is now active; running api and gateway start using it within seconds (a worker that does not answer as a runtime is refused and the old set keeps running)\n", positional[0])
		return nil
	case "import":
		entries, err := workerregistry.FromEnvironment(env("SYSFIELD_SYSBOX_WORKERS_JSON"), env("SYSFIELD_GATEWAYS_JSON"), env("SYSFIELD_OBSERVATION_WORKERS_JSON"), env("SYSFIELD_SUBNET_INVENTORY_URLS"))
		if err != nil {
			return err
		}
		withObservation := 0
		for _, e := range entries {
			if e.ObservationURL != "" {
				withObservation++
			}
		}
		if *dryRun {
			// What this container sees, for the operator to compare with what they meant to import.
			fmt.Fprintf(out, "dry run: %d workers, %d with an observation link; nothing written\n", len(entries), withObservation)
			return nil
		}
		if err := store.ImportAll(ctx, entries, actor); err != nil {
			return err
		}
		fmt.Fprintf(out, "imported %d workers into the database registry; recreate api and gateway once so they follow it, then remove the four SYSFIELD_*_WORKERS/URLS variables\n", len(entries))
		return nil
	case "cordon", "uncordon":
		if len(positional) != 1 {
			return errors.New(workerUsage)
		}
		why, err := needReason()
		if err != nil {
			return err
		}
		to := workerregistry.Cordoned
		if action == "uncordon" {
			to = workerregistry.Active
		}
		if err := store.SetState(ctx, positional[0], to, why, actor, 0); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s is now %s; running api and gateway pick this up within seconds\n", positional[0], to)
		return nil
	case "retire":
		if len(positional) != 1 {
			return errors.New(workerUsage)
		}
		why, err := needReason()
		if err != nil {
			return err
		}
		carried, err := store.Retire(ctx, positional[0], why, actor, *carry)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s is retired for good: its name is never registered again and its history stays", positional[0])
		if carried > 0 {
			fmt.Fprintf(out, "; %d acknowledged generations were carried and stay unresolved until that worker produces its own evidence", carried)
		}
		fmt.Fprintln(out)
		return nil
	case "capacity":
		if len(positional) != 2 {
			return errors.New(workerUsage)
		}
		n, convErr := strconv.Atoi(positional[1])
		if convErr != nil || n < 0 {
			return errors.New("capacity must be a non-negative integer (0 leaves admission to the worker)")
		}
		why, err := needReason()
		if err != nil {
			return err
		}
		if err := store.SetCapacity(ctx, positional[0], n, why, actor); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s capacity is now %d\n", positional[0], n)
		return nil
	}
	return errors.New(workerUsage)
}

func listWorkers(ctx context.Context, store workerAdmin, out io.Writer) error {
	snap, err := store.Snapshot(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "epoch %d, %d workers\n", snap.Epoch, len(snap.Entries))
	for _, e := range snap.Entries {
		fmt.Fprintf(out, "%s\t%s\tcapacity=%d\tsysbox=%s\tobservation=%t\tsla=%t\tversion=%d\t%s\n", e.Name, e.State, e.Capacity, e.RuntimeURL, e.ObservationURL != "", e.BlackboxURL != "", e.Version, e.Reason)
	}
	return nil
}

// listRevisions prints, one JSON object per line, the revisions a new worker must hold before it is activated.
func listRevisions(ctx context.Context, store workerAdmin, out io.Writer) error {
	revisions, err := store.NeededRevisions(ctx)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	for _, r := range revisions {
		if err := encoder.Encode(map[string]string{"revision_id": r.ID, "runtime_revision": r.RuntimeRef}); err != nil {
			return err
		}
	}
	return nil
}

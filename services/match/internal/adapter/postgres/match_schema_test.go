package postgres_test

import "testing"

func TestMatchSchemaHasOneAggregateAndEnvironmentMembership(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()

	for _, table := range []string{"matches", "match_environments", "match_seats", "match_observers"} {
		var exists bool
		if err := pool.QueryRow(t.Context(), `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("required Match table %s is missing", table)
		}
	}
	var obsolete int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns WHERE table_schema='public' AND table_name='matches' AND column_name IN ('assignment_id','finalized')`).Scan(&obsolete); err != nil {
		t.Fatal(err)
	}
	if obsolete != 0 {
		t.Fatal("Match must not contain per-environment identity or finalization state")
	}
}

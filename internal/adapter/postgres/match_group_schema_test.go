package postgres_test

import "testing"

func TestMatchGroupSchemaIsPresent(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()

	for _, table := range []string{"match_groups", "match_group_environments"} {
		var exists bool
		if err := pool.QueryRow(t.Context(), `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("required match group table %s is missing", table)
		}
	}
}

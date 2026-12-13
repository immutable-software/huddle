package db

import (
	"context"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"

	sqlc "github.com/andrewmyhre/huddle/db/sqlc"
)

// IMM-3318: the private provider allowlist columns on install_settings
// (migration 000134). A NULL list was never set; an empty one was set to
// nothing. The seed fills only NULL lists. Runs only where
// HUDDLE_TEST_DATABASE_URL is set.
func TestProviderPrivateCIDRsSetGetAndSeed(t *testing.T) {
	pool := seededPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)

	if _, err := q.GetProviderPrivateCIDRs(ctx); err != nil && err != pgx.ErrNoRows {
		t.Fatal(err)
	}
	// Seed: fills what was never set, in one list.
	if n, err := q.SeedProviderPrivateCIDRs(ctx, sqlc.SeedProviderPrivateCIDRsParams{InstallCidrs: []string{"192.168.77.11/32"}}); err != nil || n != 1 {
		t.Fatalf("first seed = %d, %v, want 1 row", n, err)
	}
	row, err := q.GetProviderPrivateCIDRs(ctx)
	if err != nil || !reflect.DeepEqual(row.InstallCidrs, []string{"192.168.77.11/32"}) || row.OrgCidrs != nil {
		t.Fatalf("after seed = %+v, %v, want install set and organization NULL", row, err)
	}
	// A second seed changes nothing in the list that is set, and fills the other.
	if n, err := q.SeedProviderPrivateCIDRs(ctx, sqlc.SeedProviderPrivateCIDRsParams{InstallCidrs: []string{"10.0.0.0/8"}, OrgCidrs: []string{"10.1.0.0/16"}}); err != nil || n != 1 {
		t.Fatalf("second seed = %d, %v", n, err)
	}
	row, _ = q.GetProviderPrivateCIDRs(ctx)
	if !reflect.DeepEqual(row.InstallCidrs, []string{"192.168.77.11/32"}) || !reflect.DeepEqual(row.OrgCidrs, []string{"10.1.0.0/16"}) {
		t.Errorf("after second seed = %+v, want the install list kept", row)
	}
	// Both set: a seed is a no-op.
	if n, err := q.SeedProviderPrivateCIDRs(ctx, sqlc.SeedProviderPrivateCIDRsParams{InstallCidrs: []string{"10.9.0.0/16"}, OrgCidrs: []string{"10.9.0.0/16"}}); err != nil || n != 0 {
		t.Errorf("seed over set lists = %d, %v, want 0 rows", n, err)
	}
	// An admin's empty list is set, not NULL: the seed leaves it.
	if err := q.SetProviderPrivateCIDRs(ctx, sqlc.SetProviderPrivateCIDRsParams{InstallCidrs: []string{}, OrgCidrs: []string{}}); err != nil {
		t.Fatal(err)
	}
	if n, err := q.SeedProviderPrivateCIDRs(ctx, sqlc.SeedProviderPrivateCIDRsParams{InstallCidrs: []string{"10.9.0.0/16"}, OrgCidrs: []string{"10.9.0.0/16"}}); err != nil || n != 0 {
		t.Errorf("seed over empty lists = %d, %v, want 0 rows", n, err)
	}
	row, _ = q.GetProviderPrivateCIDRs(ctx)
	if row.InstallCidrs == nil || len(row.InstallCidrs) != 0 || row.OrgCidrs == nil || len(row.OrgCidrs) != 0 {
		t.Errorf("empty lists = %+v, want set and empty", row)
	}
}

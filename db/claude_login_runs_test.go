package db

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The Claude sign-in single flight (IMM-3464, migration 000146) against
// Postgres. Runs only where HUDDLE_TEST_DATABASE_URL is set (CI).
func TestClaudeLoginRunClaims(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := migratedPool(t)
	q := sqlc.New(pool)
	subID := testUUID(t, "55555555-5555-4555-8555-555555555555")
	if _, err := pool.Exec(ctx, `INSERT INTO users (subject) VALUES ('login-run-owner') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_claude_subscriptions (id, owner_user_id, status) VALUES ($1, 'login-run-owner', 'pending_login')`, subID); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}
	for _, id := range []string{"boot-a", "boot-b"} {
		if err := q.UpsertReplica(ctx, sqlc.UpsertReplicaParams{BootID: id}); err != nil {
			t.Fatal(err)
		}
	}
	claim := func(boot string) error {
		_, err := q.ClaimClaudeLoginRun(ctx, sqlc.ClaimClaudeLoginRunParams{SubscriptionID: subID, OwnerBootID: boot, Action: "login"})
		return err
	}
	if err := claim("boot-a"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if err := claim("boot-b"); err != pgx.ErrNoRows {
		t.Fatalf("claim over a live owner = %v, want no rows", err)
	}
	row, err := q.GetClaudeLoginRun(ctx, subID)
	if err != nil || row.OwnerBootID != "boot-a" {
		t.Fatalf("owner = %q, %v", row.OwnerBootID, err)
	}
	// A release by a non-owner changes nothing.
	if err := q.ReleaseClaudeLoginRun(ctx, sqlc.ReleaseClaudeLoginRunParams{SubscriptionID: subID, OwnerBootID: "boot-b"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := q.DeleteDeadClaudeLoginRun(ctx, subID); n != 0 {
		t.Fatalf("a live owner's row was cleared")
	}
	// The owner dies: its login is gone, so another replica takes it over.
	if _, err := pool.Exec(ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '31 seconds' WHERE boot_id = 'boot-a'`); err != nil {
		t.Fatal(err)
	}
	if err := claim("boot-b"); err != nil {
		t.Fatalf("claim over a dead owner: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE api_replicas SET heartbeat_at = now() - interval '31 seconds' WHERE boot_id = 'boot-b'`); err != nil {
		t.Fatal(err)
	}
	if n, err := q.DeleteDeadClaudeLoginRun(ctx, subID); err != nil || n != 1 {
		t.Fatalf("clear dead = %d, %v", n, err)
	}
}

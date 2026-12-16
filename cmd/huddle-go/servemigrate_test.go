package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestServeMigratesThroughTheLockedMigrate (IMM-3465): core's own startup
// migration takes no lock, so serve's PreRunE must run huddle's locked
// db.Migrate first, with the configured DSN, and stop if it fails. Deleting
// the call in refuseBadConfig turns this red.
func TestServeMigratesThroughTheLockedMigrate(t *testing.T) {
	cleanEnv(t)
	const dsn = "postgres://huddle@127.0.0.1:1/none"
	t.Setenv("HUDDLE_DATABASE_DSN", dsn)
	t.Setenv("HUDDLE_CREDENTIALS_KEY", "MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=")
	sentinel := errors.New("fake migrate stops serve")
	var gotDSN string
	calls := 0
	w := newWiring()
	w.migrate = func(_ context.Context, d string) error {
		calls++
		gotDSN = d
		return sentinel
	}
	root := newRootCmdFor(w)
	root.SetArgs([]string{"serve"})
	root.SilenceErrors = true
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err := root.ExecuteContext(ctx)
	if !errors.Is(err, sentinel) {
		t.Fatalf("serve = %v, want the migrate error", err)
	}
	if calls != 1 || gotDSN != dsn {
		t.Fatalf("migrate called %d times with %q, want once with %q", calls, gotDSN, dsn)
	}
	if strings.Contains(err.Error(), "ping") {
		t.Fatalf("serve connected to core's database: %v", err)
	}
}

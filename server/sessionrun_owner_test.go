package server

import (
	"context"
	"errors"
	"testing"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// TestLaunchOwnerIsNameElseEmail: the harness pod's owner annotation is the
// starter's name, else their email, and empty when the directory has neither
// or cannot be read (IMM-3733).
func TestLaunchOwnerIsNameElseEmail(t *testing.T) {
	users := map[string][]sqlc.User{
		"named":    {{Subject: "named", Name: "  Andrew Myhre ", Email: "a@example.com"}},
		"nameless": {{Subject: "nameless", Email: "b@example.com"}},
		"empty":    {{Subject: "empty"}},
	}
	c := &sessionRunner{names: func(_ context.Context, subs []string) ([]sqlc.User, error) {
		if len(subs) != 1 {
			t.Fatalf("looked up %v, want one subject", subs)
		}
		if subs[0] == "broken" {
			return nil, errors.New("db down")
		}
		return users[subs[0]], nil
	}}
	cases := map[string]string{"named": "Andrew Myhre", "nameless": "b@example.com", "empty": "", "broken": "", "missing": ""}
	for by, want := range cases {
		if got := c.launchOwner(context.Background(), by); got != want {
			t.Errorf("launchOwner(%q) = %q, want %q", by, got, want)
		}
	}
	if got := c.launchOwner(context.Background(), ""); got != "" {
		t.Errorf("no starter: owner = %q", got)
	}
	if got := (&sessionRunner{}).launchOwner(context.Background(), "named"); got != "" {
		t.Errorf("no directory: owner = %q", got)
	}
}

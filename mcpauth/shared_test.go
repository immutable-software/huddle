package mcpauth

import (
	"context"
	"errors"
	"testing"
)

// A shared client (IMM-3671) pinned to an authorization server is refused,
// with nothing stored, when discovery finds another; when it matches, the
// reference is kept on the State for the caller's Store.
func TestSharedClientIssuerPin(t *testing.T) {
	f := newFakeAS(t)
	f.dynamic = false
	f.secret = "s3cret"
	f.clients["shared-id"] = true
	rs := newFakeRS(t, f)
	c, ms := newTestClient(t)
	ctx := context.Background()
	other := &ManualClient{ClientID: "shared-id", ClientSecret: "s3cret", Shared: "g", Issuer: "https://accounts.example"}
	if _, err := c.Setup(ctx, "m", rs.mcpURL(), redirectURI, "", other); !errors.Is(err, ErrIssuerMismatch) {
		t.Fatalf("want ErrIssuerMismatch, got %v", err)
	}
	if _, err := ms.Load(ctx, "m"); !errors.Is(err, ErrNotFound) {
		t.Fatal("a refused shared client must store nothing")
	}
	pinned := &ManualClient{ClientID: "shared-id", ClientSecret: "s3cret", Shared: "g", Issuer: f.issuer() + "/"}
	if _, err := c.Setup(ctx, "m", rs.mcpURL(), redirectURI, "", pinned); err != nil {
		t.Fatal(err)
	}
	st, err := ms.Load(ctx, "m")
	if err != nil {
		t.Fatal(err)
	}
	if st.SharedClient != "g" || st.ClientID != "shared-id" || st.Dynamic {
		t.Fatalf("shared state %v", st)
	}
	mustNotContain(t, "State.String", st.String(), "s3cret")
	authURL, p, err := c.StartAuth(ctx, "m")
	if err != nil {
		t.Fatal(err)
	}
	code, state := browse(t, authURL)
	if err := c.Complete(ctx, p, state, code); err != nil {
		t.Fatal(err)
	}
	if st, _ := ms.Load(ctx, "m"); st.RefreshToken == "" || st.SharedClient != "g" {
		t.Fatal("the sign-in through a shared client stored no refresh token or lost its reference")
	}
}

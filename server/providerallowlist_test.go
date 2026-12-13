package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// IMM-3318: the private provider allowlist, an install-admin setting.

// memAllowlistStore is the install_settings columns, with the NULL-versus-empty
// distinction the one-time seed relies on (a nil slice is NULL).
type memAllowlistStore struct {
	mu       sync.Mutex
	row      bool
	install  []string
	org      []string
	getErr   error
	getCalls int
}

func (m *memAllowlistStore) GetProviderPrivateCIDRs(context.Context) (sqlc.GetProviderPrivateCIDRsRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.getCalls++
	if m.getErr != nil {
		return sqlc.GetProviderPrivateCIDRsRow{}, m.getErr
	}
	if !m.row {
		return sqlc.GetProviderPrivateCIDRsRow{}, pgx.ErrNoRows
	}
	return sqlc.GetProviderPrivateCIDRsRow{InstallCidrs: m.install, OrgCidrs: m.org}, nil
}

func (m *memAllowlistStore) SetProviderPrivateCIDRs(_ context.Context, a sqlc.SetProviderPrivateCIDRsParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.row = true
	// The query writes a non-NULL (possibly empty) array.
	m.install, m.org = append([]string{}, a.InstallCidrs...), append([]string{}, a.OrgCidrs...)
	return nil
}

func (m *memAllowlistStore) SeedProviderPrivateCIDRs(_ context.Context, a sqlc.SeedProviderPrivateCIDRsParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.row = true
	var n int64
	if m.install == nil && a.InstallCidrs != nil {
		m.install, n = a.InstallCidrs, 1
	}
	if m.org == nil && a.OrgCidrs != nil {
		m.org, n = a.OrgCidrs, 1
	}
	return n, nil
}

func TestValidateProviderPrivateCIDRs(t *testing.T) {
	t.Parallel()
	good, err := ValidateProviderPrivateCIDRs([]string{" 192.168.77.11/32 ", "10.1.2.3/16", "10.1.0.0/16", "fd12::/64", "100.64.0.0/10"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(prefixStrings(good), ","); got != "192.168.77.11/32,10.1.0.0/16,fd12::/64,100.64.0.0/10" {
		t.Errorf("normalised = %s, want masked and de-duplicated", got)
	}
	for _, bad := range []string{
		"", "nope", "192.168.77.11", "300.0.0.0/8",
		"0.0.0.0/0", "::/0", "0.0.0.0/1", "128.0.0.0/1",
		"127.0.0.1/32", "127.0.0.0/8", "::1/128",
		"169.254.169.254/32", "169.254.0.0/16", "169.254.0.0/15", "fe80::/10", "fd00:ec2::254/128",
		"0.0.0.0/8", "224.0.0.0/4", "::ffff:10.0.0.0/104",
	} {
		if _, err := ValidateProviderPrivateCIDRs([]string{"10.0.0.0/8", bad}); err == nil {
			t.Errorf("%q accepted, want refused", bad)
		}
	}
	long := make([]string, MaxProviderPrivateCIDRs+1)
	for i := range long {
		long[i] = "10.0.0.0/8"
	}
	if _, err := ValidateProviderPrivateCIDRs(long); err == nil {
		t.Error("more than the maximum accepted")
	}
	if got, err := ValidateProviderPrivateCIDRs(nil); err != nil || len(got) != 0 {
		t.Errorf("nil list = %v, %v", got, err)
	}
}

func TestProviderAllowlistAPIRoundTrip(t *testing.T) {
	t.Parallel()
	store := &memAllowlistStore{}
	a := &ProviderAllowlistAPI{allow: NewProviderAllowlist(store, nil), log: zap.NewNop()}
	ctx := context.Background()

	out, err := a.Get(ctx, nil)
	if err != nil || len(out.Body.InstallCIDRs) != 0 || len(out.Body.OrganizationCIDRs) != 0 || out.Body.InstallCIDRs == nil {
		t.Fatalf("empty = %+v, %v, want two empty non-nil lists", out, err)
	}
	in := &SetProviderPrivateCIDRsInput{}
	in.Body.InstallCIDRs = []string{"192.168.77.11/32"}
	in.Body.OrganizationCIDRs = []string{"10.1.0.5/16"}
	set, err := a.Set(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if set.Body.InstallCIDRs[0] != "192.168.77.11/32" || set.Body.OrganizationCIDRs[0] != "10.1.0.0/16" {
		t.Errorf("set = %+v", set.Body)
	}
	// Both ways: what the editor reads and what a dial uses.
	got, _ := a.Get(ctx, nil)
	if got.Body.InstallCIDRs[0] != "192.168.77.11/32" || got.Body.OrganizationCIDRs[0] != "10.1.0.0/16" {
		t.Errorf("get = %+v", got.Body)
	}
	if l := a.allow.For(ctx, true); len(l) != 1 || l[0].String() != "192.168.77.11/32" {
		t.Errorf("install list = %v", l)
	}
	if l := a.allow.For(ctx, false); len(l) != 1 || l[0].String() != "10.1.0.0/16" {
		t.Errorf("organization list = %v", l)
	}
	// A replace clears what it omits.
	if _, err := a.Set(ctx, &SetProviderPrivateCIDRsInput{}); err != nil {
		t.Fatal(err)
	}
	if l := a.allow.For(ctx, true); len(l) != 0 {
		t.Errorf("after clear = %v", l)
	}
}

func TestProviderAllowlistSetRefusesBadLists(t *testing.T) {
	t.Parallel()
	store := &memAllowlistStore{}
	a := &ProviderAllowlistAPI{allow: NewProviderAllowlist(store, nil), log: zap.NewNop()}
	for name, in := range map[string]SetProviderPrivateCIDRsInput{
		"install everything": {Body: struct {
			InstallCIDRs      []string `json:"install_cidrs,omitempty" required:"false" maxItems:"64" doc:"Omitted or empty clears the install providers' list."`
			OrganizationCIDRs []string `json:"organization_cidrs,omitempty" required:"false" maxItems:"64" doc:"Omitted or empty clears the organization providers' list."`
		}{InstallCIDRs: []string{"0.0.0.0/0"}}},
		"organization metadata": {Body: struct {
			InstallCIDRs      []string `json:"install_cidrs,omitempty" required:"false" maxItems:"64" doc:"Omitted or empty clears the install providers' list."`
			OrganizationCIDRs []string `json:"organization_cidrs,omitempty" required:"false" maxItems:"64" doc:"Omitted or empty clears the organization providers' list."`
		}{OrganizationCIDRs: []string{"169.254.169.254/32"}}},
	} {
		_, err := a.Set(context.Background(), &in)
		var se huma.StatusError
		if !errors.As(err, &se) || se.GetStatus() != http.StatusUnprocessableEntity {
			t.Errorf("%s: err = %v, want a 422", name, err)
		}
	}
	if store.row {
		t.Error("a refused list was written")
	}
}

func TestProviderAllowlistFailsClosedOnReadError(t *testing.T) {
	t.Parallel()
	store := &memAllowlistStore{row: true, install: []string{"10.0.0.0/8"}, getErr: errors.New("db down")}
	al := NewProviderAllowlist(store, nil)
	if l := al.For(context.Background(), true); len(l) != 0 {
		t.Errorf("list on a read error = %v, want none", l)
	}
}

func TestProviderAllowlistCachesBriefly(t *testing.T) {
	t.Parallel()
	store := &memAllowlistStore{row: true, install: []string{"10.0.0.0/8"}}
	al := NewProviderAllowlist(store, nil)
	now := time.Unix(1000, 0)
	al.now = func() time.Time { return now }
	ctx := context.Background()
	al.For(ctx, true)
	al.For(ctx, false)
	if store.getCalls != 1 {
		t.Errorf("reads = %d, want 1 within the TTL", store.getCalls)
	}
	now = now.Add(providerAllowlistTTL + time.Second)
	al.For(ctx, true)
	if store.getCalls != 2 {
		t.Errorf("reads = %d, want a re-read after the TTL", store.getCalls)
	}
}

// The deprecated variables seed a list that was never set, once, and are then
// ignored: an admin's edit (even to empty) is not overwritten at the next start.
func TestProviderAllowlistSeedFromEnvOnce(t *testing.T) {
	t.Parallel()
	core, logs := observer.New(zap.WarnLevel)
	store := &memAllowlistStore{}
	al := NewProviderAllowlist(store, zap.New(core))
	ctx := context.Background()
	if err := al.SeedFromEnv(ctx, "192.168.77.11/32", " 10.1.0.0/16 , "); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(store.install, ","); got != "192.168.77.11/32" {
		t.Errorf("install = %q", got)
	}
	if got := strings.Join(store.org, ","); got != "10.1.0.0/16" {
		t.Errorf("organization = %q", got)
	}
	if logs.FilterMessageSnippet("deprecated").Len() != 1 {
		t.Errorf("want one deprecation warning, got %d", logs.Len())
	}
	// The admin clears the list; the next start's env does not bring it back.
	if _, err := (&ProviderAllowlistAPI{allow: al, log: zap.NewNop()}).Set(ctx, &SetProviderPrivateCIDRsInput{}); err != nil {
		t.Fatal(err)
	}
	if err := al.SeedFromEnv(ctx, "192.168.77.11/32", "10.1.0.0/16"); err != nil {
		t.Fatal(err)
	}
	if len(store.install) != 0 || len(store.org) != 0 {
		t.Errorf("the env overwrote a set list: %v %v", store.install, store.org)
	}
	if logs.FilterMessageSnippet("deprecated").Len() != 2 {
		t.Error("the deprecation is logged at every start the variables are set")
	}
	// Nothing set, nothing logged, nothing written.
	empty := &memAllowlistStore{}
	if err := NewProviderAllowlist(empty, nil).SeedFromEnv(ctx, " ", ""); err != nil || empty.row {
		t.Errorf("empty env wrote a row or failed: %v", err)
	}
}

func TestProviderAllowlistSeedFromEnvRefusesBadValues(t *testing.T) {
	t.Parallel()
	for _, env := range [][2]string{{"0.0.0.0/0", ""}, {"", "127.0.0.0/8"}, {"nope", ""}} {
		store := &memAllowlistStore{}
		if err := NewProviderAllowlist(store, nil).SeedFromEnv(context.Background(), env[0], env[1]); err == nil {
			t.Errorf("%v seeded, want refused", env)
		}
		if store.row {
			t.Errorf("%v wrote a row", env)
		}
	}
}

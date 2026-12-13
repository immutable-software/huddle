package server

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The private provider allowlist (IMM-3318): the non-public networks a
// provider's base URL may point into, an install-admin setting in the
// database. It replaces HUDDLE_PROVIDER_PRIVATE_CIDRS (install providers) and
// HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS (an organization's). The API checks it as
// defence in depth and mints it into every egress proxy token, which the
// proxy enforces.

// MaxProviderPrivateCIDRs is the most entries one list holds.
const MaxProviderPrivateCIDRs = 64

// providerAllowlistTTL is how long a replica keeps what it read. A change
// through this replica applies at once; another replica's change waits this
// long.
const providerAllowlistTTL = 5 * time.Second

// neverAllowlisted are the ranges no allowlist entry may overlap: they are
// never a provider. A list that names a range containing any of them (0.0.0.0/0
// included) is refused.
var neverAllowlisted = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"), // link-local, 169.254.169.254 the cloud metadata address
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fd00:ec2::/32"), // the IPv6 metadata address fd00:ec2::254
	netip.MustParsePrefix("ff00::/8"),
}

// ValidateProviderPrivateCIDRs parses one list: every entry a CIDR (a bare
// address is refused), masked, repeated entries kept once, at most
// MaxProviderPrivateCIDRs. It refuses 0.0.0.0/0 and ::/0, an IPv4-mapped
// range, and any range that contains loopback, link-local, the metadata
// addresses, the unspecified address or multicast space.
func ValidateProviderPrivateCIDRs(in []string) ([]netip.Prefix, error) {
	if len(in) > MaxProviderPrivateCIDRs {
		return nil, fmt.Errorf("at most %d networks", MaxProviderPrivateCIDRs)
	}
	out := make([]netip.Prefix, 0, len(in))
	seen := map[netip.Prefix]bool{}
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		pfx, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not a CIDR", s)
		}
		pfx = pfx.Masked()
		if pfx.Bits() == 0 {
			return nil, fmt.Errorf("%q would allow every address", s)
		}
		if pfx.Addr().Is4In6() || pfx.Addr().Zone() != "" {
			return nil, fmt.Errorf("%q: write an IPv4 range as IPv4", s)
		}
		for _, bad := range neverAllowlisted {
			if pfx.Overlaps(bad) {
				return nil, fmt.Errorf("%q includes %s, which a provider can never use (loopback, link-local, metadata, unspecified and multicast space)", s, bad)
			}
		}
		if !seen[pfx] {
			seen[pfx] = true
			out = append(out, pfx)
		}
	}
	return out, nil
}

func prefixStrings(in []netip.Prefix) []string {
	out := make([]string, len(in))
	for i, p := range in {
		out[i] = p.String()
	}
	return out
}

// providerAllowlistStore is what the allowlist reads and writes through.
type providerAllowlistStore interface {
	GetProviderPrivateCIDRs(ctx context.Context) (sqlc.GetProviderPrivateCIDRsRow, error)
	SetProviderPrivateCIDRs(ctx context.Context, arg sqlc.SetProviderPrivateCIDRsParams) error
	SeedProviderPrivateCIDRs(ctx context.Context, arg sqlc.SeedProviderPrivateCIDRsParams) (int64, error)
}

// ProviderAllowlist is the private provider allowlist as the API uses it, with
// a short cache so a dial does not read the database. A read that fails
// refuses every private address (fail closed).
type ProviderAllowlist struct {
	store providerAllowlistStore
	log   *zap.Logger
	now   func() time.Time

	mu      sync.Mutex
	loaded  bool
	at      time.Time
	install []netip.Prefix
	org     []netip.Prefix
}

// NewProviderAllowlist returns the allowlist over store.
func NewProviderAllowlist(store providerAllowlistStore, log *zap.Logger) *ProviderAllowlist {
	if log == nil {
		log = zap.NewNop()
	}
	return &ProviderAllowlist{store: store, log: log, now: time.Now}
}

func (a *ProviderAllowlist) read(ctx context.Context) (install, org []netip.Prefix, err error) {
	row, err := a.store.GetProviderPrivateCIDRs(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	// A stored entry that no longer parses is dropped, never widened.
	parse := func(in []string) []netip.Prefix {
		var out []netip.Prefix
		for _, s := range in {
			if p, err := netip.ParsePrefix(s); err == nil {
				out = append(out, p.Masked())
			}
		}
		return out
	}
	return parse(row.InstallCidrs), parse(row.OrgCidrs), nil
}

// Lists is the install tier's and the organization tier's lists.
func (a *ProviderAllowlist) Lists(ctx context.Context) (install, org []netip.Prefix, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.loaded && a.now().Sub(a.at) < providerAllowlistTTL {
		return a.install, a.org, nil
	}
	install, org, err = a.read(ctx)
	if err != nil {
		a.loaded = false
		return nil, nil, err
	}
	a.install, a.org, a.at, a.loaded = install, org, a.now(), true
	return install, org, nil
}

// For is the list for a provider of the install tier or of an organization.
// It is nil when the read fails, which refuses every private address.
func (a *ProviderAllowlist) For(ctx context.Context, install bool) []netip.Prefix {
	in, org, err := a.Lists(ctx)
	if err != nil {
		a.log.Error("read the private provider allowlist failed", zap.Error(err))
		return nil
	}
	if install {
		return in
	}
	return org
}

// forDial is For for a dial hook, which has no context.
func (a *ProviderAllowlist) forDial(install bool) []netip.Prefix {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return a.For(ctx, install)
}

func (a *ProviderAllowlist) invalidate() {
	a.mu.Lock()
	a.loaded = false
	a.mu.Unlock()
}

// SeedFromEnv imports the deprecated HUDDLE_PROVIDER_PRIVATE_CIDRS and
// HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS values into a list that was never set,
// once: a list that is set (even to empty) is left alone, so an admin's edit
// is never overwritten at the next start. A non-empty value is logged as
// deprecated whether or not it was used. An invalid value seeds nothing and
// returns the error, so the install keeps its (empty) setting.
func (a *ProviderAllowlist) SeedFromEnv(ctx context.Context, installEnv, orgEnv string) error {
	installEnv, orgEnv = strings.TrimSpace(installEnv), strings.TrimSpace(orgEnv)
	if installEnv == "" && orgEnv == "" {
		return nil
	}
	split := func(raw string) []string {
		var out []string
		for _, c := range strings.Split(raw, ",") {
			if c = strings.TrimSpace(c); c != "" {
				out = append(out, c)
			}
		}
		return out
	}
	var arg sqlc.SeedProviderPrivateCIDRsParams
	if list := split(installEnv); len(list) > 0 {
		pfx, err := ValidateProviderPrivateCIDRs(list)
		if err != nil {
			return fmt.Errorf("HUDDLE_PROVIDER_PRIVATE_CIDRS: %w", err)
		}
		arg.InstallCidrs = prefixStrings(pfx)
	}
	if list := split(orgEnv); len(list) > 0 {
		pfx, err := ValidateProviderPrivateCIDRs(list)
		if err != nil {
			return fmt.Errorf("HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS: %w", err)
		}
		arg.OrgCidrs = prefixStrings(pfx)
	}
	n, err := a.store.SeedProviderPrivateCIDRs(ctx, arg)
	if err != nil {
		return fmt.Errorf("seed the private provider allowlist: %w", err)
	}
	a.invalidate()
	a.log.Warn("HUDDLE_PROVIDER_PRIVATE_CIDRS and HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS are deprecated and ignored: the private provider allowlist is an install-admin setting (Settings, Providers); remove them from the deployment",
		zap.Bool("imported", n > 0))
	return nil
}

// ProviderAllowlistAPI serves the allowlist routes.
type ProviderAllowlistAPI struct {
	allow *ProviderAllowlist
	log   *zap.Logger
}

// NewProviderAllowlistAPI returns the handlers. pool is used only when a
// handler runs, so the OpenAPI command passes nil.
func NewProviderAllowlistAPI(pool *pgxpool.Pool, log *zap.Logger) *ProviderAllowlistAPI {
	if log == nil {
		log = zap.NewNop()
	}
	log = log.With(zap.String("scope", logging.ScopeAPI))
	var store providerAllowlistStore
	if pool != nil {
		store = sqlc.New(pool)
	}
	return &ProviderAllowlistAPI{allow: NewProviderAllowlist(store, log), log: log}
}

// Allowlist is the list the provider clients read.
func (a *ProviderAllowlistAPI) Allowlist() *ProviderAllowlist { return a.allow }

// ProviderPrivateCIDRsBody is the allowlist.
type ProviderPrivateCIDRsBody struct {
	InstallCIDRs      []string `json:"install_cidrs" doc:"Private networks an install provider's base URL may point into, as CIDRs such as 192.168.77.11/32. Empty refuses every non-public address."`
	OrganizationCIDRs []string `json:"organization_cidrs" doc:"The same for an organization's providers. Empty (the default) refuses every non-public address."`
}

// ProviderPrivateCIDRsOutput is the allowlist.
type ProviderPrivateCIDRsOutput struct {
	Body ProviderPrivateCIDRsBody
}

// SetProviderPrivateCIDRsInput is the request of PUT /api/v1/admin/provider-private-cidrs.
type SetProviderPrivateCIDRsInput struct {
	Body struct {
		InstallCIDRs      []string `json:"install_cidrs,omitempty" required:"false" maxItems:"64" doc:"Omitted or empty clears the install providers' list."`
		OrganizationCIDRs []string `json:"organization_cidrs,omitempty" required:"false" maxItems:"64" doc:"Omitted or empty clears the organization providers' list."`
	}
}

func (a *ProviderAllowlistAPI) internal(ctx context.Context, what string, err error) error {
	a.log.Error(what+" failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
	return huma.Error500InternalServerError(what + " failed")
}

func allowlistOutput(install, org []netip.Prefix) *ProviderPrivateCIDRsOutput {
	return &ProviderPrivateCIDRsOutput{Body: ProviderPrivateCIDRsBody{InstallCIDRs: prefixStrings(install), OrganizationCIDRs: prefixStrings(org)}}
}

// Get is GET /api/v1/admin/provider-private-cidrs. It reads the database, not
// the cache, so the editor never shows a stale list.
func (a *ProviderAllowlistAPI) Get(ctx context.Context, _ *struct{}) (*ProviderPrivateCIDRsOutput, error) {
	install, org, err := a.allow.read(ctx)
	if err != nil {
		return nil, a.internal(ctx, "read the private provider allowlist", err)
	}
	return allowlistOutput(install, org), nil
}

// Set is PUT /api/v1/admin/provider-private-cidrs. It replaces both lists.
func (a *ProviderAllowlistAPI) Set(ctx context.Context, in *SetProviderPrivateCIDRsInput) (*ProviderPrivateCIDRsOutput, error) {
	install, err := ValidateProviderPrivateCIDRs(in.Body.InstallCIDRs)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity("install_cidrs: " + err.Error())
	}
	org, err := ValidateProviderPrivateCIDRs(in.Body.OrganizationCIDRs)
	if err != nil {
		return nil, huma.Error422UnprocessableEntity("organization_cidrs: " + err.Error())
	}
	if err := a.allow.store.SetProviderPrivateCIDRs(ctx, sqlc.SetProviderPrivateCIDRsParams{InstallCidrs: prefixStrings(install), OrgCidrs: prefixStrings(org)}); err != nil {
		return nil, a.internal(ctx, "set the private provider allowlist", err)
	}
	a.allow.invalidate()
	a.log.Info("private provider allowlist set", zap.String("request_id", RequestIDFromContext(ctx)),
		zap.Strings("install_cidrs", prefixStrings(install)), zap.Strings("organization_cidrs", prefixStrings(org)))
	return allowlistOutput(install, org), nil
}

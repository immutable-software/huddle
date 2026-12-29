package server

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/integrations"
)

// AdminIntegrationTestPath is the Test button's route (IMM-3673).
const AdminIntegrationTestPath = AdminIntegrationPath + "/test"

const installTestTimeout = 20 * time.Second

func globalTestable(i integrations.Integration) bool {
	t, ok := i.(integrations.GlobalTestable)
	return ok && t.TestsGlobal()
}

// WithAllowlist makes a Test reach a destination on the install tier's private
// allowlist (a Loki in the cluster) and nothing else private.
func (a *InstallIntegrationsAPI) WithAllowlist(al *ProviderAllowlist) *InstallIntegrationsAPI {
	if al != nil {
		a.testHC = newProviderClientVia(func() []netip.Prefix { return al.forDial(true) }, nil)
	}
	return a
}

// WithTestClient sets the client a Test uses, for a test server.
func (a *InstallIntegrationsAPI) WithTestClient(hc *http.Client) *InstallIntegrationsAPI {
	a.testHC = hc
	return a
}

// installTestHost is the Host a Test hands the integration: no sealed boxes of
// its own and no audit sink (the route audits).
type installTestHost struct{ hc *http.Client }

func (installTestHost) Open([]byte) (map[string]string, error) {
	return nil, errors.New("an install-level test opens no secrets")
}
func (installTestHost) Audit(string, string) error { return nil }
func (h installTestHost) HTTP() *http.Client       { return h.hc }

// InstallIntegrationTestOutput is the answer of the test route.
type InstallIntegrationTestOutput struct {
	Body struct {
		OK      bool   `json:"ok" doc:"True when the destination accepted the test line."`
		Message string `json:"message" doc:"One line saying what happened. Never carries a credential."`
	}
}

// Test is POST /api/v1/admin/integrations/{kind}/test: sends one line with the
// config in use and says how it went. A destination that refuses is still a 200
// with ok false, so the page can show the reason; 409 while nothing valid is
// configured.
func (a *InstallIntegrationsAPI) Test(ctx context.Context, in *InstallIntegrationInput) (*InstallIntegrationTestOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in Admin can test an integration")
	}
	integ, _, err := a.globalKind(in.Kind)
	if err != nil {
		return nil, err
	}
	if !globalTestable(integ) {
		return nil, huma.Error404NotFound("the " + quoteKind(in.Kind) + " integration has no install-level test")
	}
	cfg, ok := a.global.Config(in.Kind)
	if !ok {
		return nil, huma.Error409Conflict(quoteKind(in.Kind) + " has no valid install-level config to test; save one first")
	}
	hc := a.testHC
	if hc == nil {
		hc = newProviderClient(nil)
	}
	tctx, cancel := context.WithTimeout(ctx, installTestTimeout)
	defer cancel()
	res, err := integ.Test(tctx, installTestHost{hc: hc}, cfg)
	if err != nil {
		return nil, a.internal(ctx, "test the install integration", err)
	}
	outcome := "failed"
	if res.OK {
		outcome = "ok"
	}
	if err := a.audit(ctx, a.q, s.UserID, "test", in.Kind, "test line sent: "+outcome); err != nil {
		return nil, err
	}
	a.log.Info("install integration tested", zap.String("request_id", RequestIDFromContext(ctx)), zap.String("kind", in.Kind), zap.Bool("ok", res.OK), zap.String("by", s.UserID))
	out := &InstallIntegrationTestOutput{}
	out.Body.OK, out.Body.Message = res.OK, res.Message
	return out, nil
}

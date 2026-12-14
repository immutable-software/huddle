package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/server"
)

// TestLinearInstallRoutes: the Linear OAuth install (IMM-3368) is registered
// at its literal paths. Starting needs OrganizationIntegrations: Patch in the
// organization; the redirect URI needs only a session (the handler checks the
// one-time state and the permission itself), never Public.
func TestLinearInstallRoutes(t *testing.T) {
	router, err := newRouter(deps{sessions: sessionsOf{}, authorizer: grantsOnly{}, linearInstall: server.NewLinearInstallAPI(nil, nil, nil, nil, "", nil)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]server.RouteInfo{}
	for _, r := range router.Routes() {
		got[r.OperationID] = r
	}
	start, ok := got["start-linear-install"]
	if !ok || start.Method != http.MethodPost || start.Path != "/api/v1/orgs/{orgID}/integrations/linear/install" ||
		start.Permission != server.InOrganization(server.Permission{Resource: server.OrganizationIntegrations, Verb: server.Patch}) {
		t.Errorf("start-linear-install = %+v (registered %v)", start, ok)
	}
	cb, ok := got["linear-install-callback"]
	if !ok || cb.Method != http.MethodGet || cb.Path != "/api/v1/integrations/linear/callback" || cb.Permission != server.Authenticated {
		t.Errorf("linear-install-callback = %+v (registered %v)", cb, ok)
	}
}

// An anonymous browser at either route is refused before any handler runs.
func TestLinearInstallRoutesRefuseAnonymous(t *testing.T) {
	router, err := newRouter(deps{sessions: sessionsOf{}, authorizer: grantsOnly{}, linearInstall: server.NewLinearInstallAPI(nil, nil, nil, nil, "", nil)})
	if err != nil {
		t.Fatal(err)
	}
	h, err := router.Build(zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/integrations/linear/callback?code=x&state=y"},
		{http.MethodPost, "/api/v1/orgs/default/integrations/linear/install"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous = %d, want 401", c.method, c.path, rec.Code)
		}
	}
}

package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/server"
)

// The JSON API is served under /api/v1 (IMM-2049). These tests spell the
// paths out as literals rather than through the server constants, so a
// change to a constant cannot move a route without failing here.

// fullHandler is the handler of a router with the routes huddle-go registers:
// GET /api/v1/me, the provider routes and the project routes. Core's own
// (health, the Google redirects, logout) are its to test and are not here.
func fullHandler(t *testing.T) http.Handler {
	t.Helper()
	router, err := newRouter(deps{
		sessions:      sessionsOf{},
		authorizer:    grantsOnly{},
		providers:     server.NewProviderAPI(nil, nil, nil),
		projects:      server.NewProjectAPI(nil, nil, nil, nil),
		organizations: server.NewOrganizationAPI(nil, nil, nil, nil),
		projectTokens: server.NewProjectTokenAPI(nil, nil),
		userSettings:  server.NewUserSettingsAPI(nil, nil),
		notifications: server.NewNotificationsAPI(nil, nil, nil),
	})
	if err != nil {
		t.Fatalf("newRouter: %v", err)
	}
	h, err := router.Build(zap.NewNop())
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	return h
}

func TestAPIIsServedUnderTheVersionPrefix(t *testing.T) {
	h := fullHandler(t)
	for _, c := range []struct {
		method, path string
		want         int
	}{
		// Under the prefix: the route exists and refuses an anonymous caller.
		{http.MethodGet, "/api/v1/me", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/orgs/default/providers", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/orgs/default/providers", http.StatusUnauthorized},
		{http.MethodPatch, "/api/v1/orgs/default/providers/00000000-0000-4000-8000-000000000000", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/orgs/default/providers/00000000-0000-4000-8000-000000000000/models", http.StatusUnauthorized},
		{http.MethodDelete, "/api/v1/orgs/default/providers/00000000-0000-4000-8000-000000000000", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/projects", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/projects/00000000-0000-4000-8000-000000000000", http.StatusUnauthorized},
		{http.MethodPatch, "/api/v1/projects/00000000-0000-4000-8000-000000000000", http.StatusUnauthorized},
		{http.MethodDelete, "/api/v1/projects/00000000-0000-4000-8000-000000000000", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/projects/00000000-0000-4000-8000-000000000000/tokens", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/me/settings", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/orgs", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/orgs/default/projects", http.StatusUnauthorized},
		{http.MethodDelete, "/api/v1/orgs/default/bindings", http.StatusUnauthorized},
		{http.MethodPatch, "/api/v1/me/settings", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/me/notifications", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/me/notifications/count", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/me/notifications/read-all", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/me/notifications/00000000-0000-4000-8000-000000000000/read", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/me/notifications/00000000-0000-4000-8000-000000000000/dismiss", http.StatusUnauthorized},
		{http.MethodGet, "/api/v1/openapi.json", http.StatusOK},
		// Prefixed only once.
		{http.MethodGet, "/api/v1/api/v1/me", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.want {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, rec.Code, c.want)
		}
	}
}

// TestOpenAPISpecPathsCarryThePrefix: the generated client takes its URLs
// from the spec's paths and uses an empty base URL, so the prefix must be
// in the paths themselves, and the spec must not also name a server URL
// that a client would prepend.
func TestOpenAPISpecPathsCarryThePrefix(t *testing.T) {
	spec, err := openAPISpec()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Servers []any                     `json:"servers"`
		Paths   map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(spec, &doc); err != nil {
		t.Fatalf("spec is not JSON: %v", err)
	}
	if len(doc.Servers) != 0 {
		t.Errorf("spec servers = %v, want none (the prefix is in the paths)", doc.Servers)
	}
	want := map[string]bool{
		"/api/v1/me":       true,
		"/api/v1/projects": true, "/api/v1/projects/{projectID}": true,
		"/api/v1/auth/logout": true, "/health": true,
		"/api/v1/projects/{projectID}/conversations":                                                       true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}":                                      true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/events":                               true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/events/stream":                        true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/messages":                             true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/stop":                                 true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/resume":                               true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/restart":                              true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/release":                              true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/model":                                true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/image":                                true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/goal":                                 true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/progress":                             true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/goal/proposal/approve":                true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/goal/proposal/reject":                 true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/dismiss":                              true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/subscription-share":                   true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/cancel-turn":                          true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/agents/{agentID}/dismiss":             true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/compact":                              true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/read":                                 true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/pin":                                  true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/hide":                                 true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/archive":                              true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/messages/{n}/process-next":            true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/messages/{n}/cancel":                  true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/messages/{n}/redirect":                true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/messages/{n}/send-now":                true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/permissions/{requestID}":              true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/permissions/{requestID}/always-allow": true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/questions/{requestID}":                true,
		"/api/v1/projects/{projectID}/permission-rules":                                                    true,
		"/api/v1/projects/{projectID}/permission-mode":                                                     true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/permission-mode":                      true,
		"/api/v1/projects/{projectID}/permission-rules/{ruleID}":                                           true,
		"/api/v1/projects/{projectID}/files":                                                               true,
		"/api/v1/projects/{projectID}/files/download":                                                      true,
		"/api/v1/projects/{projectID}/files/thumb":                                                         true,
		"/api/v1/projects/{projectID}/image-proxy":                                                         true,
		"/api/v1/projects/{projectID}/providers":                                                           true,
		"/api/v1/projects/{projectID}/tokens":                                                              true,
		"/api/v1/projects/{projectID}/tokens/{tokenID}":                                                    true,
		"/api/v1/projects/{projectID}/tokens/{tokenID}/rotate":                                             true,
		"/api/v1/me/settings": true, "/api/v1/me/personal-organization": true,
		// The notifications routes (IMM-3438).
		"/api/v1/me/notifications": true, "/api/v1/me/notifications/count": true, "/api/v1/me/notifications/read-all": true,
		"/api/v1/me/notifications/{id}/read": true, "/api/v1/me/notifications/{id}/dismiss": true,
		// The personal MCP servers (IMM-2746).
		"/api/v1/me/mcp-catalogue": true,
		"/api/v1/me/mcp-servers":   true, "/api/v1/me/mcp-servers/{serverID}": true,
		"/api/v1/me/mcp-servers/{serverID}/connect": true, "/api/v1/me/mcp-servers/{serverID}/disconnect": true,
		"/api/v1/me/mcp-servers/{serverID}/oauth-client": true, "/api/v1/me/mcp-servers/{serverID}/oauth/complete": true,
		// The Claude subscription login relay (IMM-2961).
		"/api/v1/me/subscriptions/{subscriptionID}/login": true, "/api/v1/me/subscriptions/{subscriptionID}/login/code": true,
		"/api/v1/me/subscriptions/{subscriptionID}/logout": true,
		"/api/v1/orgs": true, "/api/v1/orgs/{orgID}": true,
		"/api/v1/orgs/{orgID}/projects": true, "/api/v1/orgs/{orgID}/bindings": true,
		"/api/v1/orgs/{orgID}/invitations": true, "/api/v1/orgs/{orgID}/invitations/{invitationID}": true,
		"/api/v1/orgs/{orgID}/invitations/{invitationID}/resend": true,
		"/api/v1/orgs/{orgID}/provider-default":                  true, "/api/v1/orgs/{orgID}/inherited-providers": true, "/api/v1/orgs/{orgID}/providers": true, "/api/v1/orgs/{orgID}/providers/{providerID}": true,
		"/api/v1/orgs/{orgID}/providers/{providerID}/models": true,
		"/api/v1/activity": true, "/api/v1/activity/counts": true,
		"/api/v1/requests": true,
		// The files write routes (IMM-2427).
		"/api/v1/projects/{projectID}/files/content": true, "/api/v1/projects/{projectID}/files/mkdir": true,
		"/api/v1/projects/{projectID}/files/move": true, "/api/v1/projects/{projectID}/files/entry": true,
		// The live listing stream (IMM-2563).
		"/api/v1/projects/{projectID}/files/stream": true,
		// The zip routes (IMM-2428).
		"/api/v1/projects/{projectID}/files/volumes": true, "/api/v1/projects/{projectID}/files/zip": true, "/api/v1/projects/{projectID}/files/zip/preflight": true,
		// The project secrets routes (IMM-2461).
		"/api/v1/projects/{projectID}/secrets": true, "/api/v1/projects/{projectID}/secrets/{name}": true,
		// The organization secret names a project inherits (IMM-3574).
		"/api/v1/projects/{projectID}/organization-secrets": true,
		"/api/v1/projects/{projectID}/audit-events":         true,
		// A project's remote MCP servers (IMM-2673).
		// The organization and install tiers' MCP servers (IMM-2742).
		"/api/v1/orgs/{orgID}/mcp-servers": true, "/api/v1/orgs/{orgID}/mcp-servers/{serverID}": true,
		"/api/v1/orgs/{orgID}/mcp-servers/{serverID}/connect":        true,
		"/api/v1/orgs/{orgID}/mcp-servers/{serverID}/disconnect":     true,
		"/api/v1/orgs/{orgID}/mcp-servers/{serverID}/oauth-client":   true,
		"/api/v1/orgs/{orgID}/mcp-servers/{serverID}/oauth/complete": true,
		"/api/v1/admin/mcp-servers":                                  true, "/api/v1/admin/mcp-servers/{serverID}": true,
		"/api/v1/admin/mcp-servers/{serverID}/connect":        true,
		"/api/v1/admin/mcp-servers/{serverID}/disconnect":     true,
		"/api/v1/admin/mcp-servers/{serverID}/oauth-client":   true,
		"/api/v1/admin/mcp-servers/{serverID}/oauth/complete": true,
		"/api/v1/projects/{projectID}/mcp-servers":            true, "/api/v1/projects/{projectID}/mcp-servers/{serverID}": true,
		// The Test button's routes (IMM-3636).
		"/api/v1/projects/{projectID}/mcp-servers/test": true, "/api/v1/projects/{projectID}/mcp-servers/{serverID}/test": true,
		"/api/v1/orgs/{orgID}/mcp-servers/test": true, "/api/v1/orgs/{orgID}/mcp-servers/{serverID}/test": true,
		"/api/v1/admin/mcp-servers/test": true, "/api/v1/admin/mcp-servers/{serverID}/test": true,
		"/api/v1/me/mcp-servers/test": true, "/api/v1/me/mcp-servers/{serverID}/test": true,
		"/api/v1/orgs/{orgID}/mcp-servers/{serverID}/tools": true, "/api/v1/admin/mcp-servers/{serverID}/tools": true, "/api/v1/me/mcp-servers/{serverID}/tools": true,
		// Their OAuth routes (IMM-2674).
		"/api/v1/projects/{projectID}/mcp-servers/{serverID}/override":       true,
		"/api/v1/projects/{projectID}/mcp-servers/{serverID}/tools":          true,
		"/api/v1/projects/{projectID}/mcp-servers/{serverID}/connect":        true,
		"/api/v1/projects/{projectID}/mcp-servers/{serverID}/disconnect":     true,
		"/api/v1/projects/{projectID}/mcp-servers/{serverID}/oauth-client":   true,
		"/api/v1/projects/{projectID}/mcp-servers/{serverID}/oauth/complete": true,
		"/api/v1/mcp/oauth/callback":                                         true,
		// A project's Huddle Mail opt-in (IMM-2755).
		"/api/v1/projects/{projectID}/mcp-servers/huddle-mail": true,
		// A project's choice of a built-in server's tools (IMM-3001).
		"/api/v1/projects/{projectID}/builtin-mcp-servers/{name}/tools": true,
		// Egress discovery (IMM-2462).
		"/api/v1/projects/{projectID}/egress/discovered": true,
		// The egress allow-list (IMM-2464).
		"/api/v1/projects/{projectID}/egress": true, "/api/v1/projects/{projectID}/egress/{entryID}": true,
		// A project's agent instructions (IMM-2566).
		"/api/v1/projects/{projectID}/instructions": true,
		// An organization's agent instructions (IMM-2567).
		"/api/v1/orgs/{orgID}/instructions": true,
		// An organization's API tokens (IMM-2839).
		"/api/v1/orgs/{orgID}/tokens": true, "/api/v1/orgs/{orgID}/tokens/{tokenID}": true,
		"/api/v1/orgs/{orgID}/tokens/{tokenID}/rotate": true,
		// An organization's email backend and its test send (IMM-2753).
		"/api/v1/orgs/{orgID}/email": true, "/api/v1/orgs/{orgID}/email/test": true,
		// The internet egress toggle (IMM-2486).
		"/api/v1/projects/{projectID}/egress/internet": true,
		// A project's Kubernetes API subject (IMM-2763).
		"/api/v1/projects/{projectID}/kube-access": true,
		"/api/v1/projects/{projectID}/kubernetes":  true,
		// The harness image catalog and a project's images (IMM-2482).
		"/api/v1/admin/images": true, "/api/v1/admin/images/{imageID}": true, "/api/v1/admin/images/{imageID}/update-to-latest": true,
		"/api/v1/admin/images/audit-events":   true,
		"/api/v1/projects/{projectID}/images": true, "/api/v1/projects/{projectID}/images/{imageID}": true,
		"/api/v1/projects/{projectID}/images/catalog": true, "/api/v1/projects/{projectID}/images/default": true,
		// The install-wide providers (IMM-2727).
		"/api/v1/admin/providers": true, "/api/v1/admin/providers/{providerID}": true, "/api/v1/admin/providers/{providerID}/models": true,
		// The install default provider and model (IMM-2728).
		"/api/v1/admin/provider-default": true, "/api/v1/admin/resource-ceiling": true, "/api/v1/admin/provider-private-cidrs": true,
		"/api/v1/users": true, "/api/v1/admin/organizations": true,
		"/api/v1/admin/users": true, "/api/v1/admin/users/{subject}/block": true,
		// An organization's project limit, read by its members and set by the Admin (IMM-2849).
		"/api/v1/orgs/{orgID}/project-limit": true, "/api/v1/admin/organizations/{organizationID}/project-limit": true,
		// The install token management routes (IMM-2840).
		"/api/v1/admin/tokens": true, "/api/v1/admin/tokens/{tokenID}": true,
		"/api/v1/admin/tokens/{tokenID}/rotate": true,
		// Skills at the three tiers (IMM-2877).
		"/api/v1/projects/{projectID}/skills": true, "/api/v1/projects/{projectID}/skills/{skillID}": true,
		"/api/v1/projects/{projectID}/skills/{skillID}/bundle": true,
		"/api/v1/orgs/{orgID}/skills":                          true, "/api/v1/orgs/{orgID}/skills/{skillID}": true,
		"/api/v1/orgs/{orgID}/skills/{skillID}/bundle": true,
		"/api/v1/admin/skills":                         true, "/api/v1/admin/skills/{skillID}": true,
		"/api/v1/admin/skills/{skillID}/bundle": true,
		// Named sub-agent profiles at the three tiers and a project's effective ones (IMM-2891).
		"/api/v1/projects/{projectID}/profiles": true, "/api/v1/projects/{projectID}/profiles/{profileID}": true,
		"/api/v1/orgs/{orgID}/profiles": true, "/api/v1/orgs/{orgID}/profiles/{profileID}": true,
		"/api/v1/admin/profiles": true, "/api/v1/admin/profiles/{profileID}": true,
		"/api/v1/projects/{projectID}/effective-profiles":                      true,
		"/api/v1/projects/{projectID}/effective-profiles/{profileID}/override": true,
		// Personal API tokens (IMM-2871).
		"/api/v1/me/tokens": true, "/api/v1/me/tokens/{tokenID}": true, "/api/v1/me/tokens/{tokenID}/rotate": true,
		// Participants, invitations and the caller's invitations (IMM-2606).
		"/api/v1/projects/{projectID}/conversations/{conversationID}/participants":          true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/participants/join":     true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/participants/dismiss":  true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/participants/leave":    true,
		"/api/v1/projects/{projectID}/conversations/{conversationID}/participants/{userID}": true,
		"/api/v1/listing/stream":      true,
		"/api/v1/session-invitations": true,
		// The project's members, for the Participants tab (IMM-2607).
		"/api/v1/projects/{projectID}/members": true,
		// A project's effective skills and its switch-offs (IMM-2878).
		"/api/v1/projects/{projectID}/effective-skills":                    true,
		"/api/v1/projects/{projectID}/effective-skills/{skillID}/override": true,
		"/api/v1/projects/{projectID}/effective-skills/{skillID}/bundle":   true,
		// Always-allow rules above the project and a project's switch-offs (IMM-2906).
		"/api/v1/orgs/{orgID}/permission-rules": true, "/api/v1/orgs/{orgID}/permission-rules/{ruleID}": true,
		"/api/v1/admin/permission-rules": true, "/api/v1/admin/permission-rules/{ruleID}": true,
		"/api/v1/projects/{projectID}/permission-rules/{ruleID}/override": true,
		// The default permission mode above the project (IMM-2928).
		"/api/v1/orgs/{orgID}/permission-mode": true, "/api/v1/admin/permission-mode": true,
		// The Admin's floor grants (IMM-2914).
		"/api/v1/admin/egress/floor": true, "/api/v1/admin/projects/{targetProjectID}/egress-grants": true,
		// The Admin's directory (IMM-2931).
		"/api/v1/admin/directory/organizations": true, "/api/v1/admin/directory/organizations/{targetOrganizationID}/members": true,
		"/api/v1/admin/directory/projects": true, "/api/v1/admin/directory/projects/{targetProjectID}/members": true,
		"/api/v1/admin/directory/sessions": true, "/api/v1/admin/directory/sessions/{targetSessionID}/participants": true,
		"/api/v1/admin/directory/pods": true, "/api/v1/admin/directory/pods/stream": true, // IMM-3737
		// The Admin's project picker (IMM-2930).
		"/api/v1/admin/projects": true,
		"/api/v1/admin/projects/{targetProjectID}/egress-grants/{entryID}": true,
		// The caller's own Claude subscriptions (IMM-2956).
		"/api/v1/me/subscriptions": true, "/api/v1/me/subscriptions/{subscriptionID}": true,
		// The caller's own integration connections (IMM-3002).
		"/api/v1/me/integrations": true, "/api/v1/me/integrations/{connectionID}": true,
		// The workflow step options for an organization (IMM-3107).
		"/api/v1/orgs/{orgID}/workflow-step-options": true,
		// An organization's workflows (IMM-2028).
		"/api/v1/orgs/{orgID}/workflows": true, "/api/v1/orgs/{orgID}/workflows/{workflowID}": true,
		// Export and import as YAML (IMM-3082).
		"/api/v1/orgs/{orgID}/workflows/{workflowID}/export": true, "/api/v1/orgs/{orgID}/workflows/import": true,
		// A workflow's steps (IMM-2029).
		"/api/v1/orgs/{orgID}/workflows/{workflowID}/groups": true, "/api/v1/orgs/{orgID}/workflows/{workflowID}/groups/{groupID}": true,
		"/api/v1/orgs/{orgID}/workflows/{workflowID}/links": true, "/api/v1/orgs/{orgID}/workflows/{workflowID}/links/{linkID}": true,
		"/api/v1/orgs/{orgID}/workflows/{workflowID}/steps": true, "/api/v1/orgs/{orgID}/workflows/{workflowID}/steps/{stepID}": true,
		"/api/v1/orgs/{orgID}/workflows/{workflowID}/steps/layout": true,
		// An organization's integrations (IMM-2995).
		"/api/v1/orgs/{orgID}/integrations": true, "/api/v1/orgs/{orgID}/integrations/{kind}": true,
		"/api/v1/orgs/{orgID}/integrations/kinds": true, "/api/v1/orgs/{orgID}/integrations/volumes/storage-classes": true,
		// The GitHub App install flow (IMM-2981): start, and the App's Setup URL.
		"/api/v1/orgs/{orgID}/integrations/github/install": true, "/api/v1/integrations/github/setup": true,
		// An organization's GitHub installations (IMM-3418).
		"/api/v1/orgs/{orgID}/integrations/github/installations": true, "/api/v1/orgs/{orgID}/integrations/github/installations/{installationID}": true,
		// Linking an existing installation (IMM-3417).
		"/api/v1/orgs/{orgID}/integrations/github/link": true,
		// The Linear OAuth install (IMM-3368): start, and the app's redirect URI.
		"/api/v1/orgs/{orgID}/integrations/linear/install": true,
		// The organization's Linear team links (IMM-3382).
		"/api/v1/orgs/{orgID}/integrations/linear/teams": true, "/api/v1/orgs/{orgID}/integrations/linear/projects": true, "/api/v1/integrations/linear/callback": true,
		// The install tier of an integration's config and the GitHub App manifest flow (IMM-3040).
		"/api/v1/admin/integrations": true, "/api/v1/admin/integrations/{kind}": true, "/api/v1/admin/integrations/{kind}/test": true,
		"/api/v1/admin/integrations/volumes/storage-classes": true, "/api/v1/admin/integrations/github/manifest": true, "/api/v1/admin/integrations/github/manifest/callback": true,
		// A project's integration links (IMM-2999).
		"/api/v1/projects/{projectID}/integrations": true, "/api/v1/projects/{projectID}/integrations/links/{linkID}": true,
		"/api/v1/projects/{projectID}/integrations/candidates/{kind}": true,
		"/api/v1/projects/{projectID}/integrations/config/{kind}":     true,
		"/api/v1/projects/{projectID}/integrations/volumes/classes":   true,
		// A project's and a session's storage view (IMM-3153).
		"/api/v1/projects/{projectID}/storage":                      true,
		"/api/v1/projects/{projectID}/sessions/{sessionID}/storage": true,
		// A session's shell, a WebSocket (IMM-3407).
		"/api/v1/projects/{projectID}/sessions/{sessionID}/shell": true,
		// The organization's workflow runs (IMM-3304).
		"/api/v1/workflow-runs": true,
		// A project's workflow runs (IMM-3034).
		"/api/v1/projects/{projectID}/workflows":                                        true,
		"/api/v1/projects/{projectID}/workflow-runs":                                    true,
		"/api/v1/projects/{projectID}/workflow-runs/{runID}":                            true,
		"/api/v1/projects/{projectID}/workflow-runs/{runID}/cancel":                     true,
		"/api/v1/projects/{projectID}/workflow-runs/{runID}/pin":                        true,
		"/api/v1/projects/{projectID}/workflow-runs/{runID}/hide":                       true,
		"/api/v1/projects/{projectID}/workflow-runs/{runID}/archive":                    true,
		"/api/v1/projects/{projectID}/workflow-runs/{runID}/steps/{executionID}/answer": true,
		// Leave project (IMM-2764).
		"/api/v1/projects/{projectID}/bindings/me": true,
		// The install's shared MCP sign-in apps (IMM-3671).
		"/api/v1/admin/mcp-oauth-clients": true, "/api/v1/admin/mcp-oauth-clients/{clientID}": true,
		// An organization's secrets (IMM-3572).
		"/api/v1/orgs/{orgID}/secrets": true, "/api/v1/orgs/{orgID}/secrets/{name}": true,
		// A project's labels and the labels on its sessions (IMM-3301).
		"/api/v1/projects/{projectID}/labels":                                true,
		"/api/v1/projects/{projectID}/labels/{labelID}":                      true,
		"/api/v1/projects/{projectID}/labels/{labelID}/sessions":             true,
		"/api/v1/projects/{projectID}/labels/{labelID}/sessions/{sessionID}": true,
	}
	// Every /conversations path is also served at /sessions (IMM-2661).
	for p := range maps.Clone(want) {
		if strings.Contains(p, "/conversations") {
			want[server.SessionsPathOf(p)] = true
		}
	}
	for p := range doc.Paths {
		if !want[p] {
			t.Errorf("spec has path %s, want only %v", p, want)
		}
		delete(want, p)
	}
	for p := range want {
		t.Errorf("spec is missing path %s", p)
	}
}

// TestIntegrationWebhooksAreServedUnderTheVersionPrefix (IMM-3414): GitHub and
// Linear post to /api/v1/integrations/{kind}/events. An unsigned delivery
// reaches the handler (401) under the prefix and is a 404 without it.
func TestIntegrationWebhooksAreServedUnderTheVersionPrefix(t *testing.T) {
	kinds, err := newIntegrationKinds()
	if err != nil {
		t.Fatalf("newIntegrationKinds: %v", err)
	}
	router, err := newRouter(deps{
		sessions:          sessionsOf{},
		authorizer:        grantsOnly{},
		integrationEvents: server.NewIntegrationEventsAPI(kinds, struct{ server.IntegrationEventStore }{}, nil, nil),
	})
	if err != nil {
		t.Fatalf("newRouter: %v", err)
	}
	h, err := router.Build(zap.NewNop())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, c := range []struct {
		path string
		want int
	}{
		{"/api/v1/integrations/github/events", http.StatusUnauthorized},
		{"/api/v1/integrations/linear/events", http.StatusUnauthorized},
		{"/integrations/github/events", http.StatusNotFound},
		{"/integrations/linear/events", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, c.path, strings.NewReader("{}")))
		if rec.Code != c.want {
			t.Errorf("POST %s = %d, want %d", c.path, rec.Code, c.want)
		}
	}
}

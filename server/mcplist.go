package server

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The status of a stored MCP server from actually loading its tools (IMM-3684),
// on the personal, organization and install tiers (the project tier lists
// through ProjectMCPServerAPI). A list shows "N tools", "Unreachable" or "Sign
// in again" from this instead of the stored OAuth state alone.
//
// It is the Test route's core with the stored values: stored credentials,
// Client.Probe, the same fixed-words classification. The answer is the same
// MCPTestResult (a count, up to 8 names, a reason and fixed words), so no
// secret value, url or remote text is ever returned. Each server's answer is
// cached briefly, so a list does not dial every server on every load, and a
// separate, generous per-user limit applies to the probes that do run.

const (
	mcpListTTL       = 45 * time.Second
	mcpListPerMinute = 240
	mcpListCacheMax  = 1024
)

// MCPListToolsInput is the one input of the three listing routes' server id.
type (
	ListOrganizationMCPToolsInput struct {
		OrgID    string `path:"orgID" doc:"The organization's id or slug."`
		ServerID string `path:"serverID" format:"uuid" doc:"The server's id."`
	}
	ListInstallMCPToolsInput struct {
		ServerID string `path:"serverID" format:"uuid" doc:"The server's id."`
	}
	ListPersonalMCPToolsInput struct {
		ServerID string `path:"serverID" format:"uuid" doc:"The server's id."`
	}
)

// mcpListCache keeps each server's last answer for ttl.
type mcpListCache struct {
	mu  sync.Mutex
	m   map[string]mcpListEntry
	ttl time.Duration
	now func() time.Time
}

type mcpListEntry struct {
	at  time.Time
	res MCPTestResult
}

func newMCPListCache(ttl time.Duration) *mcpListCache {
	return &mcpListCache{m: map[string]mcpListEntry{}, ttl: ttl, now: time.Now}
}

func (c *mcpListCache) get(key string) (MCPTestResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || c.now().Sub(e.at) >= c.ttl {
		return MCPTestResult{}, false
	}
	return e.res, true
}

func (c *mcpListCache) put(key string, r MCPTestResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.m) >= mcpListCacheMax {
		for k, e := range c.m {
			if now.Sub(e.at) >= c.ttl {
				delete(c.m, k)
			}
		}
		if len(c.m) >= mcpListCacheMax {
			c.m = map[string]mcpListEntry{}
		}
	}
	c.m[key] = mcpListEntry{at: now, res: r}
}

// ListOrganizationServerTools is GET /api/v1/orgs/{orgID}/mcp-servers/{serverID}/tools.
func (a *MCPTestAPI) ListOrganizationServerTools(ctx context.Context, in *ListOrganizationMCPToolsInput) (*MCPTestOutput, error) {
	realm, err := a.orgRealm(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	return a.listStored(ctx, realm, in.ServerID)
}

// ListInstallServerTools is GET /api/v1/admin/mcp-servers/{serverID}/tools.
func (a *MCPTestAPI) ListInstallServerTools(ctx context.Context, in *ListInstallMCPToolsInput) (*MCPTestOutput, error) {
	return a.listStored(ctx, installMCPRealm(), in.ServerID)
}

// ListPersonalServerTools is GET /api/v1/me/mcp-servers/{serverID}/tools.
func (a *MCPTestAPI) ListPersonalServerTools(ctx context.Context, in *ListPersonalMCPToolsInput) (*MCPTestOutput, error) {
	owner, err := personalOwner(ctx)
	if err != nil {
		return nil, err
	}
	return a.listStored(ctx, personalMCPRealm(owner), in.ServerID)
}

// listStored lists a stored server's tools with its stored values, from the
// cache while it is fresh. A server that is off is not dialled.
func (a *MCPTestAPI) listStored(ctx context.Context, realm mcpRealm, rawServer string) (*MCPTestOutput, error) {
	srv, err := parseServerID(rawServer)
	if err != nil {
		return nil, err
	}
	row, err := a.store.GetMCPServerInRealm(ctx, sqlc.GetMCPServerInRealmParams{
		ID: srv, ProjectID: realm.project, OrganizationID: realm.org, OwnerUserID: realm.ownerUser()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoSuchMCPServer()
	} else if err != nil {
		return nil, a.internal(ctx, "read MCP server", err)
	}
	if !row.ProjectMcpServer.Enabled {
		return a.result(ctx, realm, MCPTestResult{Reason: mcpTestDisabled, Message: "The server is switched off."}), nil
	}
	// The key changes with the server's own edit and its connection, so an edit
	// or a Connect is seen at once; nothing secret is in it.
	key := uuidString(row.ProjectMcpServer.ID) + "|" + row.ProjectMcpServer.UpdatedAt.Time.UTC().Format(time.RFC3339Nano)
	if row.OauthConnected {
		key += "|c"
	}
	if r, ok := a.listed.get(key); ok {
		return &MCPTestOutput{Body: r}, nil
	}
	out, err := a.runWith(ctx, realm, &row, MCPTestRequest{}, a.listLimit)
	if err != nil {
		return nil, err
	}
	a.listed.put(key, out.Body)
	return out, nil
}

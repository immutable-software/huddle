package server

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/mcpauth"
)

// The install's shared OAuth clients for MCP servers (IMM-3671). The global
// Admin registers a client once for a server url (Google's, say, for the
// Gmail MCP server), and a user's own server at that url signs in through it:
// the user signs in with their own account and never sees the client id or
// secret.
//
//   - The secret is sealed (secretbox, bound to the client's id), write-only:
//     no route returns it and nothing logs it. It is opened only by the OAuth
//     store, for a token request.
//   - A user's connection keeps only a reference to the client and that user's
//     own tokens (project_mcp_oauth.shared_client_id). The client id and
//     secret are read again at every use, so rotating the secret needs nothing
//     from any user.
//   - Changing the client id, the server url or the pinned authorization
//     server drops every connection made through the client (its tokens were
//     issued to the old client) and sets those servers needs_auth with
//     MCPDetailSharedClientChanged, the notice. Rotating only the secret or
//     the scope keeps every connection: the refresh tokens stay valid because
//     the client id is the same. Deleting the client drops them all.
//   - The issuer, when set, pins the authorization server: a sign-in whose
//     discovery finds another is refused before the secret is ever used.
//
// Only personal servers use a shared client: the project, organization and
// install tiers keep their own registration as before.

// The paths of the shared client routes. They are the global Admin's, under
// /admin like the install's MCP servers.
const (
	AdminMCPOAuthClientsPath = APIPrefix + "/admin/mcp-oauth-clients"
	AdminMCPOAuthClientPath  = AdminMCPOAuthClientsPath + "/{clientID}"
	// MeMCPCataloguePath is the catalogue every signed-in user may read
	// (IMM-3678): the shared apps as servers to add, with no client id.
	MeMCPCataloguePath = MePath + "/mcp-catalogue"
)

const (
	// mcpSharedAADVersion versions the additional data of a shared secret.
	mcpSharedAADVersion = "huddle-go/mcp-shared-client/v1:"
	// maxMCPSharedName bounds a shared client's name.
	maxMCPSharedName = 64
)

// mcpSharedClientDB is what the shared client routes and the OAuth store read
// and write. *sqlc.Queries is it.
type mcpSharedClientDB interface {
	ListMCPSharedOAuthClients(ctx context.Context) ([]sqlc.McpSharedOauthClient, error)
	GetMCPSharedOAuthClient(ctx context.Context, id pgtype.UUID) (sqlc.McpSharedOauthClient, error)
	InsertMCPSharedOAuthClient(ctx context.Context, arg sqlc.InsertMCPSharedOAuthClientParams) (sqlc.McpSharedOauthClient, error)
	UpdateMCPSharedOAuthClient(ctx context.Context, arg sqlc.UpdateMCPSharedOAuthClientParams) (sqlc.McpSharedOauthClient, error)
	LockMCPSharedOAuthClient(ctx context.Context, id pgtype.UUID) (sqlc.McpSharedOauthClient, error)
	DeleteMCPSharedOAuthClient(ctx context.Context, id pgtype.UUID) (int64, error)
	SignOutMCPSharedOAuthClientServers(ctx context.Context, arg sqlc.SignOutMCPSharedOAuthClientServersParams) (int64, error)
	DeleteMCPSharedOAuthClientConnections(ctx context.Context, sharedClientID pgtype.UUID) (int64, error)
}

var _ mcpSharedClientDB = (*sqlc.Queries)(nil)

// mcpSharedAAD binds a shared client's secret to the client.
func mcpSharedAAD(id pgtype.UUID) []byte {
	b := make([]byte, 0, len(mcpSharedAADVersion)+16+len(":client_secret"))
	b = append(b, mcpSharedAADVersion...)
	b = append(b, id.Bytes[:]...)
	return append(b, ":client_secret"...)
}

// mcpSharedClient is a shared client opened for one sign-in. It holds the
// secret: never log it or return it.
type mcpSharedClient struct {
	id, clientID, secret, issuer, scope string
}

// manual is the client as mcpauth's Setup takes it, pinned to the issuer.
func (c *mcpSharedClient) manual() *mcpauth.ManualClient {
	return &mcpauth.ManualClient{ClientID: c.clientID, ClientSecret: c.secret, Shared: c.id, Issuer: c.issuer}
}

// openShared opens a client's secret.
func openShared(box mcpSecretOpener, r sqlc.McpSharedOauthClient) (*mcpSharedClient, error) {
	c := &mcpSharedClient{id: uuidString(r.ID), clientID: r.ClientID, issuer: r.Issuer, scope: r.Scope}
	if len(r.ClientSecretCiphertext) > 0 {
		if box == nil {
			return nil, errors.New("mcpoauth: no credentials key to open the shared client secret")
		}
		p, err := box.Open(r.ClientSecretCiphertext, mcpSharedAAD(r.ID))
		if err != nil {
			return nil, errors.New("mcpoauth: the stored shared client secret does not open")
		}
		c.secret = string(p)
	}
	return c, nil
}

// mcpSecretOpener is secretbox.Box's Open.
type mcpSecretOpener interface {
	Open(ciphertext, aad []byte) ([]byte, error)
}

// sharedClientFor is the shared client for a server url, or nil when there is
// none. The url is matched as a resource (scheme, host, path without a
// trailing slash).
func (a *MCPOAuthAPI) sharedClientFor(ctx context.Context, serverURL string) (*mcpSharedClient, error) {
	if a.shared == nil {
		return nil, nil
	}
	rows, err := a.shared.ListMCPSharedOAuthClients(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if mcpSameResource(r.ServerUrl, serverURL) {
			return openShared(a.box, r)
		}
	}
	return nil, nil
}

// loadShared fills st's client from the shared client it refers to.
func (s *mcpOAuthStore) loadShared(ctx context.Context, id pgtype.UUID, st *mcpauth.State) error {
	if s.shared == nil {
		return errors.New("mcpoauth: the connection uses a shared client and none can be read")
	}
	r, err := s.shared.GetMCPSharedOAuthClient(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return mcpauth.ErrNotFound
	} else if err != nil {
		return fmt.Errorf("mcpoauth: read the shared client: %w", err)
	}
	c, err := openShared(s.box, r)
	if err != nil {
		return err
	}
	st.ClientID, st.ClientSecret, st.SharedClient, st.Dynamic = c.clientID, c.secret, c.id, false
	// The secret may have been added or removed since the connection was set up.
	switch {
	case c.secret == "":
		st.AuthMethod = "none"
	case st.AuthMethod == "" || st.AuthMethod == "none":
		st.AuthMethod = "client_secret_basic"
	}
	return nil
}

// MCPSharedClient is a shared client as the routes show it: never its secret.
type MCPSharedClient struct {
	ID              string    `json:"id" format:"uuid"`
	Name            string    `json:"name" doc:"What users see, for example Gmail."`
	ServerURL       string    `json:"server_url" doc:"The MCP server url the client serves. A user's own server at this url signs in through it."`
	Issuer          string    `json:"issuer" doc:"The authorization server the client is registered with (for Google https://accounts.google.com). Empty does not pin one."`
	ClientID        string    `json:"client_id"`
	ClientSecretSet bool      `json:"client_secret_set" doc:"Whether a secret is stored. The secret itself is never returned."`
	Scope           string    `json:"scope" doc:"The scope a sign-in asks for when the user names none, space separated. Empty uses the server's offered scopes."`
	CreatedBy       string    `json:"created_by"`
	UpdatedBy       string    `json:"updated_by"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func mcpSharedClientOut(r sqlc.McpSharedOauthClient) MCPSharedClient {
	return MCPSharedClient{ID: uuidString(r.ID), Name: r.Name, ServerURL: r.ServerUrl, Issuer: r.Issuer, ClientID: r.ClientID,
		ClientSecretSet: len(r.ClientSecretCiphertext) > 0, Scope: r.Scope, CreatedBy: r.CreatedBy, UpdatedBy: r.UpdatedBy,
		CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time}
}

// MCPCatalogueEntry is a shared sign-in app as a user sees it (IMM-3678): a
// server to add, never the app's client id, secret, issuer or scope.
type MCPCatalogueEntry struct {
	ID   string `json:"id" format:"uuid"`
	Name string `json:"name" doc:"What the user sees, for example Gmail."`
	URL  string `json:"url" doc:"The MCP server url a server added from this entry points at."`
}

// MCPCatalogueOutput is the response of GET /api/v1/me/mcp-catalogue.
type MCPCatalogueOutput struct {
	Body struct {
		Entries []MCPCatalogueEntry `json:"entries"`
	}
}

// ListMCPSharedClientsOutput is the response of GET /api/v1/admin/mcp-oauth-clients.
type ListMCPSharedClientsOutput struct {
	Body struct {
		Clients []MCPSharedClient `json:"clients"`
	}
}

// MCPSharedClientOutput is one shared client, with how many connections a
// write signed out.
type MCPSharedClientOutput struct {
	// Status is the success status Register applies (Operation.DefaultStatus).
	Status int
	Body   struct {
		Client    *MCPSharedClient `json:"client,omitempty"`
		SignedOut int64            `json:"signed_out" doc:"How many users' connections the write signed out; they must connect again."`
	}
}

// CreateMCPSharedClientInput is the request of POST /api/v1/admin/mcp-oauth-clients.
type CreateMCPSharedClientInput struct {
	Body struct {
		Name         string `json:"name" maxLength:"64"`
		ServerURL    string `json:"server_url"`
		Issuer       string `json:"issuer,omitempty"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret,omitempty" doc:"Write-only: never returned or logged. Absent for a public client."`
		Scope        string `json:"scope,omitempty"`
	}
}

// PatchMCPSharedClientInput is the request of PATCH /api/v1/admin/mcp-oauth-clients/{clientID}.
type PatchMCPSharedClientInput struct {
	ClientID string `path:"clientID" format:"uuid"`
	Body     struct {
		Name         *string `json:"name,omitempty" maxLength:"64"`
		ServerURL    *string `json:"server_url,omitempty"`
		Issuer       *string `json:"issuer,omitempty"`
		ClientID     *string `json:"client_id,omitempty"`
		ClientSecret *string `json:"client_secret,omitempty" doc:"Write-only. Absent keeps the stored secret; empty removes it."`
		Scope        *string `json:"scope,omitempty"`
	}
}

// MCPSharedClientInput names one shared client.
type MCPSharedClientInput struct {
	ClientID string `path:"clientID" format:"uuid"`
}

// mcpSharedFields is a shared client's writable fields.
type mcpSharedFields struct {
	name, serverURL, issuer, clientID, secret, scope string
}

func (a *MCPOAuthAPI) validShared(ctx context.Context, f mcpSharedFields) error {
	if f.name == "" || f.name != strings.TrimSpace(f.name) || len(f.name) > maxMCPSharedName ||
		strings.IndexFunc(f.name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return huma.Error422UnprocessableEntity("name is required: up to 64 printable characters with no surrounding space")
	}
	if err := a.sharedURL(ctx, f.serverURL); err != nil {
		return refusal(err)
	}
	if f.issuer != "" {
		u, err := url.Parse(f.issuer)
		if err != nil || (u.Scheme != "https" && !(a.allowHTTP && u.Scheme == "http")) || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(f.issuer) > maxMCPURL {
			return huma.Error422UnprocessableEntity("issuer must be an https url with no user name, query or fragment")
		}
	}
	if !validMCPClient(f.clientID, f.secret) {
		return huma.Error422UnprocessableEntity("client_id is required, up to 512 bytes with no surrounding space; client_secret is up to 2048 bytes")
	}
	if !validMCPScope(f.scope) {
		return huma.Error422UnprocessableEntity("scope may hold only space-separated printable scope tokens, up to 1024 bytes")
	}
	return nil
}

func (a *MCPOAuthAPI) sharedReady() error {
	if a == nil || a.shared == nil || a.sharedTx == nil {
		return huma.Error503ServiceUnavailable("shared MCP sign-in apps are not available on this deployment")
	}
	return nil
}

func (a *MCPOAuthAPI) sealShared(id pgtype.UUID, secret string) ([]byte, error) {
	if secret == "" {
		return nil, nil
	}
	if a.box == nil {
		return nil, huma.Error503ServiceUnavailable("this deployment has no credentials key, so a client secret cannot be stored")
	}
	ct, err := a.box.Seal([]byte(secret), mcpSharedAAD(id))
	if err != nil {
		return nil, errors.New("mcpoauth: could not seal the shared client secret")
	}
	return ct, nil
}

func errSharedConflict() error {
	return huma.Error409Conflict("another shared sign-in app already has this name or server url")
}

func errNoSuchSharedClient() error { return huma.Error404NotFound("no such shared sign-in app") }

// ListSharedClients is GET /api/v1/admin/mcp-oauth-clients.
func (a *MCPOAuthAPI) ListSharedClients(ctx context.Context, _ *struct{}) (*ListMCPSharedClientsOutput, error) {
	if err := a.sharedReady(); err != nil {
		return nil, err
	}
	rows, err := a.shared.ListMCPSharedOAuthClients(ctx)
	if err != nil {
		return nil, a.internal(ctx, "list shared MCP clients", err)
	}
	out := &ListMCPSharedClientsOutput{}
	out.Body.Clients = make([]MCPSharedClient, 0, len(rows))
	for _, r := range rows {
		out.Body.Clients = append(out.Body.Clients, mcpSharedClientOut(r))
	}
	return out, nil
}

// Catalogue is GET /api/v1/me/mcp-catalogue: the shared sign-in apps as
// servers any signed-in user can add and connect without a client of their
// own. Only id, name and url: the client id, secret, issuer and scope stay
// with the Admin. A deployment with no shared apps answers an empty list.
func (a *MCPOAuthAPI) Catalogue(ctx context.Context, _ *struct{}) (*MCPCatalogueOutput, error) {
	if _, ok := SessionFromContext(ctx); !ok {
		return nil, errMCPCaller()
	}
	out := &MCPCatalogueOutput{}
	out.Body.Entries = []MCPCatalogueEntry{}
	if a == nil || a.shared == nil {
		return out, nil
	}
	rows, err := a.shared.ListMCPSharedOAuthClients(ctx)
	if err != nil {
		return nil, a.internal(ctx, "list the MCP catalogue", err)
	}
	for _, r := range rows {
		out.Body.Entries = append(out.Body.Entries, MCPCatalogueEntry{ID: uuidString(r.ID), Name: r.Name, URL: r.ServerUrl})
	}
	sort.Slice(out.Body.Entries, func(i, j int) bool {
		return strings.ToLower(out.Body.Entries[i].Name) < strings.ToLower(out.Body.Entries[j].Name)
	})
	return out, nil
}

// CreateSharedClient is POST /api/v1/admin/mcp-oauth-clients.
func (a *MCPOAuthAPI) CreateSharedClient(ctx context.Context, in *CreateMCPSharedClientInput) (*MCPSharedClientOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, errMCPCaller()
	}
	if err := a.sharedReady(); err != nil {
		return nil, err
	}
	b := in.Body
	f := mcpSharedFields{name: b.Name, serverURL: b.ServerURL, issuer: b.Issuer, clientID: b.ClientID, secret: b.ClientSecret, scope: b.Scope}
	if err := a.validShared(ctx, f); err != nil {
		return nil, err
	}
	id, err := newUUID()
	if err != nil {
		return nil, a.internal(ctx, "mint shared MCP client id", err)
	}
	ct, err := a.sealShared(id, f.secret)
	if err != nil {
		return nil, err
	}
	r, err := a.shared.InsertMCPSharedOAuthClient(ctx, sqlc.InsertMCPSharedOAuthClientParams{
		ID: id, Name: f.name, ServerUrl: f.serverURL, Issuer: f.issuer, ClientID: f.clientID,
		ClientSecretCiphertext: ct, Scope: f.scope, CreatedBy: s.UserID})
	if isUniqueViolation(err) {
		return nil, errSharedConflict()
	} else if err != nil {
		return nil, a.internal(ctx, "store shared MCP client", err)
	}
	a.log.Info("shared MCP client registered", zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("client", uuidString(id)), zap.String("name", f.name), zap.String("by", s.UserID))
	out := &MCPSharedClientOutput{}
	c := mcpSharedClientOut(r)
	out.Body.Client = &c
	return out, nil
}

// PatchSharedClient is PATCH /api/v1/admin/mcp-oauth-clients/{clientID}.
func (a *MCPOAuthAPI) PatchSharedClient(ctx context.Context, in *PatchMCPSharedClientInput) (*MCPSharedClientOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, errMCPCaller()
	}
	if err := a.sharedReady(); err != nil {
		return nil, err
	}
	id, err := parseServerID(in.ClientID)
	if err != nil {
		return nil, errNoSuchSharedClient()
	}
	out := &MCPSharedClientOutput{}
	err = a.sharedTx(ctx, func(tx mcpSharedClientDB) error {
		cur, err := tx.LockMCPSharedOAuthClient(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoSuchSharedClient()
		} else if err != nil {
			return a.internal(ctx, "read shared MCP client", err)
		}
		b := in.Body
		f := mcpSharedFields{name: cur.Name, serverURL: cur.ServerUrl, issuer: cur.Issuer, clientID: cur.ClientID, scope: cur.Scope}
		pick := func(dst *string, v *string) {
			if v != nil {
				*dst = *v
			}
		}
		pick(&f.name, b.Name)
		pick(&f.serverURL, b.ServerURL)
		pick(&f.issuer, b.Issuer)
		pick(&f.clientID, b.ClientID)
		pick(&f.scope, b.Scope)
		pick(&f.secret, b.ClientSecret)
		if err := a.validShared(ctx, f); err != nil {
			return err
		}
		ct := cur.ClientSecretCiphertext
		if b.ClientSecret != nil {
			if ct, err = a.sealShared(id, f.secret); err != nil {
				return err
			}
		}
		r, err := tx.UpdateMCPSharedOAuthClient(ctx, sqlc.UpdateMCPSharedOAuthClientParams{
			ID: id, Name: f.name, ServerUrl: f.serverURL, Issuer: f.issuer, ClientID: f.clientID,
			ClientSecretCiphertext: ct, Scope: f.scope, UpdatedBy: s.UserID})
		if isUniqueViolation(err) {
			return errSharedConflict()
		} else if err != nil {
			return a.internal(ctx, "store shared MCP client", err)
		}
		// A new client id, server url or authorization server makes every
		// token issued through the old one useless or unsafe to send: those
		// connections go. A new secret or scope keeps them (same client id, so
		// the refresh tokens stay valid).
		if f.clientID != cur.ClientID || !mcpSameResource(f.serverURL, cur.ServerUrl) || f.issuer != cur.Issuer {
			if out.Body.SignedOut, err = a.signOutShared(ctx, tx, id); err != nil {
				return err
			}
			if _, err := tx.DeleteMCPSharedOAuthClientConnections(ctx, id); err != nil {
				return a.internal(ctx, "drop shared MCP connections", err)
			}
		}
		c := mcpSharedClientOut(r)
		out.Body.Client = &c
		return nil
	})
	if err != nil {
		return nil, err
	}
	a.log.Info("shared MCP client changed", zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("client", uuidString(id)), zap.Int64("signed_out", out.Body.SignedOut), zap.String("by", s.UserID))
	return out, nil
}

// DeleteSharedClient is DELETE /api/v1/admin/mcp-oauth-clients/{clientID}.
func (a *MCPOAuthAPI) DeleteSharedClient(ctx context.Context, in *MCPSharedClientInput) (*MCPSharedClientOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, errMCPCaller()
	}
	if err := a.sharedReady(); err != nil {
		return nil, err
	}
	id, err := parseServerID(in.ClientID)
	if err != nil {
		return nil, errNoSuchSharedClient()
	}
	out := &MCPSharedClientOutput{}
	err = a.sharedTx(ctx, func(tx mcpSharedClientDB) error {
		if _, err := tx.LockMCPSharedOAuthClient(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return errNoSuchSharedClient()
		} else if err != nil {
			return a.internal(ctx, "read shared MCP client", err)
		}
		if out.Body.SignedOut, err = a.signOutShared(ctx, tx, id); err != nil {
			return err
		}
		// The connections go with the client (ON DELETE CASCADE).
		if _, err := tx.DeleteMCPSharedOAuthClient(ctx, id); err != nil {
			return a.internal(ctx, "delete shared MCP client", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	a.log.Info("shared MCP client deleted", zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("client", uuidString(id)), zap.Int64("signed_out", out.Body.SignedOut), zap.String("by", s.UserID))
	return out, nil
}

// signOutShared sets every server connected through the client needs_auth,
// with the notice that the administrator changed its sign-in app.
func (a *MCPOAuthAPI) signOutShared(ctx context.Context, tx mcpSharedClientDB, id pgtype.UUID) (int64, error) {
	n, err := tx.SignOutMCPSharedOAuthClientServers(ctx, sqlc.SignOutMCPSharedOAuthClientServersParams{
		SharedClientID: id, StatusDetail: MCPDetailSharedClientChanged.Text()})
	if err != nil {
		return 0, a.internal(ctx, "sign out shared MCP connections", err)
	}
	return n, nil
}

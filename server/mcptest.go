package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/mcpclient"
)

// The Test button of the MCP server forms (IMM-3636): lists a server's tools
// with the form's values, without saving. One handler core serves all four
// tiers (project, organization, install, personal); each tier's routes only
// resolve the realm and authorise like create (a server being added) or patch
// (a stored one being edited).
//
// It goes through the same mcpclient.Client as a real call: the address
// checks, redirects refused, the deadlines. Typed header values are used as
// typed; a secret header sent blank uses the stored one (only while the url
// is unchanged: a secret is never sent to a new address); a project server's
// secret_name header is read from the project's secrets. Nothing is stored,
// and no answer or log line carries a header value, a token or the remote's
// own text: the result is fixed words, a count and tool names.

const (
	mcpTestTimeout   = 20 * time.Second
	mcpTestPerMinute = 12
	mcpTestToolNames = 8
)

// Why a test did not list tools (MCPTestResult.Reason).
const (
	mcpTestOK           = "ok"
	mcpTestNoTools      = "no_tools"
	mcpTestNeedsConnect = "needs_connect"
	mcpTestUnauthorized = "unauthorized"
	mcpTestForbidden    = "forbidden"
	mcpTestNotMCP       = "not_mcp"
	mcpTestTLS          = "tls"
	mcpTestTimeoutR     = "timeout"
	mcpTestUnreachable  = "unreachable"
	mcpTestAddress      = "address"
	mcpTestCredential   = "credential"
	mcpTestTooLarge     = "too_large"
	mcpTestDisabled     = "disabled"
)

// MCPTestRequest is the form's values. On the route of a stored server every
// field is optional and a missing one is the stored value; on the route of a
// new one only the url is required.
type MCPTestRequest struct {
	URL       string            `json:"url,omitempty" doc:"The endpoint to test. Required for a server not yet saved; absent: the stored url."`
	Transport string            `json:"transport,omitempty" enum:"http,sse" doc:"Absent: the stored transport (http for a new server)."`
	AuthKind  string            `json:"auth_kind,omitempty" enum:"oauth,none" doc:"Absent: the stored auth kind (oauth for a new server)."`
	Headers   *[]MCPHeaderInput `json:"headers,omitempty" maxItems:"10" doc:"The form's headers. A secret header with no value uses the stored value, only while the url is unchanged. Absent: the stored headers. Nothing is saved."`
}

// MCPTestResult is the answer; a failed test is a 200 with ok false.
type MCPTestResult struct {
	OK        bool     `json:"ok" doc:"true: the server answered as an MCP server and listed at least one tool."`
	Reason    string   `json:"reason" enum:"ok,no_tools,needs_connect,unauthorized,forbidden,not_mcp,tls,timeout,unreachable,address,credential,too_large,disabled" doc:"Why not, in a word. needs_connect: the server answers and asks for a sign-in (connect it after saving)."`
	Message   string   `json:"message" doc:"Fixed words for a person; never the remote's own text, a url or a credential."`
	ToolCount int      `json:"tool_count"`
	Tools     []string `json:"tools" nullable:"false" doc:"The first tool names, at most 8."`
}

// MCPTestOutput is the response of every test route.
type MCPTestOutput struct{ Body MCPTestResult }

// MCPTestInputs of the eight routes.
type (
	TestProjectMCPInput struct {
		ProjectID string `path:"projectID" doc:"The project's id or its slug."`
		Body      MCPTestRequest
	}
	TestProjectMCPServerInput struct {
		ProjectID string         `path:"projectID" doc:"The project's id or its slug."`
		ServerID  string         `path:"serverID" format:"uuid" doc:"The server's id."`
		Body      MCPTestRequest `required:"false"`
	}
	TestOrganizationMCPInput struct {
		OrgID string `path:"orgID" doc:"The organization's id or slug."`
		Body  MCPTestRequest
	}
	TestOrganizationMCPServerInput struct {
		OrgID    string         `path:"orgID" doc:"The organization's id or slug."`
		ServerID string         `path:"serverID" format:"uuid" doc:"The server's id."`
		Body     MCPTestRequest `required:"false"`
	}
	TestInstallMCPInput       struct{ Body MCPTestRequest }
	TestInstallMCPServerInput struct {
		ServerID string         `path:"serverID" format:"uuid" doc:"The server's id."`
		Body     MCPTestRequest `required:"false"`
	}
	TestPersonalMCPInput       struct{ Body MCPTestRequest }
	TestPersonalMCPServerInput struct {
		ServerID string         `path:"serverID" format:"uuid" doc:"The server's id."`
		Body     MCPTestRequest `required:"false"`
	}
)

// mcpTestStore is what the test reads.
type mcpTestStore interface {
	GetProject(ctx context.Context, id pgtype.UUID) (sqlc.Project, error)
	GetOrganization(ctx context.Context, id pgtype.UUID) (sqlc.Organization, error)
	GetMCPServerInRealm(ctx context.Context, arg sqlc.GetMCPServerInRealmParams) (sqlc.GetMCPServerInRealmRow, error)
	ListMCPServerHeaders(ctx context.Context, serverID pgtype.UUID) ([]sqlc.McpServerHeader, error)
}

// mcpProber lists a server's tools once (mcpclient.Client.Probe).
type mcpProber interface {
	Probe(ctx context.Context, t mcpclient.Target) (json.RawMessage, error)
}

// MCPTestAPI serves the Test routes of every tier.
type MCPTestAPI struct {
	store   mcpTestStore
	log     *zap.Logger
	prober  mcpProber
	tokens  MCPOAuthTokens
	secrets MCPSecretOpener
	box     interface {
		Open(ciphertext, aad []byte) ([]byte, error)
	}
	limit *mcpTestLimiter
	// listLimit and listed serve the status listings (IMM-3684).
	listLimit *mcpTestLimiter
	listed    *mcpListCache
}

// NewMCPTestAPI returns the handlers. pool is used only when a handler runs,
// so the OpenAPI command passes nil.
func NewMCPTestAPI(pool *pgxpool.Pool, log *zap.Logger) *MCPTestAPI {
	if log == nil {
		log = zap.NewNop()
	}
	a := &MCPTestAPI{log: log.With(zap.String("scope", logging.ScopeAPI)), limit: newMCPTestLimiter(mcpTestPerMinute, time.Minute),
		listLimit: newMCPTestLimiter(mcpListPerMinute, time.Minute), listed: newMCPListCache(mcpListTTL)}
	if pool != nil {
		a.store = sqlc.New(pool)
	}
	return a
}

// WithClient sets the MCP client (the proxy's own), the OAuth token source a
// stored connection is used through, the project secret reader and the key
// the stored secret headers are opened with; returns a.
func (a *MCPTestAPI) WithClient(c mcpProber, tokens MCPOAuthTokens, secrets MCPSecretOpener, box interface {
	Open(ciphertext, aad []byte) ([]byte, error)
}) *MCPTestAPI {
	a.prober, a.tokens, a.secrets, a.box = c, tokens, secrets, box
	return a
}

// mcpTestLimiter allows max tests per user in each window.
type mcpTestLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	max    int
	window time.Duration
	now    func() time.Time
}

func newMCPTestLimiter(max int, window time.Duration) *mcpTestLimiter {
	return &mcpTestLimiter{hits: map[string][]time.Time{}, max: max, window: window, now: time.Now}
}

func (l *mcpTestLimiter) allow(user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cut := now.Add(-l.window)
	if len(l.hits) > 1024 {
		for u, ts := range l.hits {
			if len(ts) == 0 || !ts[len(ts)-1].After(cut) {
				delete(l.hits, u)
			}
		}
	}
	ts := l.hits[user][:0]
	for _, t := range l.hits[user] {
		if t.After(cut) {
			ts = append(ts, t)
		}
	}
	if len(ts) >= l.max {
		l.hits[user] = ts
		return false
	}
	l.hits[user] = append(ts, now)
	return true
}

// ---- routes ---------------------------------------------------------------

// TestProject is POST /api/v1/projects/{projectID}/mcp-servers/test.
func (a *MCPTestAPI) TestProject(ctx context.Context, in *TestProjectMCPInput) (*MCPTestOutput, error) {
	realm, err := a.projectRealm(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	return a.run(ctx, realm, nil, in.Body)
}

// TestProjectServer is POST .../mcp-servers/{serverID}/test.
func (a *MCPTestAPI) TestProjectServer(ctx context.Context, in *TestProjectMCPServerInput) (*MCPTestOutput, error) {
	realm, err := a.projectRealm(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	return a.runStored(ctx, realm, in.ServerID, in.Body)
}

// TestOrganization is POST /api/v1/orgs/{orgID}/mcp-servers/test.
func (a *MCPTestAPI) TestOrganization(ctx context.Context, in *TestOrganizationMCPInput) (*MCPTestOutput, error) {
	realm, err := a.orgRealm(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	return a.run(ctx, realm, nil, in.Body)
}

// TestOrganizationServer is POST /api/v1/orgs/{orgID}/mcp-servers/{serverID}/test.
func (a *MCPTestAPI) TestOrganizationServer(ctx context.Context, in *TestOrganizationMCPServerInput) (*MCPTestOutput, error) {
	realm, err := a.orgRealm(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	return a.runStored(ctx, realm, in.ServerID, in.Body)
}

// TestInstall is POST /api/v1/admin/mcp-servers/test.
func (a *MCPTestAPI) TestInstall(ctx context.Context, in *TestInstallMCPInput) (*MCPTestOutput, error) {
	return a.run(ctx, installMCPRealm(), nil, in.Body)
}

// TestInstallServer is POST /api/v1/admin/mcp-servers/{serverID}/test.
func (a *MCPTestAPI) TestInstallServer(ctx context.Context, in *TestInstallMCPServerInput) (*MCPTestOutput, error) {
	return a.runStored(ctx, installMCPRealm(), in.ServerID, in.Body)
}

// TestPersonal is POST /api/v1/me/mcp-servers/test.
func (a *MCPTestAPI) TestPersonal(ctx context.Context, in *TestPersonalMCPInput) (*MCPTestOutput, error) {
	owner, err := personalOwner(ctx)
	if err != nil {
		return nil, err
	}
	return a.run(ctx, personalMCPRealm(owner), nil, in.Body)
}

// TestPersonalServer is POST /api/v1/me/mcp-servers/{serverID}/test.
func (a *MCPTestAPI) TestPersonalServer(ctx context.Context, in *TestPersonalMCPServerInput) (*MCPTestOutput, error) {
	owner, err := personalOwner(ctx)
	if err != nil {
		return nil, err
	}
	return a.runStored(ctx, personalMCPRealm(owner), in.ServerID, in.Body)
}

func (a *MCPTestAPI) internal(ctx context.Context, what string, err error) error {
	a.log.Warn(what+" failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
	return huma.Error500InternalServerError("the MCP server store failed; try again")
}

func (a *MCPTestAPI) projectRealm(ctx context.Context, raw string) (mcpRealm, error) {
	id, err := parseProjectID(raw)
	if err != nil {
		return mcpRealm{}, err
	}
	if _, err := a.store.GetProject(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return mcpRealm{}, errNoSuchProject()
	} else if err != nil {
		return mcpRealm{}, a.internal(ctx, "read project", err)
	}
	return projectMCPRealm(id), nil
}

func (a *MCPTestAPI) orgRealm(ctx context.Context, raw string) (mcpRealm, error) {
	id, err := parseUUID(raw)
	if err != nil || !id.Valid || uuidString(id) == db.InstallOrganizationID {
		return mcpRealm{}, errNoSuchOrganization()
	}
	if _, err := a.store.GetOrganization(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return mcpRealm{}, errNoSuchOrganization()
	} else if err != nil {
		return mcpRealm{}, a.internal(ctx, "read organization", err)
	}
	return organizationMCPRealm(id), nil
}

// runStored finds the realm's server srv (404 for another realm's) and tests it.
func (a *MCPTestAPI) runStored(ctx context.Context, realm mcpRealm, rawServer string, body MCPTestRequest) (*MCPTestOutput, error) {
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
	return a.run(ctx, realm, &row, body)
}

// ---- the test --------------------------------------------------------------

func (a *MCPTestAPI) run(ctx context.Context, realm mcpRealm, stored *sqlc.GetMCPServerInRealmRow, b MCPTestRequest) (*MCPTestOutput, error) {
	return a.runWith(ctx, realm, stored, b, a.limit)
}

// runWith is run under the limiter lim (the Test button's, or the status
// listing's, which is far more generous).
func (a *MCPTestAPI) runWith(ctx context.Context, realm mcpRealm, stored *sqlc.GetMCPServerInRealmRow, b MCPTestRequest, lim *mcpTestLimiter) (*MCPTestOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok || s.UserID == "" {
		return nil, errMCPCaller()
	}
	if a.prober == nil {
		return nil, huma.Error503ServiceUnavailable("testing an MCP server is not available on this server")
	}
	if !lim.allow(s.UserID) {
		return nil, huma.Error429TooManyRequests("too many tests; wait a minute and try again")
	}
	f := mcpFields{url: b.URL, transport: b.Transport, authKind: b.AuthKind, oauthCallback: MCPCallbackWeb}
	var cur sqlc.ProjectMcpServer
	if stored != nil {
		cur = stored.ProjectMcpServer
		if f.url == "" {
			f.url = cur.Url
		}
		if f.transport == "" {
			f.transport = cur.Transport
		}
		if f.authKind == "" {
			f.authKind = cur.AuthKind
		}
		f.oauthCallback = cur.OauthCallback
	}
	if f.transport == "" {
		f.transport = "http"
	}
	if f.authKind == "" {
		f.authKind = "oauth"
	}
	if err := f.validateShape(); err != nil {
		return nil, refusal(err)
	}
	if err := (mcpURLPolicy{personal: realm.tier == MCPTierPersonal}).Validate(ctx, f.url); err != nil {
		return nil, refusal(err)
	}
	// A stored secret and a stored connection belong to the stored url: at
	// another one they are never sent.
	moved := stored != nil && f.url != cur.Url
	var hrows []sqlc.McpServerHeader
	if stored != nil {
		var err error
		if hrows, err = a.store.ListMCPServerHeaders(ctx, cur.ID); err != nil {
			return nil, a.internal(ctx, "read MCP headers", err)
		}
	}
	in := mcpHeaderInputsOf(hrows)
	if b.Headers != nil {
		in = *b.Headers
	}
	if err := validateMCPHeaders(in, f.authKind, realm.tier == MCPTierProject); err != nil {
		return nil, refusal(err)
	}
	hdr, err := a.headers(ctx, realm, in, hrows, cur.ID, moved)
	if err != nil {
		if errors.Is(err, mcpclient.ErrNeedsAuth) {
			return a.result(ctx, realm, MCPTestResult{Reason: mcpTestCredential, Message: "A secret header's value could not be read: enter it, or set the secret it names."}), nil
		}
		return nil, err
	}
	var base mcpclient.Credentials
	// A stored connection is used only for the stored url and auth kind.
	if f.authKind == "oauth" && stored != nil && !moved && cur.AuthKind == "oauth" && stored.OauthConnected && a.tokens != nil {
		base = &mcpOAuthCredentials{tokens: a.tokens, serverID: uuidString(cur.ID)}
	}
	var creds mcpclient.Credentials
	if len(hdr) > 0 || base != nil {
		creds = mcpclient.CredentialsFunc(func(ctx context.Context, force bool) (http.Header, error) {
			out := hdr.Clone()
			if out == nil {
				out = http.Header{}
			}
			if base != nil {
				h, err := base.Headers(ctx, force)
				if err != nil {
					return nil, err
				}
				for k, v := range h {
					out[http.CanonicalHeaderKey(k)] = v
				}
			}
			return out, nil
		})
	}
	cctx, cancel := context.WithTimeout(ctx, mcpTestTimeout)
	defer cancel()
	raw, err := a.prober.Probe(cctx, mcpclient.Target{URL: f.url, Transport: mcpclient.Transport(f.transport), Credentials: creds})
	res := classifyMCPTest(raw, err, f.authKind, base != nil)
	return a.result(ctx, realm, res), nil
}

// result logs the outcome (a word, never the error's text, which can name an
// address or a header) and wraps it.
func (a *MCPTestAPI) result(ctx context.Context, realm mcpRealm, r MCPTestResult) *MCPTestOutput {
	if r.Tools == nil {
		r.Tools = []string{}
	}
	a.log.Info("MCP server tested", zap.String("request_id", RequestIDFromContext(ctx)), zap.String("tier", realm.tier),
		zap.String("reason", r.Reason), zap.Int("tools", r.ToolCount))
	return &MCPTestOutput{Body: r}
}

// headers resolves the form's headers to the values to send. A blank secret
// is the stored one of the same name (not once the url moved); a project
// server's secret_name is read from the project's secrets.
func (a *MCPTestAPI) headers(ctx context.Context, realm mcpRealm, in []MCPHeaderInput, cur []sqlc.McpServerHeader, server pgtype.UUID, moved bool) (http.Header, error) {
	stored := make(map[string][]byte, len(cur))
	for _, r := range cur {
		if r.ValueCiphertext != nil {
			stored[lowerASCII(r.Name)] = r.ValueCiphertext
		}
	}
	out := http.Header{}
	for _, h := range in {
		v := h.Value
		switch {
		case !h.Secret:
		case h.SecretName != "":
			if realm.tier != MCPTierProject || a.secrets == nil {
				return nil, mcpclient.ErrNeedsAuth
			}
			sv, ok, err := a.secrets.OpenSecret(ctx, realm.project, h.SecretName)
			if err != nil || !ok || sv == "" {
				return nil, mcpclient.ErrNeedsAuth
			}
			v = sv
		case v == "":
			ct, ok := stored[lowerASCII(h.Name)]
			if !ok || moved {
				return nil, refusal(errMCPHeaderNoValue(h.Name, moved && ok))
			}
			if a.box == nil {
				return nil, mcpclient.ErrNeedsAuth
			}
			plain, err := a.box.Open(ct, mcpHeaderAAD(server, h.Name))
			if err != nil {
				return nil, mcpclient.ErrNeedsAuth
			}
			v = string(plain)
		}
		if v == "" || !validMCPHeaderValue(v) {
			return nil, mcpclient.ErrNeedsAuth
		}
		out.Set(h.Name, v)
	}
	return out, nil
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// classifyMCPTest turns the listing's outcome into fixed words. stored is
// whether the stored OAuth connection was used.
func classifyMCPTest(raw json.RawMessage, err error, authKind string, stored bool) MCPTestResult {
	fail := func(reason, msg string) MCPTestResult { return MCPTestResult{Reason: reason, Message: msg} }
	var status *mcpclient.StatusError
	var dns *net.DNSError
	switch {
	case err == nil:
		tools, bad := parseMCPToolInfos(raw)
		if bad != "" {
			return fail(mcpTestNotMCP, "The server answered, but its tool list could not be read.")
		}
		if len(tools) == 0 {
			return fail(mcpTestNoTools, "Reached the server, but it lists no tools.")
		}
		r := MCPTestResult{OK: true, Reason: mcpTestOK, ToolCount: len(tools), Tools: []string{}}
		for _, t := range tools {
			if len(r.Tools) < mcpTestToolNames {
				r.Tools = append(r.Tools, cleanText(t.Name, 64))
			}
		}
		r.Message = "Reached the server, " + strconv.Itoa(len(tools)) + " " + plural(len(tools), "tool", "tools") + "."
		return r
	case errors.Is(err, mcpclient.ErrCredentialMissing), errors.Is(err, mcpclient.ErrCredentialInvalid):
		return fail(mcpTestCredential, "A header's value is not set or is not a valid header value.")
	case errors.Is(err, mcpclient.ErrCredentialBusy):
		return fail(mcpTestCredential, "The sign-in could not be renewed right now; try again.")
	case errors.Is(err, mcpclient.ErrNeedsAuth):
		switch {
		case authKind == "oauth" && !stored:
			return fail(mcpTestNeedsConnect, "The server answers and asks for a sign-in. Connect it after saving.")
		case authKind == "oauth":
			return fail(mcpTestUnauthorized, "The server refused the stored sign-in (401). Connect it again.")
		}
		return fail(mcpTestUnauthorized, "The server refused the credentials (401).")
	case errors.Is(err, mcpclient.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return fail(mcpTestTimeoutR, "The server did not answer in time.")
	case errors.Is(err, mcpclient.ErrForbiddenAddr):
		return fail(mcpTestAddress, "The address is not allowed.")
	case errors.Is(err, mcpclient.ErrTooLarge):
		return fail(mcpTestTooLarge, "The server answered with more than the size limit.")
	case tlsKind(err) != "":
		return fail(mcpTestTLS, "The TLS handshake failed: "+tlsKind(err)+".")
	case errors.As(err, &status):
		switch status.Code {
		case http.StatusForbidden:
			return fail(mcpTestForbidden, "The server refused access (403).")
		case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotAcceptable, http.StatusUnsupportedMediaType:
			return fail(mcpTestNotMCP, "The server answered "+strconv.Itoa(status.Code)+": this address is not an MCP endpoint.")
		}
		return fail(mcpTestUnreachable, "The server answered with status "+strconv.Itoa(status.Code)+".")
	case errors.Is(err, mcpclient.ErrNotMCP):
		return fail(mcpTestNotMCP, "The server answered, but not as an MCP server.")
	case errors.As(err, &dns):
		return fail(mcpTestUnreachable, "The host name could not be resolved.")
	}
	var rpc *mcpclient.RPCError
	if errors.As(err, &rpc) {
		return fail(mcpTestNotMCP, "The server answered with an MCP error (code "+strconv.Itoa(rpc.Code)+").")
	}
	return fail(mcpTestUnreachable, "The server could not be reached.")
}

// tlsKind names a TLS failure in a few words, or "" for any other error.
func tlsKind(err error) string {
	var (
		ua  x509.UnknownAuthorityError
		hn  x509.HostnameError
		inv x509.CertificateInvalidError
		rh  tls.RecordHeaderError
		cv  *tls.CertificateVerificationError
	)
	switch {
	case errors.As(err, &ua):
		return "the certificate is signed by an authority this server does not trust"
	case errors.As(err, &hn):
		return "the certificate is for a different host name"
	case errors.As(err, &inv):
		if inv.Reason == x509.Expired {
			return "the certificate has expired or is not yet valid"
		}
		return "the certificate is not valid"
	case errors.As(err, &cv):
		return "the certificate could not be verified"
	case errors.As(err, &rh):
		return "the server does not speak TLS on this port (try http)"
	}
	return ""
}

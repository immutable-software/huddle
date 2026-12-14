package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/andrewmyhre/huddle/integrations"
)

// The OAuth half of the Linear integration (IMM-3368, docs/design/linear-
// integration.md sections 1 and 6). The deployment owns one Linear OAuth app
// (global level: client_id, client_secret). An organization admin is sent to
// Linear's authorize page with actor=app and scope read; Linear sends the
// browser back with a code, which is exchanged for an access token and a
// refresh token at Linear's token endpoint, and the workspace the grant is for
// is read with one GraphQL call.
//
// The hosts are fixed: linear.app for the authorize page, api.linear.app for
// the token endpoint and GraphQL. There is no configurable base URL, so a
// stored or typed value can never point a token or a client secret at another
// host (SSRF, section 6). A test points the calls at a fake by giving the
// client an http.Client whose transport rewrites those fixed hosts; production
// code never takes a host from anywhere.
//
// Linear (checked against linear.app/developers/oauth-2-0-authentication on
// 2026-12-14): every authorization-code grant, actor=app included, gets a
// refresh token since 2026-04-01. An access token lasts 24 hours by default
// (expires_in says how long), a refresh token 30 days from issue. A refresh
// answers a new access token and a new refresh token (rotation); the old
// refresh token may be retried for 30 minutes if the answer was lost.

// The fixed Linear endpoints.
const (
	AuthorizeEndpoint = "https://linear.app/oauth/authorize"
	TokenEndpoint     = "https://api.linear.app/oauth/token"
	GraphQLEndpoint   = "https://api.linear.app/graphql"

	// Scope is the only scope Huddle asks for: read.
	Scope = "read"
	// Actor makes the grant act as the app, not as the person who approved
	// it, so it survives that person leaving (design section 1, option B).
	Actor = "app"

	// RefreshTokenLifetime is how long Linear keeps a refresh token after it
	// is issued (Linear's documented lifetime; the answer does not say).
	RefreshTokenLifetime = 30 * 24 * time.Hour

	// defaultAccessLifetime is used when an answer has no expires_in.
	defaultAccessLifetime = 24 * time.Hour
	maxResponse           = 1 << 20
	maxField              = 4096
)

// ErrRefused is Linear refusing the code or the refresh token (a bad, expired,
// revoked or already used one, an answer of 400 or 401), as opposed to Linear
// being unreachable or answering something unreadable.
var ErrRefused = errors.New("linear: the grant was refused")

// AppConfig is the deployment's Linear OAuth app. The secret is never printed.
type AppConfig struct {
	ClientID     string
	ClientSecret string
}

// String never shows the secret.
func (a AppConfig) String() string { return "linear app " + a.ClientID }

// AppFrom reads the global config. ok is false while it is not usable.
func AppFrom(cfg integrations.Config) (AppConfig, bool) {
	id, _ := cfg.Public["client_id"].(string)
	id = strings.TrimSpace(id)
	sec := cfg.Secrets["client_secret"]
	if !clientIDRe.MatchString(id) || len(sec) < 8 {
		return AppConfig{}, false
	}
	return AppConfig{ClientID: id, ClientSecret: sec}, true
}

// AuthorizeURL is Linear's authorize page for this app with the one-time
// state and the redirect URI (which must equal the one the app registered).
func (a AppConfig) AuthorizeURL(redirectURI, state string) string {
	q := url.Values{
		"client_id":     {a.ClientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"scope":         {Scope},
		"state":         {state},
		"actor":         {Actor},
		"prompt":        {"consent"},
	}
	return AuthorizeEndpoint + "?" + q.Encode()
}

// Tokens is a grant. It prints and marshals as redacted.
type Tokens struct {
	access, refresh string
	// AccessExpiresAt is when the access token stops working.
	AccessExpiresAt time.Time
	// RefreshExpiresAt is when the refresh token stops working (issue time
	// plus RefreshTokenLifetime); zero when Linear gave none.
	RefreshExpiresAt time.Time
}

// NewTokens builds a grant from stored values.
func NewTokens(access, refresh string, accessExp, refreshExp time.Time) Tokens {
	return Tokens{access: access, refresh: refresh, AccessExpiresAt: accessExp, RefreshExpiresAt: refreshExp}
}

// Access and Refresh reveal the tokens, for sealing and for the Authorization
// header only.
func (t Tokens) Access() string  { return t.access }
func (t Tokens) Refresh() string { return t.refresh }

func (t Tokens) String() string               { return "linear tokens [redacted]" }
func (t Tokens) GoString() string             { return t.String() }
func (t Tokens) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }

// Workspace is the Linear organization a grant is for.
type Workspace struct {
	ID     string
	URLKey string
	Name   string
}

// Client calls Linear's fixed endpoints. hc must carry a timeout and should
// be the public-address client.
type Client struct {
	app  AppConfig
	http *http.Client
	now  func() time.Time
}

// NewClient returns a client for the app.
func NewClient(app AppConfig, hc *http.Client) *Client {
	return &Client{app: app, http: hc, now: time.Now}
}

// WithClock sets the clock that stamps expiry times, for tests.
func (c *Client) WithClock(now func() time.Time) *Client { c.now = now; return c }

// ExchangeCode trades the authorization code for a grant. redirectURI must be
// the one the authorize request carried.
func (c *Client) ExchangeCode(ctx context.Context, code, redirectURI string) (Tokens, error) {
	if code == "" {
		return Tokens{}, ErrRefused
	}
	return c.token(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {c.app.ClientID},
		"client_secret": {c.app.ClientSecret},
	})
}

// Refresh trades the refresh token for a new grant (Linear rotates both).
func (c *Client) Refresh(ctx context.Context, refreshToken string) (Tokens, error) {
	if refreshToken == "" {
		return Tokens{}, ErrRefused
	}
	return c.token(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {c.app.ClientID},
		"client_secret": {c.app.ClientSecret},
	})
}

func (c *Client) token(ctx context.Context, form url.Values) (Tokens, error) {
	issued := c.now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Tokens{}, errors.New("linear: bad request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	raw, status, err := c.send(req)
	if err != nil {
		return Tokens{}, err
	}
	if status == http.StatusBadRequest || status == http.StatusUnauthorized {
		return Tokens{}, ErrRefused
	}
	if status/100 != 2 {
		return Tokens{}, &APIError{Status: status}
	}
	var r struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		TokenType    string `json:"token_type"`
	}
	if json.Unmarshal(raw, &r) != nil || r.AccessToken == "" || len(r.AccessToken) > maxField || len(r.RefreshToken) > maxField {
		return Tokens{}, errors.New("linear: unreadable token answer")
	}
	if r.TokenType != "" && !strings.EqualFold(r.TokenType, "bearer") {
		return Tokens{}, errors.New("linear: unexpected token type")
	}
	life := time.Duration(r.ExpiresIn) * time.Second
	if r.ExpiresIn <= 0 || life > 365*24*time.Hour {
		life = defaultAccessLifetime
	}
	t := Tokens{access: r.AccessToken, refresh: r.RefreshToken, AccessExpiresAt: issued.Add(life)}
	if r.RefreshToken != "" {
		t.RefreshExpiresAt = issued.Add(RefreshTokenLifetime)
	}
	return t, nil
}

// Workspace reads the Linear organization the access token belongs to with one
// GraphQL query. A 401 or 403 is ErrRefused.
func (c *Client) Workspace(ctx context.Context, accessToken string) (Workspace, error) {
	body, _ := json.Marshal(map[string]string{"query": "query HuddleWorkspace { organization { id name urlKey } }"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, GraphQLEndpoint, bytes.NewReader(body))
	if err != nil {
		return Workspace{}, errors.New("linear: bad request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	raw, status, err := c.send(req)
	if err != nil {
		return Workspace{}, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return Workspace{}, ErrRefused
	}
	if status/100 != 2 {
		return Workspace{}, &APIError{Status: status}
	}
	var r struct {
		Data struct {
			Organization struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				URLKey string `json:"urlKey"`
			} `json:"organization"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return Workspace{}, errors.New("linear: unreadable workspace answer")
	}
	if len(r.Errors) > 0 {
		return Workspace{}, errors.New("linear: the workspace query failed")
	}
	o := r.Data.Organization
	w := Workspace{ID: o.ID, URLKey: o.URLKey, Name: o.Name}
	if !w.valid() {
		return Workspace{}, ErrBadWorkspace
	}
	return w, nil
}

// ErrBadWorkspace is a workspace answer whose fields are missing or not the
// shape Linear uses.
var ErrBadWorkspace = errors.New("linear: the workspace answer is not usable")

func (w Workspace) valid() bool {
	return workspaceIDRe.MatchString(w.ID) && urlKeyRe.MatchString(w.URLKey) && w.Name != "" && len(w.Name) <= 200 &&
		!strings.ContainsAny(w.Name, "\x00\r\n")
}

// APIError is an answer Linear gave with an unexpected status.
type APIError struct{ Status int }

func (e *APIError) Error() string { return "linear: unexpected status " + http.StatusText(e.Status) }

// send does one request and reads a bounded body. A transport failure says
// only that the call failed (the error would echo the URL).
func (c *Client) send(req *http.Request) ([]byte, int, error) {
	raw, status, _, err := c.sendHeaders(req)
	return raw, status, err
}

// sendHeaders is send that also answers the response headers (the rate limit
// headers, IMM-3370).
func (c *Client) sendHeaders(req *http.Request) ([]byte, int, http.Header, error) {
	if c.http == nil {
		return nil, 0, nil, errors.New("linear: no HTTP client")
	}
	req.Header.Set("User-Agent", "huddle-go")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, nil, errors.New("linear: request failed")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if len(raw) > maxResponse {
		return nil, 0, nil, errors.New("linear: response too large")
	}
	return raw, resp.StatusCode, resp.Header, nil
}

// SetGlobal gives the kind a reader of the deployment's global config (the
// live value, which the Admin may change on the Integrations page).
func (l *Linear) SetGlobal(fn func() (integrations.Config, bool)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.global = fn
}

// App is the deployment's OAuth app, when it is configured and valid.
func (l *Linear) App() (AppConfig, bool) {
	l.mu.RLock()
	fn := l.global
	l.mu.RUnlock()
	if fn == nil {
		return AppConfig{}, false
	}
	cfg, ok := fn()
	if !ok {
		return AppConfig{}, false
	}
	return AppFrom(cfg)
}

// globalReader is held by Linear; split out so the zero value works.
type globalReader struct {
	mu     sync.RWMutex
	global func() (integrations.Config, bool)
	tokens TokenSource
}

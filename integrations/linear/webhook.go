package linear

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/integrations"
)

// The Linear webhook (IMM-3372, docs/design/linear-integration.md sections 4
// and 6). It is the Linear half of the shared inbound route
// (server.IntegrationEventsAPI): the route reads at most 1 MiB, calls Verify
// with no organization, routes the verified delivery by the Linear workspace
// id (organizationId) to the organization whose server-set workspace_id
// matches, claims Linear-Delivery once, and calls Handle.
//
// One webhook and one signing secret serve every workspace: the deployment owns
// one Linear OAuth app, and the app's webhook (registered in the app's
// settings) is sent for each workspace that installs it. The secret is the
// global config's webhook_secret.

// Headers Linear sends (confirmed against linear.app/developers/webhooks).
const (
	headerSignature = "Linear-Signature" // hex HMAC-SHA256 of the raw body
	headerDelivery  = "Linear-Delivery"  // a UUID, unique per delivery
	headerEvent     = "Linear-Event"     // the entity type: Issue, Comment, ...
)

// MaxWebhookSkew is how far webhookTimestamp may be from now. Linear's docs
// ask receivers for "within a minute".
const MaxWebhookSkew = 60 * time.Second

var errBadWebhook = errors.New("linear webhook: delivery not verified")

// StoredIssue is what a webhook keeps of an Issue: workflow metadata only, no
// title, description or comments (owner decision, IMM-3362).
type StoredIssue struct {
	IssueID    string
	Identifier string
	TeamID     string
	StateID    string
	StateName  string
	StateType  string
	URL        string
	UpdatedAt  time.Time
}

// IssueStore is the issue table the webhook writes (server.LinearWebhookIssues).
type IssueStore interface {
	// UpsertIssue stores the issue for the organization. A row with a newer
	// UpdatedAt is kept: an older delivery changes nothing.
	UpsertIssue(ctx context.Context, organizationID string, iss StoredIssue) error
	// DeleteIssue removes the organization's row for Linear's issue id.
	DeleteIssue(ctx context.Context, organizationID, issueID string) error
}

type webhookSeams struct {
	mu    sync.RWMutex
	store IssueStore
	log   *zap.Logger
	now   func() time.Time
}

// WithIssueStore installs the issue table the webhook writes. Without one an
// Issue event is acknowledged and dropped.
func (l *Linear) WithIssueStore(s IssueStore) *Linear {
	l.hooks.mu.Lock()
	l.hooks.store = s
	l.hooks.mu.Unlock()
	return l
}

// WithWebhookLogger sets the logger. A log line never carries a body, the
// signature or the secret.
func (l *Linear) WithWebhookLogger(lg *zap.Logger) *Linear {
	l.hooks.mu.Lock()
	l.hooks.log = lg
	l.hooks.mu.Unlock()
	return l
}

// WithWebhookClock replaces the clock of the timestamp check (tests).
func (l *Linear) WithWebhookClock(now func() time.Time) *Linear {
	l.hooks.mu.Lock()
	l.hooks.now = now
	l.hooks.mu.Unlock()
	return l
}

func (l *Linear) seams() (IssueStore, *zap.Logger, func() time.Time) {
	l.hooks.mu.RLock()
	defer l.hooks.mu.RUnlock()
	lg, now := l.hooks.log, l.hooks.now
	if lg == nil {
		lg = zap.NewNop()
	}
	if now == nil {
		now = time.Now
	}
	return l.hooks.store, lg, now
}

// webhookSecret is the install-level signing secret, when set.
func (l *Linear) webhookSecret() string {
	l.mu.RLock()
	fn := l.global
	l.mu.RUnlock()
	if fn == nil {
		return ""
	}
	cfg, ok := fn()
	if !ok {
		return ""
	}
	return cfg.Secrets["webhook_secret"]
}

// VerifySignature reports whether header is the hex HMAC-SHA256 of body under
// secret. It looks only at the bytes of body and compares in constant time.
func VerifySignature(secret string, body []byte, header string) bool {
	if secret == "" || len(header) != 64 {
		return false
	}
	got, err := hex.DecodeString(header)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}

// Verify checks Linear-Signature over the raw body with the deployment's
// webhook secret, before anything is parsed. Only then is the body read, and
// only for webhookTimestamp (more than MaxWebhookSkew from now is refused) and
// organizationId, the Linear workspace that routes the delivery. cfg is
// ignored: the secret is the app's, not an organization's. Every refusal is the
// same error, so the route answers them alike.
func (l *Linear) Verify(r *http.Request, body []byte, _ integrations.Config) (integrations.Event, error) {
	if !VerifySignature(l.webhookSecret(), body, strings.ToLower(r.Header.Get(headerSignature))) {
		return integrations.Event{}, errBadWebhook
	}
	var p struct {
		OrganizationID   string `json:"organizationId"`
		WebhookTimestamp int64  `json:"webhookTimestamp"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return integrations.Event{}, errBadWebhook
	}
	_, _, now := l.seams()
	sent := time.UnixMilli(p.WebhookTimestamp)
	if p.WebhookTimestamp <= 0 || now().Sub(sent).Abs() > MaxWebhookSkew {
		return integrations.Event{}, errBadWebhook
	}
	if !workspaceIDRe.MatchString(p.OrganizationID) {
		return integrations.Event{}, errBadWebhook
	}
	return integrations.Event{
		Kind:       integrations.KindLinear,
		ReplayKey:  r.Header.Get(headerDelivery),
		Type:       r.Header.Get(headerEvent),
		ExternalID: p.OrganizationID,
		Payload:    body,
	}, nil
}

type issuePayload struct {
	Action string `json:"action"`
	Type   string `json:"type"`
	URL    string `json:"url"`
	Data   struct {
		ID         string `json:"id"`
		Identifier string `json:"identifier"`
		Number     int    `json:"number"`
		TeamID     string `json:"teamId"`
		StateID    string `json:"stateId"`
		UpdatedAt  string `json:"updatedAt"`
		URL        string `json:"url"`
		State      struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"state"`
		Team struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		} `json:"team"`
	} `json:"data"`
}

var (
	identifierRe = regexp.MustCompile(`^[A-Z0-9]{1,16}-[1-9][0-9]{0,8}$`)
	idRe         = regexp.MustCompile(`^[A-Za-z0-9-]{1,100}$`)
)

// Handle does a verified, routed delivery: an Issue create or update upserts
// the issue's workflow state, a remove deletes the row. Every other event type
// is acknowledged and ignored. It is idempotent (the store ignores an older
// updatedAt and a delete of a missing row is a no-op). A payload that lacks the
// fields a row needs is dropped with a log line that names no payload value.
func (l *Linear) Handle(ctx context.Context, _ integrations.Host, ev integrations.Event) error {
	store, log, _ := l.seams()
	if ev.Type != "Issue" {
		log.Debug("linear webhook: event type ignored")
		return nil
	}
	if store == nil {
		return nil
	}
	var p issuePayload
	if err := json.Unmarshal(ev.Payload, &p); err != nil || p.Type != "Issue" {
		log.Info("linear webhook: issue event not understood")
		return nil
	}
	d := p.Data
	if !idRe.MatchString(d.ID) {
		log.Info("linear webhook: issue event has no usable id")
		return nil
	}
	switch p.Action {
	case "remove":
		return store.DeleteIssue(ctx, ev.Org, d.ID)
	case "create", "update":
	default:
		log.Debug("linear webhook: issue action ignored")
		return nil
	}
	iss, ok := p.stored()
	if !ok {
		log.Info("linear webhook: issue event lacks the fields a row needs")
		return nil
	}
	return store.UpsertIssue(ctx, ev.Org, iss)
}

// stored reduces the payload to a row. The identifier is the payload's, or the
// team key and number; the URL is rebuilt from the payload's workspace key and
// the identifier, so no other text of the payload is kept.
func (p issuePayload) stored() (StoredIssue, bool) {
	d := p.Data
	teamID := d.TeamID
	if teamID == "" {
		teamID = d.Team.ID
	}
	stateID := d.StateID
	if stateID == "" {
		stateID = d.State.ID
	}
	ident := strings.ToUpper(strings.TrimSpace(d.Identifier))
	if ident == "" && d.Team.Key != "" && d.Number > 0 {
		ident = strings.ToUpper(d.Team.Key) + "-" + strconv.Itoa(d.Number)
	}
	updated, err := time.Parse(time.RFC3339Nano, d.UpdatedAt)
	if !identifierRe.MatchString(ident) || err != nil || !idRe.MatchString(teamID) || !idRe.MatchString(stateID) ||
		d.State.Name == "" || len(d.State.Name) > 200 || !knownStateType(d.State.Type) {
		return StoredIssue{}, false
	}
	link := d.URL
	if link == "" {
		link = p.URL
	}
	canon, ok := canonicalIssueURL(link, ident)
	if !ok {
		return StoredIssue{}, false
	}
	return StoredIssue{IssueID: d.ID, Identifier: ident, TeamID: teamID, StateID: stateID,
		StateName: d.State.Name, StateType: d.State.Type, URL: canon, UpdatedAt: updated}, true
}

func knownStateType(t string) bool {
	switch t {
	case "triage", "backlog", "unstarted", "started", "completed", "canceled":
		return true
	}
	return false
}

// canonicalIssueURL keeps only https://linear.app/<workspace key>/issue/<IDENT>
// of a payload URL (host linear.app, nothing else, no query or fragment).
func canonicalIssueURL(raw, ident string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "linear.app" {
		return "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 || parts[1] != "issue" || !urlKeyRe.MatchString(parts[0]) || !strings.EqualFold(parts[2], ident) {
		return "", false
	}
	return "https://linear.app/" + parts[0] + "/issue/" + ident, true
}

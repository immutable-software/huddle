// Package transcriptsink is the Transcript sink install integration (IMM-3673,
// epic IMM-3670, ADR 0004). The global Admin names one external destination
// for session transcripts from Settings, Integrations: a Loki push API or an
// OTLP/HTTP JSON logs endpoint. This package is the kind (its install-level
// schema and checks) and the client that sends a batch of JSON log lines to
// the destination. It ships no session data itself: the shipper that feeds it
// is IMM-3674.
//
// The kind lists only the global level. Its credentials (a basic-auth password
// or a bearer token) are write-only: sealed by the install tier, reported only
// as "set", and kept out of every message this package returns.
package transcriptsink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/andrewmyhre/huddle/integrations"
)

// Kind is this integration's kind.
const Kind = integrations.KindTranscriptSink

// The destination kinds.
const (
	// DestLoki is Grafana Loki's push API (POST /loki/api/v1/push, JSON).
	DestLoki = "loki"
	// DestOTLP is an OTLP/HTTP logs endpoint taking JSON (POST /v1/logs).
	DestOTLP = "otlp"
)

// The authentication modes.
const (
	AuthNone   = "none"
	AuthBasic  = "basic"
	AuthBearer = "bearer"
)

// Secret property names.
const (
	SecretPassword = "password"
	SecretToken    = "token"
)

const globalSchema = `{
 "type": "object",
 "required": ["destination", "url"],
 "additionalProperties": false,
 "properties": {
  "destination": {"type": "string", "title": "Destination", "enum": ["loki", "otlp"], "description": "loki: the Loki push API. otlp: an OTLP/HTTP logs endpoint taking JSON."},
  "url": {"type": "string", "title": "Push URL", "maxLength": 2048, "description": "The whole URL a batch is posted to, for example https://loki.example.com/loki/api/v1/push or https://collector.example.com/v1/logs. A private address needs the provider allowlist."},
  "tenant": {"type": "string", "title": "Tenant (X-Scope-OrgID)", "maxLength": 256, "description": "Sent as the X-Scope-OrgID header when set."},
  "environment": {"type": "string", "title": "Environment label", "maxLength": 64, "pattern": "^[A-Za-z0-9][A-Za-z0-9_.-]*$", "description": "Added to every line as the environment label, for example dev or prod."},
  "auth": {"type": "string", "title": "Authentication", "enum": ["none", "basic", "bearer"]},
  "username": {"type": "string", "title": "Basic auth username", "maxLength": 256},
  "password": {"type": "string", "title": "Basic auth password", "writeOnly": true, "maxLength": 4096},
  "token": {"type": "string", "title": "Bearer token", "writeOnly": true, "maxLength": 8192}
 }
}`

// Integration is the Transcript sink kind. Build it with New.
type Integration struct{}

var (
	_ integrations.Integration    = (*Integration)(nil)
	_ integrations.GlobalTestable = (*Integration)(nil)
)

// New returns the kind.
func New() *Integration { return &Integration{} }

// Kind is "transcript_sink".
func (*Integration) Kind() string { return Kind }

// Display is what the settings screen shows.
func (*Integration) Display() integrations.Display {
	return integrations.Display{
		Name:        "Transcript sink",
		Description: "Where session transcripts are sent for safekeeping: a Loki push API or an OTLP/HTTP JSON logs endpoint. Credentials are write-only.",
		Icon:        "log",
	}
}

// Levels is the install level only: one destination for the deployment.
func (*Integration) Levels() []integrations.Level {
	return []integrations.Level{integrations.LevelGlobal}
}

// Schema is the install-level document.
func (*Integration) Schema(level integrations.Level) json.RawMessage {
	if level == integrations.LevelGlobal {
		return json.RawMessage(globalSchema)
	}
	return nil
}

// Requires is nothing.
func (*Integration) Requires() []integrations.Kind { return nil }

// AuthModel is keys: a password or token typed in.
func (*Integration) AuthModel() integrations.AuthModel { return integrations.AuthKeys }

// TestsGlobal marks the install-level config as testable from the Admin page.
func (*Integration) TestsGlobal() bool { return true }

var environmentRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// Settings is a parsed install-level config.
type Settings struct {
	Destination string
	URL         string
	Tenant      string
	Environment string
	Auth        string
	Username    string
	Password    string
	Token       string
}

// Secrets lists the secret values in use, for redaction.
func (s Settings) secrets() []string {
	var out []string
	for _, v := range []string{s.Password, s.Token} {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ParseSettings reads and checks a config. Its errors never carry a secret.
func ParseSettings(cfg integrations.Config) (Settings, error) {
	str := func(k string) string { v, _ := cfg.Public[k].(string); return strings.TrimSpace(v) }
	s := Settings{
		Destination: str("destination"), URL: str("url"), Tenant: str("tenant"), Environment: str("environment"),
		Auth: str("auth"), Username: str("username"),
		Password: cfg.Secrets[SecretPassword], Token: cfg.Secrets[SecretToken],
	}
	if s.Auth == "" {
		s.Auth = AuthNone
	}
	switch s.Destination {
	case DestLoki, DestOTLP:
	default:
		return s, errors.New("destination must be loki or otlp")
	}
	u, err := url.Parse(s.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return s, errors.New("url must be an http or https URL with a host")
	}
	if u.User != nil {
		return s, errors.New("url must not carry a user name or password; set the authentication below")
	}
	if u.Fragment != "" {
		return s, errors.New("url must not have a fragment")
	}
	if s.Environment != "" && !environmentRe.MatchString(s.Environment) {
		return s, errors.New("environment may hold letters, digits, dot, underscore and hyphen")
	}
	if strings.ContainsAny(s.Tenant, "\r\n") {
		return s, errors.New("tenant must be one line")
	}
	switch s.Auth {
	case AuthNone:
	case AuthBasic:
		if s.Username == "" || s.Password == "" {
			return s, errors.New("basic authentication needs a username and a password")
		}
		if strings.Contains(s.Username, ":") {
			return s, errors.New("the basic auth username must not contain a colon")
		}
	case AuthBearer:
		if s.Token == "" {
			return s, errors.New("bearer authentication needs a token")
		}
		if strings.ContainsAny(s.Token, "\r\n ") {
			return s, errors.New("the bearer token must be one word")
		}
	default:
		return s, errors.New("auth must be none, basic or bearer")
	}
	return s, nil
}

// Validate is the kind's own rules after the schema passed.
func (*Integration) Validate(_ context.Context, level integrations.Level, cfg integrations.Config) error {
	if level != integrations.LevelGlobal {
		return nil
	}
	_, err := ParseSettings(cfg)
	return err
}

// Test sends one line to the destination and reports the outcome.
func (*Integration) Test(ctx context.Context, h integrations.Host, cfg integrations.Config) (integrations.TestResult, error) {
	s, err := ParseSettings(cfg)
	if err != nil {
		return integrations.TestResult{Message: err.Error()}, nil
	}
	c := NewClient(s, h.HTTP())
	status, err := c.Send(ctx, Batch{
		Labels:  map[string]string{"app": "huddle", "stream": "transcript_test"},
		Entries: []Entry{{Time: time.Now(), Line: fmt.Sprintf(`{"type":"test","message":"Huddle transcript sink test","at":%q}`, time.Now().UTC().Format(time.RFC3339))}},
	})
	if err != nil {
		return integrations.TestResult{Message: err.Error()}, nil
	}
	return integrations.TestResult{OK: true, Message: fmt.Sprintf("the %s destination accepted the test line (HTTP %d)", s.Destination, status)}, nil
}

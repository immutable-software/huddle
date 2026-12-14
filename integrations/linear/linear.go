// Package linear is the Linear integration (IMM-3366, docs/design/linear-
// integration.md): one Linear OAuth app owned by the deployment (global level:
// its client id, client secret and webhook signing secret) and, per
// organization, the workspace it is installed on (server-set, bound only by
// the OAuth callback) and the organization's stage overrides. This file is the
// kind and its schemas; oauth.go is the OAuth client (IMM-3368).
// webhook.go is the webhook (IMM-3372).
package linear

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/andrewmyhre/huddle/integrations"
)

// maxOverrides is the most state-name overrides one organization may hold.
const maxOverrides = 50

const globalSchema = `{
 "type": "object",
 "required": ["client_id", "client_secret"],
 "additionalProperties": false,
 "properties": {
  "client_id": {"type": "string", "title": "OAuth client ID", "pattern": "^[A-Za-z0-9._-]{1,100}$"},
  "client_secret": {"type": "string", "title": "OAuth client secret", "writeOnly": true, "minLength": 8, "maxLength": 512},
  "webhook_secret": {"type": "string", "title": "Webhook signing secret (the OAuth app's webhook, POST /api/v1/integrations/linear/events)", "writeOnly": true, "minLength": 16, "maxLength": 512}
 }
}`

const orgSchema = `{
 "type": "object",
 "additionalProperties": false,
 "properties": {
  "workspace_id": {"type": "string", "title": "Linear workspace ID", "maxLength": 100, "readOnly": true},
  "workspace_url_key": {"type": "string", "title": "Linear workspace URL key", "maxLength": 100, "readOnly": true},
  "workspace_name": {"type": "string", "title": "Linear workspace", "maxLength": 200, "readOnly": true},
  "needs_reconnect": {"type": "boolean", "title": "Needs reconnecting: Linear refused the stored grant", "readOnly": true},
  "stage_overrides": {
   "type": "object",
   "title": "Stage overrides (optional)",
   "description": "Leave empty to use the defaults: a started state named with 'block' is blocked, with 'review' in review, any other started state in progress, and backlog or unstarted states todo. Add a state only when the default is wrong, as a JSON object from state name to stage, for example {\"QA\": \"in_review\"}. Stages: todo, in_progress, blocked, in_review, done, canceled.",
   "maxProperties": 50,
   "additionalProperties": {"type": "string", "enum": ["todo", "in_progress", "blocked", "in_review", "done", "canceled"]}
  }
 }
}`

var clientIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// workspaceIDRe is a Linear organization id (a UUID); urlKeyRe its URL key.
var (
	workspaceIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	urlKeyRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)
)

// Linear is the integration.
type Linear struct {
	globalReader
	hooks webhookSeams
}

// New returns the integration.
func New() *Linear { return &Linear{} }

func (*Linear) Kind() string { return integrations.KindLinear }

func (*Linear) Display() integrations.Display {
	return integrations.Display{
		Name:        "Linear",
		Description: "Connect the organization's Linear workspace so a session's linked issue shows its stage.",
		Icon:        "linear",
		DocsURL:     "https://linear.app/developers",
	}
}

func (*Linear) Levels() []integrations.Level {
	return []integrations.Level{integrations.LevelGlobal, integrations.LevelOrg}
}

func (*Linear) Schema(level integrations.Level) json.RawMessage {
	switch level {
	case integrations.LevelGlobal:
		return json.RawMessage(globalSchema)
	case integrations.LevelOrg:
		return json.RawMessage(orgSchema)
	}
	return nil
}

func (*Linear) Requires() []integrations.Kind { return nil }

func (*Linear) AuthModel() integrations.AuthModel { return integrations.AuthOrgOAuth }

// Validate applies the rules a schema cannot say. A message never carries a
// secret value.
func (*Linear) Validate(_ context.Context, level integrations.Level, cfg integrations.Config) error {
	switch level {
	case integrations.LevelGlobal:
		id, _ := cfg.Public["client_id"].(string)
		if !clientIDRe.MatchString(strings.TrimSpace(id)) {
			return errors.New("client_id must be the Linear OAuth app's client id")
		}
		if len(cfg.Secrets["client_secret"]) < 8 {
			return errors.New("client_secret is required: the Linear OAuth app's client secret")
		}
		return nil
	case integrations.LevelOrg:
		_, err := ParseOverrides(cfg.Public["stage_overrides"])
		return err
	}
	return nil
}

// ParseOverrides reads the stage_overrides property (nil is no overrides). It
// refuses a state name that is empty or not trimmed, a stage that is not one
// of the known values, a name repeated case-insensitively, and more than 50
// entries.
func ParseOverrides(v any) (map[string]Stage, error) {
	if v == nil {
		return nil, nil
	}
	raw, ok := v.(map[string]any)
	if !ok {
		if typed, ok2 := v.(map[string]string); ok2 {
			raw = make(map[string]any, len(typed))
			for k, s := range typed {
				raw[k] = s
			}
		} else {
			return nil, errors.New("stage_overrides must be an object from state name to stage")
		}
	}
	if len(raw) > maxOverrides {
		return nil, fmt.Errorf("stage_overrides holds at most %d entries", maxOverrides)
	}
	names := make([]string, 0, len(raw))
	for k := range raw {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make(map[string]Stage, len(raw))
	seen := make(map[string]string, len(raw))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return nil, errors.New("stage_overrides: a state name must not be empty")
		}
		if name != strings.TrimSpace(name) {
			return nil, fmt.Errorf("stage_overrides: state name %q has leading or trailing space", name)
		}
		s, _ := raw[name].(string)
		st := Stage(s)
		if !st.Valid() {
			return nil, fmt.Errorf("stage_overrides: %q is not a stage for state %q (one of todo, in_progress, blocked, in_review, done, canceled)", s, name)
		}
		folded := strings.ToLower(name)
		if prev, dup := seen[folded]; dup {
			return nil, fmt.Errorf("stage_overrides: state names %q and %q are the same name", prev, name)
		}
		seen[folded] = name
		out[name] = st
	}
	return out, nil
}

// Test says whether the organization is connected to a workspace and the
// stored grant still works as far as Huddle last saw. It makes no Linear call.
func (*Linear) Test(_ context.Context, _ integrations.Host, cfg integrations.Config) (integrations.TestResult, error) {
	if id, _ := cfg.Public["workspace_id"].(string); id == "" {
		return integrations.TestResult{OK: false, Message: "Linear is not connected to a workspace yet"}, nil
	}
	if re, _ := cfg.Public["needs_reconnect"].(bool); re {
		return integrations.TestResult{OK: false, Message: "Linear refused the stored grant; connect Linear again"}, nil
	}
	return integrations.TestResult{OK: true, Message: "Linear workspace connected"}, nil
}

package server

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/linear"
)

// The Linear state on a session's linked issue (IMM-3371,
// docs/design/linear-integration.md section 5): SessionIssue.URL and
// SessionIssue.State, filled on the session read, the project listing and the
// Activity listing from the issue store (LinearIssues.Lookup, which reads the
// database only and never calls Linear).

// LinearIssueLookup is what the session reads need of the issue store
// (*LinearIssues).
type LinearIssueLookup interface {
	Lookup(ctx context.Context, org, project pgtype.UUID, keys []string) (map[string]LinearIssue, error)
}

// LinearOrgSettings is the part of an organization's Linear integration the
// session reads need.
type LinearOrgSettings struct {
	// URLKey is the workspace URL key written by the OAuth callback.
	URLKey string
	// Overrides is the organization's stage_overrides.
	Overrides map[string]linear.Stage
}

// LinearOrgSettingsReader reads an organization's Linear settings; ok is false
// when the organization has not connected an enabled Linear integration.
type LinearOrgSettingsReader func(ctx context.Context, org pgtype.UUID) (s LinearOrgSettings, ok bool, err error)

// NewLinearOrgSettingsReader reads the settings from the integration row.
func NewLinearOrgSettingsReader(q interface {
	GetOrganizationIntegration(ctx context.Context, arg sqlc.GetOrganizationIntegrationParams) (sqlc.OrganizationIntegration, error)
}) LinearOrgSettingsReader {
	return func(ctx context.Context, org pgtype.UUID) (LinearOrgSettings, bool, error) {
		row, err := q.GetOrganizationIntegration(ctx, sqlc.GetOrganizationIntegrationParams{OrganizationID: org, Kind: integrations.KindLinear})
		if errors.Is(err, pgx.ErrNoRows) {
			return LinearOrgSettings{}, false, nil
		}
		if err != nil {
			return LinearOrgSettings{}, false, err
		}
		if !row.Enabled {
			return LinearOrgSettings{}, false, nil
		}
		cfg, err := publicOf(row.Config)
		if err != nil {
			return LinearOrgSettings{}, false, err
		}
		s := LinearOrgSettings{}
		if k, _ := cfg["workspace_url_key"].(string); linearURLKeyRe.MatchString(k) {
			s.URLKey = k
		}
		// A malformed override set is ignored (the kind's Validate refuses it
		// on save): the type-based stage still shows.
		if ov, err := linear.ParseOverrides(cfg["stage_overrides"]); err == nil {
			s.Overrides = ov
		}
		return s, true, nil
	}
}

// linearURLKeyRe is what a workspace URL key looks like; anything else is not
// put in a link.
var linearURLKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)

// linearIssueURL is the link to an issue, built from the workspace URL key
// and the issue key only: never from a stored or fetched address.
func linearIssueURL(urlKey, key string) string {
	if !linearURLKeyRe.MatchString(urlKey) || strings.TrimSpace(key) == "" {
		return ""
	}
	return "https://linear.app/" + url.PathEscape(urlKey) + "/issue/" + url.PathEscape(key)
}

// WithLinearIssues lets the session reads show the Linear state of a linked
// issue (IMM-3371). Without it the issue is the key alone.
func (a *SessionAPI) WithLinearIssues(issues LinearIssueLookup, org LinearOrgSettingsReader) *SessionAPI {
	a.linearIssues, a.linearOrg = issues, org
	return a
}

// linearIssueRef is one linked issue to enrich and the project (and its
// organization, when known) of its session.
type linearIssueRef struct {
	org, project pgtype.UUID
	issue        *SessionIssue
}

// fillLinearState sets URL and State on the issues of refs: one Lookup per
// project and one settings read per organization, whatever the number of
// sessions. A failure is logged and leaves the issues as the key alone: the
// state is a hint, never a reason to fail a read.
func (a *SessionAPI) fillLinearState(ctx context.Context, refs []linearIssueRef) {
	if a.linearIssues == nil || a.linearOrg == nil {
		return
	}
	type group struct {
		org  pgtype.UUID
		refs []linearIssueRef
	}
	groups := map[pgtype.UUID]*group{}
	var order []pgtype.UUID
	for _, r := range refs {
		if r.issue == nil || !r.project.Valid {
			continue
		}
		g := groups[r.project]
		if g == nil {
			g = &group{org: r.org}
			groups[r.project] = g
			order = append(order, r.project)
		}
		g.refs = append(g.refs, r)
	}
	settings := map[pgtype.UUID]*LinearOrgSettings{} // nil: not connected
	for _, project := range order {
		g := groups[project]
		if !g.org.Valid {
			p, err := a.q.GetProject(ctx, project)
			if err != nil {
				a.log.Warn("linked issue state: read project", zap.Error(err))
				continue
			}
			g.org = p.OrganizationID
		}
		st, seen := settings[g.org]
		if !seen {
			s, ok, err := a.linearOrg(ctx, g.org)
			if err != nil {
				a.log.Warn("linked issue state: read Linear settings", zap.Error(err))
				continue
			}
			if ok {
				st = &s
			}
			settings[g.org] = st
		}
		if st == nil {
			continue
		}
		seenKey := map[string]bool{}
		var keys []string
		for _, r := range g.refs {
			if !seenKey[r.issue.Key] {
				seenKey[r.issue.Key] = true
				keys = append(keys, r.issue.Key)
			}
		}
		found, err := a.linearIssues.Lookup(ctx, g.org, project, keys)
		if err != nil {
			a.log.Warn("linked issue state: lookup", zap.Error(err))
			continue
		}
		for _, r := range g.refs {
			iss, ok := found[r.issue.Key]
			if !ok {
				continue
			}
			r.issue.URL = linearIssueURL(st.URLKey, r.issue.Key)
			if stage, ok := linear.StageOf(iss.StateType, iss.StateName, st.Overrides); ok {
				s := &SessionIssueState{Stage: string(stage), Name: iss.StateName}
				if !iss.UpdatedAt.IsZero() {
					s.Since = iss.UpdatedAt.UTC().Format(time.RFC3339)
				}
				r.issue.State = s
			}
		}
	}
}

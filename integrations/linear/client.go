package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Read-only GraphQL calls with an organization's access token (IMM-3369). The
// host is the fixed GraphQLEndpoint; nothing here takes a URL.

// maxTeams caps one teams listing (Linear pages 50 by default; 250 is its
// maximum page size and a workspace has far fewer teams than that).
const maxTeams = 250

// teamKeyRe is a Linear team key: letters and digits, up to 7 characters in
// Linear, allowed a little wider here.
var teamKeyRe = regexp.MustCompile(`^[A-Za-z0-9]{1,16}$`)

// teamIDRe is a team id (a UUID).
var teamIDRe = workspaceIDRe

// Team is a Linear team.
type Team struct {
	ID   string
	Key  string
	Name string
}

func (t Team) valid() bool {
	return teamIDRe.MatchString(t.ID) && teamKeyRe.MatchString(t.Key) && t.Name != "" && len(t.Name) <= 200 &&
		!strings.ContainsAny(t.Name, "\x00\r\n")
}

// Teams lists the teams of the workspace the access token belongs to, and the
// workspace's id so a caller can check it is the connected one. A 401 or 403 is
// ErrRefused. Teams whose fields are not the shape Linear uses are dropped.
func (c *Client) Teams(ctx context.Context, accessToken string) (workspaceID string, teams []Team, err error) {
	body, _ := json.Marshal(map[string]string{"query": "query HuddleTeams { organization { id } teams(first: 250) { nodes { id key name } } }"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, GraphQLEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", nil, errors.New("linear: bad request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	raw, status, err := c.send(req)
	if err != nil {
		return "", nil, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return "", nil, ErrRefused
	}
	if status/100 != 2 {
		return "", nil, &APIError{Status: status}
	}
	var r struct {
		Data struct {
			Organization struct {
				ID string `json:"id"`
			} `json:"organization"`
			Teams struct {
				Nodes []struct {
					ID   string `json:"id"`
					Key  string `json:"key"`
					Name string `json:"name"`
				} `json:"nodes"`
			} `json:"teams"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return "", nil, errors.New("linear: unreadable teams answer")
	}
	if len(r.Errors) > 0 {
		return "", nil, errors.New("linear: the teams query failed")
	}
	if !workspaceIDRe.MatchString(r.Data.Organization.ID) {
		return "", nil, ErrBadWorkspace
	}
	for _, n := range r.Data.Teams.Nodes {
		t := Team{ID: n.ID, Key: n.Key, Name: n.Name}
		if t.valid() {
			teams = append(teams, t)
		}
		if len(teams) >= maxTeams {
			break
		}
	}
	return r.Data.Organization.ID, teams, nil
}

// Issue state fetch (IMM-3370, docs/design/linear-integration.md section 4).
// Only workflow metadata is asked for: no title, description or comments
// (owner decision, IMM-3362).

// MaxIssuesPerQuery caps the issue numbers one query names. Linear's
// complexity limit counts each node; 50 issues with their team and state are
// far below it.
const MaxIssuesPerQuery = 50

// issueKeyRe is an issue identifier: a team key, a dash and a number.
var issueKeyRe = regexp.MustCompile(`^([A-Z0-9]{1,16})-([1-9][0-9]{0,8})$`)

// stateTypes are the workflow state types Linear has.
var stateTypes = map[string]bool{"triage": true, "backlog": true, "unstarted": true, "started": true, "completed": true, "canceled": true}

// ParseIssueKey splits an upper-case issue identifier into its team key and
// number. ok is false for anything else.
func ParseIssueKey(key string) (teamKey string, number int, ok bool) {
	m := issueKeyRe.FindStringSubmatch(key)
	if m == nil {
		return "", 0, false
	}
	n := 0
	for _, c := range m[2] {
		n = n*10 + int(c-'0')
	}
	return m[1], n, true
}

// Issue is the state of one Linear issue, as much as Huddle keeps.
type Issue struct {
	ID         string
	Identifier string
	TeamID     string
	TeamKey    string
	StateID    string
	StateName  string
	StateType  string
	URL        string
	UpdatedAt  time.Time
}

func (i Issue) valid() bool {
	_, _, ok := ParseIssueKey(i.Identifier)
	return ok && i.ID != "" && len(i.ID) <= 64 && teamIDRe.MatchString(i.TeamID) && teamKeyRe.MatchString(i.TeamKey) &&
		i.StateID != "" && len(i.StateID) <= 64 && i.StateName != "" && len(i.StateName) <= 200 &&
		!strings.ContainsAny(i.StateName, "\x00\r\n") && stateTypes[i.StateType] &&
		strings.HasPrefix(i.URL, "https://linear.app/") && len(i.URL) <= 512 && !strings.ContainsAny(i.URL, " \"'<>\\\x00\r\n") &&
		!i.UpdatedAt.IsZero()
}

// RateLimit is what Linear's rate limit headers said about the token's
// budget: Remaining requests (-1 when the answer did not say) until Reset.
type RateLimit struct {
	Remaining int
	Reset     time.Time
}

// RateLimitedError is Linear refusing a call for the token's rate limit (an
// answer of 429, or a GraphQL error with code RATELIMITED). Reset is when the
// budget refills, zero when Linear did not say.
type RateLimitedError struct{ Reset time.Time }

func (e *RateLimitedError) Error() string { return "linear: rate limited" }

// rateLimitOf reads the request budget headers (X-RateLimit-Requests-*; the
// reset is UTC epoch milliseconds) and the complexity ones, keeping the
// tighter of the two, and Retry-After when present.
func rateLimitOf(h http.Header, now time.Time) RateLimit {
	rl := RateLimit{Remaining: -1}
	for _, kind := range []string{"Requests", "Complexity"} {
		rem, err := strconv.Atoi(h.Get("X-RateLimit-" + kind + "-Remaining"))
		if err != nil {
			continue
		}
		var reset time.Time
		if ms, err := strconv.ParseInt(h.Get("X-RateLimit-"+kind+"-Reset"), 10, 64); err == nil && ms > 0 {
			reset = time.UnixMilli(ms)
		}
		if kind == "Complexity" {
			// A complexity budget is points, not requests: only an empty one
			// matters here.
			if rem > 0 {
				continue
			}
			rem = 0
		}
		if rl.Remaining == -1 || rem < rl.Remaining {
			rl.Remaining = rem
			rl.Reset = reset
		}
	}
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s > 0 {
		if at := now.Add(time.Duration(s) * time.Second); at.After(rl.Reset) {
			rl.Reset = at
		}
	}
	return rl
}

const issuesQuery = `query HuddleIssues($team: ID!, $numbers: [Float!]) { ` +
	`issues(first: 50, includeArchived: true, filter: { team: { id: { eq: $team } }, number: { in: $numbers } }) { ` +
	`nodes { id identifier url updatedAt team { id key } state { id name type } } } }`

// Issues fetches the state of the given issue numbers of one team in one
// query (at most MaxIssuesPerQuery numbers). It answers the issues Linear
// knew, which may be fewer than asked (a deleted issue, one moved to another
// team), and the rate limit the answer reported. A 401 or 403 is ErrRefused;
// a rate limit is a *RateLimitedError. Issues whose fields are not the shape
// Linear uses, or that belong to another team, are dropped.
func (c *Client) Issues(ctx context.Context, accessToken, teamID string, numbers []int) ([]Issue, RateLimit, error) {
	if !teamIDRe.MatchString(teamID) || len(numbers) == 0 || len(numbers) > MaxIssuesPerQuery {
		return nil, RateLimit{Remaining: -1}, errors.New("linear: bad issues query")
	}
	body, _ := json.Marshal(map[string]any{"query": issuesQuery, "variables": map[string]any{"team": teamID, "numbers": numbers}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, GraphQLEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, RateLimit{Remaining: -1}, errors.New("linear: bad request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	raw, status, hdr, err := c.sendHeaders(req)
	if err != nil {
		return nil, RateLimit{Remaining: -1}, err
	}
	rl := rateLimitOf(hdr, c.now())
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, rl, ErrRefused
	}
	if status == http.StatusTooManyRequests {
		return nil, rl, &RateLimitedError{Reset: rl.Reset}
	}
	var r struct {
		Data struct {
			Issues struct {
				Nodes []struct {
					ID         string    `json:"id"`
					Identifier string    `json:"identifier"`
					URL        string    `json:"url"`
					UpdatedAt  time.Time `json:"updatedAt"`
					Team       struct {
						ID  string `json:"id"`
						Key string `json:"key"`
					} `json:"team"`
					State struct {
						ID   string `json:"id"`
						Name string `json:"name"`
						Type string `json:"type"`
					} `json:"state"`
				} `json:"nodes"`
			} `json:"issues"`
		} `json:"data"`
		Errors []struct {
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &r) != nil {
		if status/100 != 2 {
			return nil, rl, &APIError{Status: status}
		}
		return nil, rl, errors.New("linear: unreadable issues answer")
	}
	for _, e := range r.Errors {
		switch e.Extensions.Code {
		case "RATELIMITED":
			return nil, rl, &RateLimitedError{Reset: rl.Reset}
		case "AUTHENTICATION_ERROR", "FORBIDDEN":
			return nil, rl, ErrRefused
		}
	}
	if status/100 != 2 {
		return nil, rl, &APIError{Status: status}
	}
	if len(r.Errors) > 0 {
		return nil, rl, errors.New("linear: the issues query failed")
	}
	var out []Issue
	for _, n := range r.Data.Issues.Nodes {
		i := Issue{ID: n.ID, Identifier: n.Identifier, TeamID: n.Team.ID, TeamKey: n.Team.Key, StateID: n.State.ID,
			StateName: n.State.Name, StateType: n.State.Type, URL: n.URL, UpdatedAt: n.UpdatedAt}
		if i.TeamID == teamID && i.valid() {
			out = append(out, i)
		}
	}
	return out, rl, nil
}

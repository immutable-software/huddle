package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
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

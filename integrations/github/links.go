package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/integrations"
)

// Repository association (IMM-2983, ADR 0004 section 8). GitHub is a Linker:
// the resources a project may link are the repositories the organization's
// installation can see, listed through the App with a token narrowed to
// metadata:read. A link is a project_integration_links row (resource_kind
// "repository"); the framework in server/projectintegrations.go owns the
// routes, the permission check and the audit.

// ResourceRepository is the resource kind of a linked repository. The
// resource id is the lowercased "owner/name" (GitHub names are case
// insensitive and the webhook lowercases them), and the numeric repository id
// travels as Resource.ExternalID so a rename finds the link again.
const ResourceRepository = "repository"

// Link check statuses (integrations.LinkCheck.Status).
const (
	CheckProtected    = "protected"
	CheckNotProtected = "not_protected"
	CheckUnknown      = "unknown"
)

var (
	_ integrations.Linker           = (*GitHub)(nil)
	_ integrations.LinkChecker      = (*GitHub)(nil)
	_ integrations.TruncatingLinker = (*GitHub)(nil)
)

// Resource attributes a candidate repository carries (IMM-3419): the
// installation it was listed through (Huddle's id of the organization's
// installation row, the ref InstallationByRef takes) and that installation's
// GitHub account. The server stores the ref with the link, so the link keeps
// acting through the installation it was made with.
const (
	AttrInstallation = "installation"
	AttrAccount      = "account"
	AttrAccountType  = "account_type"
)

// ConfigInstallations is the org config key the server fills with the
// organization's installations ([]OrgInstallation) before a link call. It is
// server-set, never stored, so a request cannot name another organization's.
const ConfigInstallations = "installations"

// OrgInstallation is one GitHub App installation the organization holds
// (organization_github_installations, IMM-3416).
type OrgInstallation struct {
	// Ref is Huddle's id of the organization's installation row.
	Ref          string `json:"ref"`
	ID           int64  `json:"installation_id"`
	AccountLogin string `json:"account_login"`
	AccountType  string `json:"account_type,omitempty"`
	Suspended    bool   `json:"suspended"`
}

// Installations reads the organization's installations from the config the
// server built (ConfigInstallations), oldest first. One without a ref, a
// valid id or an account is dropped.
func Installations(cfg integrations.Config) []OrgInstallation {
	var raw []OrgInstallation
	switch v := cfg.Public[ConfigInstallations].(type) {
	case []OrgInstallation:
		raw = v
	case nil:
		return nil
	default:
		// A config that went through JSON: decode it the same way.
		b, err := json.Marshal(v)
		if err != nil || json.Unmarshal(b, &raw) != nil {
			return nil
		}
	}
	out := make([]OrgInstallation, 0, len(raw))
	for _, in := range raw {
		if in.Ref != "" && in.ID >= 1 && in.AccountLogin != "" {
			out = append(out, in)
		}
	}
	return out
}

// InstallationByRef finds the organization's installation with this ref.
func InstallationByRef(cfg integrations.Config, ref string) (OrgInstallation, bool) {
	if ref == "" {
		return OrgInstallation{}, false
	}
	for _, in := range Installations(cfg) {
		if in.Ref == ref {
			return in, true
		}
	}
	return OrgInstallation{}, false
}

// client is the App client a link call acts through, or a refusal when the
// deployment has no App.
func (g *GitHub) client(h integrations.Host) (*Client, error) {
	app, ok := g.App()
	if !ok {
		return nil, integrations.Refusal("GitHub is not configured for this deployment")
	}
	return NewClient(app, h.HTTP()), nil
}

// installationFor finds the installation a resource was listed through and
// refuses one the organization does not hold or that is suspended. The ref
// comes from the server's own candidate list, and only the organization's
// installations are in cfg, so a request cannot name another organization's.
func (g *GitHub) installationFor(h integrations.Host, cfg integrations.Config, r integrations.Resource) (*Client, OrgInstallation, error) {
	c, err := g.client(h)
	if err != nil {
		return nil, OrgInstallation{}, err
	}
	in, ok := InstallationByRef(cfg, r.Attrs[AttrInstallation])
	if !ok {
		return nil, OrgInstallation{}, errors.New("github: the repository's installation is not one this organization holds")
	}
	if in.Suspended {
		return nil, OrgInstallation{}, integrations.Refusal("the GitHub installation on " + in.AccountLogin + " is suspended; resume it on GitHub to link its repositories")
	}
	return c, in, nil
}

var metadataRead = map[string]string{"metadata": "read"}

// Candidates lists the repositories the organization's installations can see.
// The user is not consulted: the installation, not the person, is what GitHub
// grants, and the route already requires the project manager's permission.
func (g *GitHub) Candidates(ctx context.Context, h integrations.Host, cfg integrations.Config, user string) ([]integrations.Resource, error) {
	rs, _, err := g.CandidatesTruncated(ctx, h, cfg, user)
	return rs, err
}

// CandidatesTruncated is Candidates and says whether a listing stopped at the
// cap (maxRepositoryPages pages per installation) with more repositories
// left, so the route can tell the manager rather than drop them silently.
// Every installation the organization holds and that is not suspended is
// listed, each repository labelled with its installation and account; an
// organization with none, or with every one suspended, is refused.
func (g *GitHub) CandidatesTruncated(ctx context.Context, h integrations.Host, cfg integrations.Config, _ string) ([]integrations.Resource, bool, error) {
	c, err := g.client(h)
	if err != nil {
		return nil, false, err
	}
	all := Installations(cfg)
	if len(all) == 0 {
		return nil, false, integrations.Refusal("GitHub is not installed for this organization")
	}
	var active []OrgInstallation
	for _, in := range all {
		if !in.Suspended {
			active = append(active, in)
		}
	}
	if len(active) == 0 {
		return nil, false, integrations.Refusal("the GitHub installation is suspended; resume it on GitHub to link repositories")
	}
	var out []integrations.Resource
	cut := false
	listed := 0
	var lastErr error
	_, _, _, log := g.seams()
	for _, in := range active {
		repos, truncated, err := g.installationRepositories(ctx, c, in)
		if err != nil {
			// One installation failing (uninstalled on GitHub, a network
			// error) leaves the others listable: skip it, log it and say
			// the list is partial.
			log.Warn("github: an installation's repositories could not be listed",
				zap.Int64("installation_id", in.ID), zap.String("account", in.AccountLogin), zap.Error(err))
			lastErr, cut = err, true
			continue
		}
		listed++
		cut = cut || truncated
		for _, r := range repos {
			if !validFullName(r.FullName) || r.ID < 1 {
				continue
			}
			visibility := "public"
			if r.Private {
				visibility = "private"
			}
			attrs := map[string]string{"visibility": visibility, "default_branch": r.DefaultBranch, "archived": strconv.FormatBool(r.Archived),
				AttrInstallation: in.Ref, AttrAccount: in.AccountLogin}
			if in.AccountType != "" {
				attrs[AttrAccountType] = in.AccountType
			}
			out = append(out, integrations.Resource{
				Kind: ResourceRepository, ID: strings.ToLower(r.FullName), Label: r.FullName,
				ExternalID: strconv.FormatInt(r.ID, 10), Attrs: attrs,
			})
		}
	}
	if listed == 0 {
		return nil, false, lastErr
	}
	if out == nil {
		out = []integrations.Resource{}
	}
	return out, cut, nil
}

// installationRepositories lists one installation's repositories with a
// token narrowed to metadata:read.
func (g *GitHub) installationRepositories(ctx context.Context, c *Client, in OrgInstallation) ([]Repository, bool, error) {
	tok, err := c.InstallationToken(ctx, in.ID, TokenOptions{Permissions: metadataRead})
	if err != nil {
		return nil, false, err
	}
	return c.InstallationRepositories(ctx, tok)
}

// validFullName is repoRe plus the two names GitHub never has and a URL path
// would resolve away: "." and "..", as owner or as name.
func validFullName(full string) bool {
	if !repoRe.MatchString(full) {
		return false
	}
	for _, part := range strings.Split(full, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func splitRepo(full string) (owner, name string, ok bool) {
	if !validFullName(full) {
		return "", "", false
	}
	owner, name, _ = strings.Cut(full, "/")
	return owner, name, true
}

// Allowed re-verifies, at link time and against GitHub, that the installation
// the repository was listed through (AttrInstallation) is one the
// organization holds, that the repository is in that installation's account,
// and that the installation can see it, so a client's list is never trusted:
// it asks for a
// token narrowed to that one repository (GitHub refuses a repository the
// installation does not hold) and reads the repository with it to confirm the
// numeric id is the one that was listed (a repository deleted and recreated
// under the same name is another repository).
func (g *GitHub) Allowed(ctx context.Context, h integrations.Host, cfg integrations.Config, r integrations.Resource) error {
	if r.Kind != ResourceRepository {
		return errors.New("github: only repositories can be linked")
	}
	owner, name, ok := splitRepo(r.ID)
	if !ok || r.ID != strings.ToLower(r.ID) || r.ExternalID == "" {
		return errors.New("github: not a repository")
	}
	c, in, err := g.installationFor(h, cfg, r)
	if err != nil {
		return err
	}
	if !strings.EqualFold(in.AccountLogin, owner) {
		// Worth a line: a GitHub account renamed since it was installed reads
		// exactly like this until the installation is refreshed.
		_, _, _, log := g.seams()
		log.Info("github: a link was refused: the repository's owner is not the installation's account",
			zap.String("repository", r.ID), zap.String("owner", owner), zap.String("account", in.AccountLogin), zap.Int64("installation_id", in.ID))
		return errors.New("github: the repository is not in the installation's account")
	}
	tok, err := c.InstallationToken(ctx, in.ID, TokenOptions{Repositories: []string{name}, Permissions: metadataRead})
	if err != nil {
		return err
	}
	status, raw, err := c.installGet(ctx, tok, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name))
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return errors.New("github: the installation cannot read the repository")
	}
	var got struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
	}
	if json.Unmarshal(raw, &got) != nil || strconv.FormatInt(got.ID, 10) != r.ExternalID || strings.ToLower(got.FullName) != r.ID {
		return errors.New("github: the repository is not the one that was listed")
	}
	return nil
}

// CheckLink reads the default branch's protection, read-only, and reports it
// to the manager (ADR 0004 section 8.2: a token that can push is only as safe
// as the branch behind it). Classic protection needs the App's
// administration:read permission; a ruleset needs only metadata. A missing
// permission, a missing branch or a failed call is "unknown", never a
// refusal: the link is already allowed. It reads through the installation the
// repository was listed through (AttrInstallation).
func (g *GitHub) CheckLink(ctx context.Context, h integrations.Host, cfg integrations.Config, r integrations.Resource) (integrations.LinkCheck, error) {
	owner, name, ok := splitRepo(r.ID)
	branch := r.Attrs["default_branch"]
	if !ok || branch == "" {
		return unknownCheck("The repository's default branch is not known, so its protection was not checked."), nil
	}
	c, in, err := g.installationFor(h, cfg, r)
	if err != nil {
		return integrations.LinkCheck{}, err
	}
	id := in.ID
	base := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
	// Try the wider token first; an App without administration:read cannot be
	// given it, so fall back to the rulesets read.
	canAdmin := true
	tok, err := c.InstallationToken(ctx, id, TokenOptions{Repositories: []string{name}, Permissions: map[string]string{"metadata": "read", "administration": "read"}})
	if err != nil {
		canAdmin = false
		if tok, err = c.InstallationToken(ctx, id, TokenOptions{Repositories: []string{name}, Permissions: metadataRead}); err != nil {
			return integrations.LinkCheck{}, err
		}
	}
	if canAdmin {
		status, raw, err := c.installGet(ctx, tok, base+"/branches/"+url.PathEscape(branch)+"/protection")
		if err != nil {
			return integrations.LinkCheck{}, err
		}
		switch {
		case status == http.StatusOK:
			return integrations.LinkCheck{Status: CheckProtected, Message: "The default branch " + branch + " is protected."}, nil
		case status == http.StatusNotFound && isNotProtected(raw):
			// No classic rule: a ruleset may still protect it.
		default:
			canAdmin = false // forbidden or unreadable: classic protection is unknown
		}
	}
	rules, err := g.branchRules(ctx, c, tok, base, branch)
	if err != nil {
		return unknownCheck("The default branch's protection could not be read."), nil
	}
	switch {
	case rules > 0:
		return integrations.LinkCheck{Status: CheckProtected, Message: "The default branch " + branch + " is protected by a ruleset."}, nil
	case canAdmin:
		return integrations.LinkCheck{Status: CheckNotProtected, Message: "The default branch " + branch + " is not protected. A token that can push can change it directly: require a pull request on it."}, nil
	}
	return unknownCheck("The default branch's classic protection could not be read: the GitHub App needs the Administration: read permission. No ruleset applies to " + branch + "."), nil
}

func unknownCheck(msg string) integrations.LinkCheck {
	return integrations.LinkCheck{Status: CheckUnknown, Message: msg}
}

// branchRules counts the active rules that apply to a branch
// (GET /repos/{o}/{r}/rules/branches/{branch}).
func (g *GitHub) branchRules(ctx context.Context, c *Client, tok Token, base, branch string) (int, error) {
	status, raw, err := c.installGet(ctx, tok, base+"/rules/branches/"+url.PathEscape(branch))
	if err != nil {
		return 0, err
	}
	if status != http.StatusOK {
		return 0, errors.New("github: rules unreadable")
	}
	var rules []json.RawMessage
	if json.Unmarshal(raw, &rules) != nil {
		return 0, errors.New("github: unreadable answer")
	}
	return len(rules), nil
}

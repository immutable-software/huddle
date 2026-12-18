package server

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Editing a token's permissions (IMM-3494). One core serves the project,
// organization and install routes, so the rules cannot differ by kind:
//
//   - An edit changes what the token holds, its role or its Custom permission
//     set, and nothing else: the secret, the name and the expiry stay as they
//     are, so the client keeps working with the credential it has.
//   - Who may edit is who may mint that kind (Projects: Patch in the project,
//     Organizations: Patch in the organization, InstallTokens: Create
//     globally), from a signed-in person only: a token never edits a token.
//   - A Custom set is checked against the scope's allow-list (422), then
//     against what the EDITOR holds now in the token's own scope, the same
//     ceiling as a mint. Every permission the editor lacks is named (422), so
//     an edit can never give a person a credential holding more than they
//     hold. A role is not checked against the editor, as at mint.
//   - An install token holds a set of the six operator reads, never a role.
//   - A revoked token cannot be edited (409), nor one that was rotated (409:
//     edit its replacement, which is the credential the client moves to). An
//     expired token can: it stays expired.
//   - The token's next request sees the change: bearerMiddleware reads the
//     row on every request, with no cache in any replica.
//   - The change and its audit row (kind token, action edit, the role and set
//     before and after) are one transaction for a project or organization
//     token; the install row is recorded after the commit, like its create.

// tokenAuditEdit is the audit action of an edit.
const tokenAuditEdit = "edit"

// tokenEditQueries is what an edit reads and writes. *sqlc.Queries (on a
// transaction) is one.
type tokenEditQueries interface {
	GetTokenForRotation(ctx context.Context, arg sqlc.GetTokenForRotationParams) (sqlc.GetTokenForRotationRow, error)
	UpdateTokenGrant(ctx context.Context, arg sqlc.UpdateTokenGrantParams) (sqlc.ProjectToken, error)
}

// tokenEdit is what an edit did.
type tokenEdit struct {
	// OldRole and OldPermissions are what the token held before.
	OldRole        string
	OldPermissions []string
	// New is the token as it is now.
	New sqlc.ProjectToken
	// Changed is false when the edit asked for what the token already held:
	// nothing is audited then.
	Changed bool
}

// errEditNothing is the 422 for an edit that names neither a role nor a set.
func errEditNothing() error {
	return huma.Error422UnprocessableEntity("send a role or a permission set")
}

// errEditRevoked is the 409 for a revoked token.
func errEditRevoked() error {
	return huma.Error409Conflict("the token is revoked and cannot be edited: create a new one")
}

// errEditRotated is the 409 for a token already rotated.
func errEditRotated() error {
	return huma.Error409Conflict("the token was rotated and stops working soon: edit its replacement")
}

// editToken sets token id of target to hold role, or the Custom set perms
// (exactly one of the two). ceiling, called with the normalized set before
// anything is written, refuses a set the editor may not give. The errors are
// shaped for the caller: huma 404 for a token the target does not have, 409
// for a revoked or rotated one, 422 for nothing asked, and db's errors
// (ErrProjectTokenRoleAndPermissions, ErrProjectTokenPermission,
// ErrProjectTokenRole, ErrInstallTokenRole) untouched.
func editToken(ctx context.Context, q tokenEditQueries, target db.TokenTarget, id pgtype.UUID, role string, perms []string,
	ceiling func(norm []string) error) (*tokenEdit, error) {
	var stored []string
	switch {
	case perms != nil && role != "":
		return nil, db.ErrProjectTokenRoleAndPermissions
	case perms == nil && role == "":
		return nil, errEditNothing()
	case perms != nil:
		var err error
		if stored, err = db.NormalizeTokenPermissionsFor(target.Scope, perms); err != nil {
			return nil, err
		}
		role = db.CustomTokenRole
	case target.Scope == db.TokenScopeInstall:
		return nil, db.ErrInstallTokenRole
	case !db.IsProjectTokenRole(role):
		return nil, db.ErrProjectTokenRole
	}
	old, err := q.GetTokenForRotation(ctx, sqlc.GetTokenForRotationParams{
		ID: id, Scope: string(target.Scope), ProjectID: target.ProjectID, OrganizationID: target.OrganizationID, CreatedBy: userSubjectText(target)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoSuchToken()
	} else if err != nil {
		return nil, err
	}
	if old.RevokedAt.Valid {
		return nil, errEditRevoked()
	}
	if old.RotatedAt.Valid {
		return nil, errEditRotated()
	}
	if stored != nil && ceiling != nil {
		if err := ceiling(stored); err != nil {
			return nil, err
		}
	}
	row, err := q.UpdateTokenGrant(ctx, sqlc.UpdateTokenGrantParams{
		Role: role, Permissions: stored,
		ID: id, Scope: string(target.Scope), ProjectID: target.ProjectID, OrganizationID: target.OrganizationID})
	if errors.Is(err, pgx.ErrNoRows) {
		// The row was locked, live and not rotated a moment ago.
		return nil, errors.New("edit: the token was not updated")
	} else if err != nil {
		return nil, err
	}
	return &tokenEdit{
		OldRole: old.Role, OldPermissions: old.Permissions, New: row,
		Changed: old.Role != row.Role || !slices.Equal(old.Permissions, row.Permissions),
	}, nil
}

// maxTokenAuditSubject is the longest subject the audit tables take (migration
// 000150).
const maxTokenAuditSubject = 2000

// tokenGrantText is a role as an audit row shows it: the role, and a Custom
// token's set in brackets.
func tokenGrantText(role string, perms []string) string {
	if role != db.CustomTokenRole {
		return role
	}
	return role + " [" + strings.Join(perms, ", ") + "]"
}

// tokenEditAuditSubject is the audit row's subject for an edit: the token's
// name and what it held before and after, "ci: Agent Client -> Custom
// [AgentConversations: Read]". Never the secret.
func tokenEditAuditSubject(name string, e *tokenEdit) string {
	s := name + ": " + tokenGrantText(e.OldRole, e.OldPermissions) + " -> " + tokenGrantText(e.New.Role, e.New.Permissions)
	if r := []rune(s); len(r) > maxTokenAuditSubject {
		s = string(r[:maxTokenAuditSubject])
	}
	return s
}

// TokenCeilingMissingAll is TokenCeilingMissing naming every permission of
// perms the holder lacks in the token's own scope, in perms' sorted order, so
// an edit can say all of them at once. nil when they hold every one.
func TokenCeilingMissingAll(authz Authorizer, holder string, target db.TokenTarget, projectOrganization pgtype.UUID, perms []string) ([]string, error) {
	norm, err := db.NormalizeTokenPermissionsFor(target.Scope, perms)
	if err != nil {
		return nil, err
	}
	if authz == nil {
		return nil, errNoCeilingAuthorizer
	}
	scope, ok := tokenCeilingScope(target, projectOrganization)
	if !ok {
		return nil, db.ErrTokenTarget
	}
	var missing []string
	for _, perm := range norm {
		held, err := ceilingHolds(authz, holder, scope, perm)
		if err != nil {
			return nil, err
		}
		if !held {
			missing = append(missing, perm)
		}
	}
	return missing, nil
}

// editCeilingError turns TokenCeilingMissingAll's answer into the edit's
// refusal: 422 naming every permission the editor lacks (where says in what,
// " in this project"), 403 when there is no authorizer to ask, and internal's
// 500 for a failing check.
func editCeilingError(missing []string, err error, where string, internal func(what string, err error) error) error {
	switch {
	case errors.Is(err, errNoCeilingAuthorizer):
		return huma.Error403Forbidden("this server cannot check what you hold, so it will not give a token chosen permissions")
	case errors.Is(err, db.ErrProjectTokenPermission):
		return huma.Error422UnprocessableEntity(err.Error())
	case err != nil:
		return internal("check the editor's permissions", err)
	}
	if len(missing) == 0 {
		return nil
	}
	details := make([]error, 0, len(missing))
	for _, m := range missing {
		details = append(details, &huma.ErrorDetail{Message: "you do not hold " + m, Location: "body.permissions", Value: m})
	}
	return huma.Error422UnprocessableEntity("you do not hold "+strings.Join(missing, ", ")+where+", so you cannot give it to a token", details...)
}

// editErrorStatus maps db's refusals of an edit to 422; anything else is
// returned for the caller's own mapping.
func editErrorStatus(err error) (error, bool) {
	switch {
	case errors.Is(err, db.ErrProjectTokenRole), errors.Is(err, db.ErrProjectTokenPermission),
		errors.Is(err, db.ErrProjectTokenRoleAndPermissions), errors.Is(err, db.ErrInstallTokenRole):
		return huma.Error422UnprocessableEntity(err.Error()), true
	}
	var he huma.StatusError
	if errors.As(err, &he) {
		return err, true
	}
	return err, false
}

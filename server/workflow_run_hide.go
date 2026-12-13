package server

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Hide and Archive on workflow runs (IMM-3326, part of IMM-3129), the run twin
// of sessionhide.go; both replace Delete in the UI.
//
// Hide is the caller's own: the run leaves their lists and nobody else's, and
// unhide brings it back. It is the pins pattern: keyed by the caller's subject,
// needs the permission that reads the run (WorkflowRuns: Read), a run of
// another project is 404, idempotent, and a token is refused: a hide is a
// person's.
//
// Archive is everyone's: the run leaves every list for everybody until it is
// unarchived. It takes AgentConversations: Delete in the project, a Project
// Manager's and so every role above one (docs/roles.md): the same right that
// deletes a session and removes what others share. No run permission is a
// manager's, and a new one would add a role right for no new person. The
// route checks it, so the handler only records who. Archiving does not stop a
// run: a running one keeps running. A single archived run is still read by id.

// ProjectWorkflowRunHidePath hides (PUT) or unhides (DELETE) a run for the caller.
const ProjectWorkflowRunHidePath = ProjectWorkflowRunPath + "/hide"

// ProjectWorkflowRunArchivePath archives (PUT) or unarchives (DELETE) a run for everyone.
const ProjectWorkflowRunArchivePath = ProjectWorkflowRunPath + "/archive"

// WorkflowRunHideOutput is the response of PUT and DELETE .../hide.
type WorkflowRunHideOutput struct {
	Body struct {
		Hidden bool `json:"hidden" doc:"Whether the caller has the run hidden after the call: true for PUT, false for DELETE."`
	}
}

// WorkflowRunArchiveOutput is the response of PUT and DELETE .../archive.
type WorkflowRunArchiveOutput struct {
	Body struct {
		Archived bool `json:"archived" doc:"Whether the run is archived after the call: true for PUT, false for DELETE."`
	}
}

// Hide is PUT /api/v1/projects/{projectID}/workflow-runs/{runID}/hide.
func (a *WorkflowRunAPI) Hide(ctx context.Context, in *WorkflowRunInput) (*WorkflowRunHideOutput, error) {
	return a.setHidden(ctx, in, true)
}

// Unhide is DELETE /api/v1/projects/{projectID}/workflow-runs/{runID}/hide.
func (a *WorkflowRunAPI) Unhide(ctx context.Context, in *WorkflowRunInput) (*WorkflowRunHideOutput, error) {
	return a.setHidden(ctx, in, false)
}

func (a *WorkflowRunAPI) setHidden(ctx context.Context, in *WorkflowRunInput, hidden bool) (*WorkflowRunHideOutput, error) {
	if err := refuseToken(ctx, "hide workflow runs"); err != nil {
		return nil, err
	}
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("a hide belongs to a signed-in person")
	}
	project, id, err := a.projectAndRun(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := a.store.Hide(ctx, project, id, s.UserID, hidden); errors.Is(err, errRunNotFound) {
		return nil, errNoSuchWorkflowRun()
	} else if err != nil {
		return nil, a.internal(ctx, "hide workflow run", err)
	}
	out := &WorkflowRunHideOutput{}
	out.Body.Hidden = hidden
	return out, nil
}

// Archive is PUT /api/v1/projects/{projectID}/workflow-runs/{runID}/archive.
func (a *WorkflowRunAPI) Archive(ctx context.Context, in *WorkflowRunInput) (*WorkflowRunArchiveOutput, error) {
	return a.setArchived(ctx, in, true)
}

// Unarchive is DELETE /api/v1/projects/{projectID}/workflow-runs/{runID}/archive.
func (a *WorkflowRunAPI) Unarchive(ctx context.Context, in *WorkflowRunInput) (*WorkflowRunArchiveOutput, error) {
	return a.setArchived(ctx, in, false)
}

func (a *WorkflowRunAPI) setArchived(ctx context.Context, in *WorkflowRunInput, archived bool) (*WorkflowRunArchiveOutput, error) {
	if err := refuseToken(ctx, "archive workflow runs"); err != nil {
		return nil, err
	}
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("an archive belongs to a signed-in person")
	}
	project, id, err := a.projectAndRun(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := a.store.Archive(ctx, project, id, s.UserID, archived); errors.Is(err, errRunNotFound) {
		return nil, errNoSuchWorkflowRun()
	} else if err != nil {
		return nil, a.internal(ctx, "archive workflow run", err)
	}
	out := &WorkflowRunArchiveOutput{}
	out.Body.Archived = archived
	return out, nil
}

func (a *WorkflowRunAPI) projectAndRun(ctx context.Context, in *WorkflowRunInput) (pgtype.UUID, pgtype.UUID, error) {
	project, err := a.project(ctx, in.ProjectID)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}
	id, err := parseRunID(in.RunID)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}
	return project, id, nil
}

// runViewer is the signed-in person's subject, whose hides a run list leaves
// out; empty for a caller who is not a person, who has none.
func runViewer(ctx context.Context) string {
	if s, ok := SessionFromContext(ctx); ok {
		return s.UserID
	}
	return ""
}

// hiddenRuns is which of ids the caller hid; empty without a signed-in person.
func (a *WorkflowRunAPI) hiddenRuns(ctx context.Context, ids []pgtype.UUID) (map[string]bool, error) {
	out := map[string]bool{}
	s, ok := SessionFromContext(ctx)
	if !ok || len(ids) == 0 {
		return out, nil
	}
	found, err := a.store.ListHidden(ctx, s.UserID, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range found {
		out[uuidString(id)] = true
	}
	return out, nil
}

func (s pgWorkflowRunStore) Hide(ctx context.Context, project, id pgtype.UUID, user string, hidden bool) error {
	if _, err := s.Queries.GetWorkflowRun(ctx, sqlc.GetWorkflowRunParams{ID: id, ProjectID: project}); errors.Is(err, pgx.ErrNoRows) {
		return errRunNotFound
	} else if err != nil {
		return err
	}
	if hidden {
		return s.Queries.HideWorkflowRun(ctx, sqlc.HideWorkflowRunParams{UserID: user, WorkflowRunID: id})
	}
	return s.Queries.UnhideWorkflowRun(ctx, sqlc.UnhideWorkflowRunParams{UserID: user, WorkflowRunID: id})
}

func (s pgWorkflowRunStore) ListHidden(ctx context.Context, user string, ids []pgtype.UUID) ([]pgtype.UUID, error) {
	return s.Queries.ListHiddenWorkflowRunIDs(ctx, sqlc.ListHiddenWorkflowRunIDsParams{UserID: user, Ids: ids})
}

func (s pgWorkflowRunStore) Archive(ctx context.Context, project, id pgtype.UUID, by string, archived bool) error {
	if _, err := s.Queries.GetWorkflowRun(ctx, sqlc.GetWorkflowRunParams{ID: id, ProjectID: project}); errors.Is(err, pgx.ErrNoRows) {
		return errRunNotFound
	} else if err != nil {
		return err
	}
	if archived {
		return s.Queries.ArchiveWorkflowRun(ctx, sqlc.ArchiveWorkflowRunParams{ID: id, ProjectID: project, ArchivedBy: by})
	}
	return s.Queries.UnarchiveWorkflowRun(ctx, sqlc.UnarchiveWorkflowRunParams{ID: id, ProjectID: project})
}

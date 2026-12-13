package server

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Pins on workflow runs (IMM-3299, part of IMM-3129): a person's own mark on a
// run, as sessionpin.go does for a session. Personal and private, keyed by the
// caller's own subject. Pinning needs the permission that reads the run and
// the run must be the project's, so a run of another project answers 404, as
// every run route does. Idempotent. Every token is refused, like the other
// run reads: a pin is a person's.

// ProjectWorkflowRunPinPath pins (PUT) or unpins (DELETE) a run for the caller.
const ProjectWorkflowRunPinPath = ProjectWorkflowRunPath + "/pin"

// WorkflowRunPinOutput is the response of PUT and DELETE .../pin.
type WorkflowRunPinOutput struct {
	Body struct {
		Pinned bool `json:"pinned" doc:"Whether the caller has the run pinned after the call: true for PUT, false for DELETE."`
	}
}

// Pin is PUT /api/v1/projects/{projectID}/workflow-runs/{runID}/pin.
func (a *WorkflowRunAPI) Pin(ctx context.Context, in *WorkflowRunInput) (*WorkflowRunPinOutput, error) {
	return a.setPin(ctx, in, true)
}

// Unpin is DELETE /api/v1/projects/{projectID}/workflow-runs/{runID}/pin.
func (a *WorkflowRunAPI) Unpin(ctx context.Context, in *WorkflowRunInput) (*WorkflowRunPinOutput, error) {
	return a.setPin(ctx, in, false)
}

func (a *WorkflowRunAPI) setPin(ctx context.Context, in *WorkflowRunInput, pinned bool) (*WorkflowRunPinOutput, error) {
	if err := refuseToken(ctx, "pin workflow runs"); err != nil {
		return nil, err
	}
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("a pin belongs to a signed-in person")
	}
	project, err := a.project(ctx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	id, err := parseRunID(in.RunID)
	if err != nil {
		return nil, err
	}
	if err := a.store.Pin(ctx, project, id, s.UserID, pinned); errors.Is(err, errRunNotFound) {
		return nil, errNoSuchWorkflowRun()
	} else if err != nil {
		return nil, a.internal(ctx, "pin workflow run", err)
	}
	out := &WorkflowRunPinOutput{}
	out.Body.Pinned = pinned
	return out, nil
}

// pinnedRuns is which of ids the caller pinned; empty without a signed-in person.
func (a *WorkflowRunAPI) pinnedRuns(ctx context.Context, ids []pgtype.UUID) (map[string]bool, error) {
	out := map[string]bool{}
	s, ok := SessionFromContext(ctx)
	if !ok || len(ids) == 0 {
		return out, nil
	}
	found, err := a.store.ListPinned(ctx, s.UserID, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range found {
		out[uuidString(id)] = true
	}
	return out, nil
}

func (s pgWorkflowRunStore) Pin(ctx context.Context, project, id pgtype.UUID, user string, pinned bool) error {
	if _, err := s.Queries.GetWorkflowRun(ctx, sqlc.GetWorkflowRunParams{ID: id, ProjectID: project}); errors.Is(err, pgx.ErrNoRows) {
		return errRunNotFound
	} else if err != nil {
		return err
	}
	if pinned {
		return s.Queries.PinWorkflowRun(ctx, sqlc.PinWorkflowRunParams{UserID: user, WorkflowRunID: id})
	}
	return s.Queries.UnpinWorkflowRun(ctx, sqlc.UnpinWorkflowRunParams{UserID: user, WorkflowRunID: id})
}

func (s pgWorkflowRunStore) ListPinned(ctx context.Context, user string, ids []pgtype.UUID) ([]pgtype.UUID, error) {
	return s.Queries.ListPinnedWorkflowRunIDs(ctx, sqlc.ListPinnedWorkflowRunIDsParams{UserID: user, Ids: ids})
}

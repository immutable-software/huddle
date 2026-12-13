package server

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// OrganizationWorkflowRunsInput is the query of GET /api/v1/workflow-runs
// (IMM-3304).
type OrganizationWorkflowRunsInput struct {
	Organization string `query:"organization" doc:"The organization, by id or slug. One that does not exist, or in which the caller may read no runs, gives an empty list."`
	Project      string `query:"project" required:"false" doc:"Only the runs of this project of the organization, by id or slug."`
	State        string `query:"state" required:"false" enum:"pending,running,waiting,finished,failed,cancelled" doc:"Only the runs in this state."`
	Limit        int    `query:"limit" required:"false" minimum:"1" maximum:"200" default:"50" doc:"At most this many runs, most recent activity first."`
	Cursor       string `query:"cursor" required:"false" doc:"The next_cursor of the previous page: only runs with older activity. An opaque value; 422 if it is not one this API returned."`
	Archived     bool   `query:"archived" required:"false" doc:"IMM-3326. true also lists the runs a project owner archived (each has archived: true). Default false: they are left out for everyone."`
	Hidden       bool   `query:"hidden" required:"false" doc:"IMM-3326. true also lists the runs the caller hid (each has hidden: true). Default false: they are left out for the caller only."`
}

// OrganizationWorkflowRun is one row of the organization's run list: the run
// and where it is, without its steps (the run's own detail has those).
type OrganizationWorkflowRun struct {
	RunID          string    `json:"run_id" format:"uuid" doc:"The run. Its detail, with the steps, is GET /projects/{project_id}/workflow-runs/{run_id}."`
	ProjectID      string    `json:"project_id" format:"uuid"`
	ProjectSlug    string    `json:"project_slug"`
	WorkflowID     string    `json:"workflow_id,omitempty" required:"false" format:"uuid" doc:"The workflow the run was started from; absent once that workflow is deleted (the run stays)."`
	WorkflowName   string    `json:"workflow_name" doc:"The workflow's name when the run started."`
	State          string    `json:"state" enum:"pending,running,waiting,finished,failed,cancelled" doc:"The run's state. waiting while an approval gate of the run waits for a person."`
	StepName       string    `json:"step_name,omitempty" required:"false" doc:"The run's current step: the newest step still open, or the last one that ran when none is. Absent for a run with no step yet."`
	StepStatus     string    `json:"step_status,omitempty" required:"false" enum:"pending,running,waiting,finished,failed,cancelled" doc:"The status of step_name; absent when it is."`
	StartedAt      time.Time `json:"started_at" doc:"When the run was stored."`
	LastActivityAt time.Time `json:"last_activity_at" doc:"The latest change of the run or of its current step."`
	Pinned         bool      `json:"pinned" doc:"Whether the caller pinned this run (PUT .../pin). Personal: another person's pins never show."`
	Hidden         bool      `json:"hidden" doc:"Whether the caller hid this run (PUT .../hide). Personal. True only when the list was asked for hidden=true."`
	Archived       bool      `json:"archived" doc:"Whether a project owner archived this run (PUT .../archive). True only when the list was asked for archived=true."`
}

// OrganizationWorkflowRunsOutput is a page of the organization's runs.
type OrganizationWorkflowRunsOutput struct {
	Body struct {
		Runs       []OrganizationWorkflowRun `json:"runs"`
		NextCursor string                    `json:"next_cursor,omitempty" required:"false" doc:"Present when there may be older runs: pass it as cursor for the next page. Absent on the last page."`
	}
}

// activityCursor is the keyset cursor of the list: the last_activity_at
// (microseconds, as Postgres keeps it) and id of the last run of a page.
func activityCursor(t time.Time, id pgtype.UUID) string {
	return strconv.FormatInt(t.UnixMicro(), 10) + "_" + uuidString(id)
}

// ListOrganizationRuns is GET /api/v1/workflow-runs?organization=. It needs a
// signed-in person only; each project of the organization is then asked for
// WorkflowRuns: Read, as the project's own run list is, and only the runs of
// the projects that say yes are read from the database. A person who may read
// runs nowhere in the organization gets an empty list, as for one that does not
// exist. An authorizer error hides that project.
func (a *WorkflowRunAPI) ListOrganizationRuns(ctx context.Context, in *OrganizationWorkflowRunsInput) (*OrganizationWorkflowRunsOutput, error) {
	actor, err := workflowActor(ctx, "read workflow runs")
	if err != nil {
		return nil, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultRunListLimit
	} else if limit > maxRunListLimit {
		limit = maxRunListLimit
	}
	p := sqlc.ListOrganizationWorkflowRunsParams{RowLimit: int32(limit) + 1, IncludeArchived: in.Archived, IncludeHidden: in.Hidden, Viewer: runViewer(ctx)}
	if in.State != "" {
		p.Status = pgtype.Text{String: in.State, Valid: true}
	}
	if in.Cursor != "" {
		var perr error
		if p.BeforeActivityAt, p.BeforeID, perr = parseRunCursor(in.Cursor); perr != nil {
			return nil, huma.Error422UnprocessableEntity("cursor is not one this API returned")
		}
	}
	out := &OrganizationWorkflowRunsOutput{}
	out.Body.Runs = []OrganizationWorkflowRun{}
	org, found, err := a.organizationByRef(ctx, in.Organization)
	if err != nil {
		return nil, err
	}
	if !found || a.may == nil {
		return out, nil
	}
	refs, err := a.store.ListOrganizationProjectRefs(ctx, org)
	if err != nil {
		return nil, a.internal(ctx, "list organization projects", err)
	}
	slugs := map[pgtype.UUID]string{}
	for _, r := range refs {
		if in.Project != "" && r.Slug != in.Project && uuidString(r.ID) != strings.ToLower(in.Project) {
			continue
		}
		if a.may(ctx, actor, r.ID, workflowRunsRead) {
			p.ProjectIds = append(p.ProjectIds, r.ID)
			slugs[r.ID] = r.Slug
		}
	}
	if len(p.ProjectIds) == 0 {
		return out, nil
	}
	rows, err := a.store.ListOrganizationWorkflowRuns(ctx, p)
	if err != nil {
		return nil, a.internal(ctx, "list organization workflow runs", err)
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		out.Body.NextCursor = activityCursor(last.LastActivityAt.Time, last.ID)
	}
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	pinned, err := a.pinnedRuns(ctx, ids)
	if err != nil {
		return nil, a.internal(ctx, "read pins", err)
	}
	hidden, err := a.hiddenRuns(ctx, ids)
	if err != nil {
		return nil, a.internal(ctx, "read hides", err)
	}
	for _, r := range rows {
		run := OrganizationWorkflowRun{
			RunID: uuidString(r.ID), ProjectID: uuidString(r.ProjectID), ProjectSlug: slugs[r.ProjectID],
			WorkflowName: r.WorkflowName, State: r.Status, StepName: r.StepName, StepStatus: r.StepStatus,
			StartedAt: r.CreatedAt.Time.UTC(), LastActivityAt: r.LastActivityAt.Time.UTC(),
			Pinned: pinned[uuidString(r.ID)], Hidden: hidden[uuidString(r.ID)], Archived: r.ArchivedAt.Valid,
		}
		if r.WorkflowID.Valid {
			run.WorkflowID = uuidString(r.WorkflowID)
		}
		out.Body.Runs = append(out.Body.Runs, run)
	}
	return out, nil
}

// organizationByRef is the id of the organization ref names (an id or a slug);
// found is false when there is none.
func (a *WorkflowRunAPI) organizationByRef(ctx context.Context, ref string) (pgtype.UUID, bool, error) {
	if id, err := parseUUID(ref); err == nil && id.Valid {
		o, err := a.store.GetOrganization(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, false, nil
		} else if err != nil {
			return pgtype.UUID{}, false, a.internal(ctx, "read organization", err)
		}
		return o.ID, true, nil
	}
	o, err := a.store.GetOrganizationBySlug(ctx, ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, false, nil
	} else if err != nil {
		return pgtype.UUID{}, false, a.internal(ctx, "read organization", err)
	}
	return o.ID, true, nil
}

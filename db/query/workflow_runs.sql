-- IMM-3034: runs of a workflow in a project. The project is the scope of a
-- run: every query that reads or changes a run names the project, so a run of
-- another project (and so of another organization) is never found through this
-- one's route. Starting names the workflow too, and finds it only when the
-- project belongs to the workflow's organization.

-- name: GetWorkflowForProject :one
-- The workflow when it belongs to the organization of the project. No rows: no
-- such project, no such workflow, or they are of different organizations.
SELECT w.* FROM workflows w
JOIN projects p ON p.organization_id = w.organization_id
WHERE w.id = sqlc.arg(workflow_id) AND p.id = sqlc.arg(project_id);

-- name: InsertWorkflowRun :one
-- Stores a pending run. No rows: the project and the workflow are not of one
-- organization (the guard is repeated here so a handler bug cannot cross it).
-- permission_mode is the mode the starter chose (IMM-3235), NULL for inherit.
INSERT INTO workflow_runs (id, project_id, workflow_id, workflow_name, inputs, snapshot, started_by, permission_mode)
SELECT sqlc.arg(id), p.id, w.id, w.name, sqlc.arg(inputs)::jsonb, sqlc.arg(snapshot)::jsonb, sqlc.arg(started_by), sqlc.narg(permission_mode)::text
FROM workflows w JOIN projects p ON p.organization_id = w.organization_id
WHERE w.id = sqlc.arg(workflow_id) AND p.id = sqlc.arg(project_id)
RETURNING *;

-- name: ListWorkflowRuns :many
-- Newest first, at most row_limit, without the snapshot (it is large and the
-- list does not show it). workflow_id and started_by NULL mean every one; statuses
-- empty means every status, else any of them. step_* are the run's current
-- execution (IMM-3304 rule): the newest one still open, else the last one that
-- ran; empty when the run has none yet. The keyset
-- cursor is the (created_at, id) of the last row of the previous page: both
-- before_* NULL is the first page. It walks workflow_runs_project_created.
-- Top runs only (IMM-3166): the child runs of sub-workflow steps are found
-- through their parent's children.
-- include_archived and include_hidden (IMM-3326): an archived run (everyone's) and one
-- the viewer hid are left out unless asked for.
SELECT r.id, r.project_id, r.workflow_id, r.workflow_name, r.status, r.inputs, r.error, r.started_by,
    r.cancelled_by, r.created_at, r.updated_at, r.finished_at,
    r.parent_run_id, r.parent_step_execution_id, r.root_run_id, r.depth, r.item_index, r.permission_mode, r.archived_at,
    (SELECT count(*) FROM workflow_run_steps g WHERE g.status = 'waiting' AND g.run_id IN (SELECT w.id FROM workflow_runs w WHERE w.id = r.id OR w.root_run_id = r.id))::int AS waiting_gates,
    COALESCE(cur.step_name, '')::text AS step_name, COALESCE(cur.status, '')::text AS step_status
FROM workflow_runs r
LEFT JOIN LATERAL (
    SELECT s.step_name, s.status
    FROM workflow_run_steps s
    WHERE s.run_id = r.id
    ORDER BY (s.status IN ('pending', 'running', 'waiting')) DESC, s.seq DESC
    LIMIT 1
) cur ON true
WHERE r.project_id = sqlc.arg(project_id)
  AND r.parent_run_id IS NULL
  AND (sqlc.arg(include_archived)::bool OR r.archived_at IS NULL)
  AND (sqlc.arg(include_hidden)::bool OR NOT EXISTS (SELECT 1 FROM workflow_run_hidden h WHERE h.user_id = sqlc.arg(viewer)::text AND h.workflow_run_id = r.id))
  AND (sqlc.narg(workflow_id)::uuid IS NULL OR r.workflow_id = sqlc.narg(workflow_id)::uuid)
  AND (COALESCE(cardinality(sqlc.arg(statuses)::text[]), 0) = 0 OR r.status = ANY(sqlc.arg(statuses)::text[]))
  AND (sqlc.narg(started_by)::text IS NULL OR r.started_by = sqlc.narg(started_by)::text)
  AND (sqlc.narg(before_created_at)::timestamptz IS NULL
       OR r.created_at < sqlc.narg(before_created_at)::timestamptz
       OR (r.created_at = sqlc.narg(before_created_at)::timestamptz AND r.id > sqlc.narg(before_id)::uuid))
ORDER BY r.created_at DESC, r.id
LIMIT sqlc.arg(row_limit);

-- name: GetWorkflowRun :one
SELECT * FROM workflow_runs
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id);

-- name: ListWorkflowRunSteps :many
-- The executions of a run in the order they ran.
SELECT s.* FROM workflow_run_steps s
WHERE s.run_id = sqlc.arg(run_id)
  AND s.run_id IN (SELECT r.id FROM workflow_runs r WHERE r.id = sqlc.arg(run_id) AND r.project_id = sqlc.arg(project_id))
ORDER BY s.seq;

-- name: CancelWorkflowRun :one
-- Cancels a run that has not finished. No rows: no such run in the project, or
-- it is already finished, failed or cancelled.
UPDATE workflow_runs SET status = 'cancelled', cancelled_by = sqlc.arg(cancelled_by),
    finished_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND status IN ('pending', 'running', 'waiting')
RETURNING *;

-- name: CancelWorkflowRunSteps :exec
-- The unfinished executions of a run that was just cancelled.
UPDATE workflow_run_steps SET status = 'cancelled', finished_at = now()
WHERE run_id = sqlc.arg(run_id) AND status IN ('pending', 'running', 'waiting')
  AND run_id IN (SELECT r.id FROM workflow_runs r WHERE r.id = sqlc.arg(run_id) AND r.project_id = sqlc.arg(project_id));

-- name: ListChildWorkflowRuns :many
-- The runs a run's sub-workflow steps started, in the order they began, without
-- their snapshots (IMM-3166). Served by workflow_runs_parent. item is a body
-- child's item (IMM-3220), cut here so a list of up to 200 children does not
-- read 64 KiB items (IMM-3241): a string item as its text cut to 500
-- characters. Any other item whose jsonb text is at most 1000 characters is
-- left whole (IMM-3240), so the handler cuts its compact JSON to 500 as before
-- (jsonb's text adds at most a space after each colon and comma, so a compact
-- form that would show whole is never cut here); a longer one is its text cut
-- to 500, as a JSON string.
SELECT r.id, r.project_id, r.workflow_id, r.workflow_name, r.status, r.inputs, r.error, r.started_by,
    r.cancelled_by, r.created_at, r.updated_at, r.finished_at,
    r.parent_run_id, r.parent_step_execution_id, r.root_run_id, r.depth, r.item_index,
    (CASE
        WHEN r.item IS NULL THEN NULL
        WHEN jsonb_typeof(r.item) = 'string' THEN to_jsonb(left(r.item #>> '{}', 500))
        WHEN length(r.item::text) <= 1000 THEN r.item
        ELSE to_jsonb(left(r.item::text, 500))
    END)::jsonb AS item
FROM workflow_runs r
WHERE r.parent_run_id = sqlc.arg(parent_run_id) AND r.project_id = sqlc.arg(project_id)
ORDER BY r.created_at, r.id;

-- name: CancelWorkflowRunTree :many
-- The child runs of a run that was just cancelled, every depth, that were still
-- open (IMM-3166): cancelled with it, by the same person.
UPDATE workflow_runs SET status = 'cancelled', cancelled_by = sqlc.arg(cancelled_by),
    finished_at = now(), updated_at = now()
WHERE root_run_id = sqlc.arg(root_run_id) AND project_id = sqlc.arg(project_id) AND status IN ('pending', 'running', 'waiting')
RETURNING id;

-- name: CancelWorkflowRunTreeSteps :exec
-- The unfinished executions of the runs of a tree that was just cancelled.
UPDATE workflow_run_steps SET status = 'cancelled', finished_at = now()
WHERE run_id IN (SELECT r.id FROM workflow_runs r WHERE r.root_run_id = sqlc.arg(root_run_id) AND r.project_id = sqlc.arg(project_id))
  AND status IN ('pending', 'running', 'waiting');

-- name: ListSessionWorkflowRuns :many
-- IMM-3173: the workflow run each of ids is a step session of, one row at most
-- per session (the newest run's latest execution that used it), for the sessions lists.
-- IMM-3181: the line is the TOP run's (a child run's step sessions group under it); the run the
-- step ran in is step_run_id. The
-- run must be in the session's own project. Whether the caller may read runs is
-- the handler's check, per project: this returns the project id to check.
-- Served by workflow_run_steps_session.
SELECT DISTINCT ON (st.session_id) st.session_id, s.project_id, top.id AS run_id, top.workflow_name,
    top.status AS run_status, st.step_name, st.seq, r.id AS step_run_id, r.workflow_name AS step_workflow_name,
    st.created_at AS step_at
FROM workflow_run_steps st
JOIN workflow_runs r ON r.id = st.run_id
JOIN workflow_runs top ON top.id = COALESCE(r.root_run_id, r.id)
JOIN sessions s ON s.id = st.session_id AND s.project_id = r.project_id
WHERE st.session_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY st.session_id, r.created_at DESC, st.seq DESC;

-- name: GetWorkflowRunStepForProject :one
-- One execution of a run of the project (IMM-3179, the answer route).
SELECT s.* FROM workflow_run_steps s
JOIN workflow_runs r ON r.id = s.run_id
WHERE s.id = sqlc.arg(id) AND s.run_id = sqlc.arg(run_id) AND r.project_id = sqlc.arg(project_id);

-- name: AnswerWorkflowGate :one
-- Answers a waiting approval gate (IMM-3179, ADR 0005 4.7). One conditional
-- UPDATE, so the first answer wins: no rows means the execution is not a waiting
-- gate of an open run of the project (the second answer, a cancel, a finished run).
UPDATE workflow_run_steps s SET status = 'finished', answer_id = sqlc.narg(answer_id), answer = sqlc.arg(answer),
    output = sqlc.arg(output)::jsonb, answered_by = sqlc.arg(answered_by), answered_at = now(), finished_at = now()
FROM workflow_runs r
WHERE s.id = sqlc.arg(id) AND s.run_id = sqlc.arg(run_id) AND r.id = s.run_id AND r.project_id = sqlc.arg(project_id)
  AND r.status IN ('pending', 'running', 'waiting') AND s.status = 'waiting' AND s.step_kind = 'approval'
RETURNING s.*;

-- name: CountWaitingGatesInTree :one
-- The approval gates waiting in a run and in every run under it, at any depth
-- (IMM-3179). Served by workflow_runs_parent.
WITH RECURSIVE tree AS (
    SELECT r.id FROM workflow_runs r WHERE r.id = sqlc.arg(run_id)
    UNION ALL
    SELECT c.id FROM workflow_runs c JOIN tree t ON c.parent_run_id = t.id
)
SELECT count(*)::int AS gates FROM workflow_run_steps g
WHERE g.status = 'waiting' AND g.run_id IN (SELECT id FROM tree);

-- name: ListOrganizationWorkflowRuns :many
-- IMM-3304: the top runs of the given projects (the ones the caller may read runs
-- in, and so of one organization: the handler picks them), newest activity
-- first, at most row_limit, without snapshot, inputs or steps. A project id not
-- in project_ids is never read, so a run of a project the caller cannot see
-- cannot appear. status NULL means every status. step_* are the run's current
-- execution (empty when the run has none yet): the newest one still open (pending, running, waiting) else the
-- last one that ran; no steps yet leaves them NULL. last_activity_at is the
-- later of the run's own change and the current execution's last change
-- (created, started, finished). The keyset cursor is the (last_activity_at, id)
-- of the last row of the previous page; both before_* NULL is the first page.
-- The execution is found by the run's (run_id, seq) key, one probe per run.
SELECT t.id, t.project_id, t.workflow_id, t.workflow_name, t.status, t.created_at, t.finished_at, t.archived_at,
    t.step_name, t.step_status, t.last_activity_at
FROM (
    SELECT r.id, r.project_id, r.workflow_id, r.workflow_name, r.status, r.created_at, r.finished_at, r.archived_at,
        COALESCE(cur.step_name, '')::text AS step_name, COALESCE(cur.status, '')::text AS step_status,
        GREATEST(r.created_at, r.updated_at, cur.created_at, cur.started_at, cur.finished_at)::timestamptz AS last_activity_at
    FROM workflow_runs r
    LEFT JOIN LATERAL (
        SELECT s.step_name, s.status, s.created_at, s.started_at, s.finished_at
        FROM workflow_run_steps s
        WHERE s.run_id = r.id
        ORDER BY (s.status IN ('pending', 'running', 'waiting')) DESC, s.seq DESC
        LIMIT 1
    ) cur ON true
    WHERE r.project_id = ANY(sqlc.arg(project_ids)::uuid[])
      AND r.parent_run_id IS NULL
      AND (sqlc.arg(include_archived)::bool OR r.archived_at IS NULL)
      AND (sqlc.arg(include_hidden)::bool OR NOT EXISTS (SELECT 1 FROM workflow_run_hidden h WHERE h.user_id = sqlc.arg(viewer)::text AND h.workflow_run_id = r.id))
      AND (sqlc.narg(status)::text IS NULL OR r.status = sqlc.narg(status)::text)
) t
WHERE (sqlc.narg(before_activity_at)::timestamptz IS NULL
       OR t.last_activity_at < sqlc.narg(before_activity_at)::timestamptz
       OR (t.last_activity_at = sqlc.narg(before_activity_at)::timestamptz AND t.id > sqlc.narg(before_id)::uuid))
ORDER BY t.last_activity_at DESC, t.id
LIMIT sqlc.arg(row_limit);

-- name: ListOrganizationProjectRefs :many
-- IMM-3304: the id and slug of each project of an organization, for the
-- organization's run list to check the caller's rights project by project.
SELECT id, slug FROM projects WHERE organization_id = sqlc.arg(organization_id) ORDER BY slug;

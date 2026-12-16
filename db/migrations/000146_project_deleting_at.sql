-- +goose Up

-- A project delete in progress, visible to every API replica (IMM-3462, epic
-- IMM-3447, docs/design/multiple-replicas.md plan row P12, finding A13). The
-- delete handler sets it before it stops the project's sessions and clears it
-- when the delete fails; a delete that finishes removes the row. A launch on
-- any replica refuses a project whose mark is set (and one that is gone), so a
-- launch on replica B during a delete on replica A cannot leave a session
-- in a deleted project. A mark older than 15 minutes is ignored (a replica that
-- died mid-delete must not lock the project for good); the read is in
-- ProjectDeleting.
ALTER TABLE projects ADD COLUMN deleting_at timestamptz;

-- The per-project and per-parent dispatch caps count live children from
-- sessions (IMM-3462). Only children are counted, and only the ones in flight,
-- so the index is partial.
CREATE INDEX sessions_live_children_project ON sessions (project_id)
    WHERE parent_session_id IS NOT NULL AND status IN ('running', 'queued');

-- +goose Down
DROP INDEX sessions_live_children_project;
ALTER TABLE projects DROP COLUMN deleting_at;

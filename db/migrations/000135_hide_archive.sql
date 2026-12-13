-- +goose Up

-- IMM-3326 (part of IMM-3129): Hide and Archive instead of Delete.
--
-- Hide is one person's: the session or run drops out of their lists and
-- nobody else's, and they can bring it back. It is the pins pattern
-- (000132): one table per kind so each foreign key is real, keyed by the
-- signed-in person's subject, dropped with the target, and the primary key
-- makes hiding twice a no-op (ON CONFLICT DO NOTHING). It is not
-- session_dismissals: that is one shared flag, only for a failed or
-- interrupted session, and it ends when the session's status changes.
CREATE TABLE session_hidden (
    user_id text NOT NULL,
    session_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT session_hidden_pkey PRIMARY KEY (user_id, session_id),
    CONSTRAINT session_hidden_session_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
);

CREATE INDEX session_hidden_session ON session_hidden (session_id);

CREATE TABLE workflow_run_hidden (
    user_id text NOT NULL,
    workflow_run_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workflow_run_hidden_pkey PRIMARY KEY (user_id, workflow_run_id),
    CONSTRAINT workflow_run_hidden_run_fkey FOREIGN KEY (workflow_run_id) REFERENCES workflow_runs(id) ON DELETE CASCADE
);

CREATE INDEX workflow_run_hidden_run ON workflow_run_hidden (workflow_run_id);

-- Archive is for everybody: an archived session or run is left out of every
-- list until it is unarchived. A session's archive is a row of its own, not
-- columns on sessions, so the many queries that return a whole session row
-- keep their shape; it is dropped with the session and one row per session
-- makes archiving twice a no-op. A run's is two columns, as it has no such
-- queries. Archiving never stops anything that is running.
CREATE TABLE session_archives (
    session_id uuid NOT NULL,
    archived_at timestamp with time zone DEFAULT now() NOT NULL,
    archived_by text NOT NULL,
    CONSTRAINT session_archives_pkey PRIMARY KEY (session_id),
    CONSTRAINT session_archives_session_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
);

ALTER TABLE workflow_runs
    ADD COLUMN archived_at timestamp with time zone,
    ADD COLUMN archived_by text,
    ADD CONSTRAINT workflow_runs_archived_check CHECK ((archived_at IS NULL) = (archived_by IS NULL));

-- +goose Down

ALTER TABLE workflow_runs
    DROP CONSTRAINT workflow_runs_archived_check,
    DROP COLUMN archived_by,
    DROP COLUMN archived_at;
DROP TABLE session_archives;
DROP TABLE workflow_run_hidden;
DROP TABLE session_hidden;

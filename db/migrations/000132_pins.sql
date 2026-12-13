-- +goose Up

-- IMM-3299 (part of IMM-3129): pins. A pin is one person's mark on a session
-- or on a workflow run, so it can be listed first for them. It is personal:
-- nobody else's pins change what a person sees, and no route reads another
-- person's. user_id is the signed-in person's subject, as in session_reads.
--
-- One table per kind keeps each foreign key real: a pin is dropped with the
-- session or the run it marks (ON DELETE CASCADE), and a run's pin with the
-- run. The primary key makes a second pin of the same thing a no-op for the
-- insert (ON CONFLICT DO NOTHING), which is what makes pinning idempotent.
-- The (session_id) and (workflow_run_id) indexes serve the cascade from the
-- other side. Whether the person may see the session or the run is decided by
-- the routes, which read the target through the same checks as a read.
CREATE TABLE session_pins (
    user_id text NOT NULL,
    session_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT session_pins_pkey PRIMARY KEY (user_id, session_id),
    CONSTRAINT session_pins_session_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
);

CREATE INDEX session_pins_session ON session_pins (session_id);

CREATE TABLE workflow_run_pins (
    user_id text NOT NULL,
    workflow_run_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT workflow_run_pins_pkey PRIMARY KEY (user_id, workflow_run_id),
    CONSTRAINT workflow_run_pins_run_fkey FOREIGN KEY (workflow_run_id) REFERENCES workflow_runs(id) ON DELETE CASCADE
);

CREATE INDEX workflow_run_pins_run ON workflow_run_pins (workflow_run_id);

-- +goose Down

DROP TABLE workflow_run_pins;
DROP TABLE session_pins;

-- +goose Up

-- IMM-3204: a session's progress gauge. An agent reporting on a long
-- objective (an epic, a goal) sets one indicator through the built-in
-- huddle_progress server's progress_set tool and clears it with
-- progress_clear; the people in the session see it as a titled gauge that
-- updates in place.
--
-- A table of its own, not columns of sessions, for the reason session_goals is
-- one. At most one row per session: a call replaces it, and clearing deletes
-- it. The shape is either discrete (done of total) or a percentage, never
-- both; the lengths and ranges are the server's (server/sessionprogress.go).
CREATE TABLE session_progress (
    session_id uuid NOT NULL,
    title text NOT NULL,
    done integer,
    total integer,
    percent integer,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT session_progress_pkey PRIMARY KEY (session_id),
    CONSTRAINT session_progress_session_fkey FOREIGN KEY (session_id) REFERENCES sessions (id) ON DELETE CASCADE,
    CONSTRAINT session_progress_title_check CHECK ((char_length(title) >= 1 AND char_length(title) <= 100)),
    CONSTRAINT session_progress_shape_check CHECK (
        (done IS NOT NULL AND total IS NOT NULL AND percent IS NULL AND done >= 0 AND total >= 1 AND done <= total)
        OR (done IS NULL AND total IS NULL AND percent IS NOT NULL AND percent >= 0 AND percent <= 100)
    )
);

-- huddle_progress is a built-in MCP server name now, so no project server may
-- take it. Refuse the migration, naming the offenders, when one already has it.
-- +goose StatementBegin
DO $$
DECLARE
    clashes text;
BEGIN
    SELECT string_agg(format('server %L (id %s)', name, id), '; ' ORDER BY id)
      INTO clashes FROM project_mcp_servers WHERE name = 'huddle_progress';
    IF clashes IS NOT NULL THEN
        RAISE EXCEPTION 'cannot reserve the built-in MCP server name huddle_progress: %. Rename or remove these servers, then migrate again. Nothing was changed.', clashes;
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE project_mcp_servers DROP CONSTRAINT IF EXISTS project_mcp_servers_name_check;
ALTER TABLE project_mcp_servers ADD CONSTRAINT project_mcp_servers_name_check
    CHECK (((name ~ '^[a-z]([a-z0-9]|_[a-z0-9])*$') AND (char_length(name) <= 20)
        AND (name <> ALL (ARRAY['huddle'::text, 'huddle_mail'::text, 'huddle_goal'::text, 'huddle_github'::text, 'huddle_slack'::text, 'huddle_google'::text, 'huddle_progress'::text]))));

-- +goose Down

ALTER TABLE project_mcp_servers DROP CONSTRAINT IF EXISTS project_mcp_servers_name_check;
ALTER TABLE project_mcp_servers ADD CONSTRAINT project_mcp_servers_name_check
    CHECK (((name ~ '^[a-z]([a-z0-9]|_[a-z0-9])*$') AND (char_length(name) <= 20)
        AND (name <> ALL (ARRAY['huddle'::text, 'huddle_mail'::text, 'huddle_goal'::text, 'huddle_github'::text, 'huddle_slack'::text, 'huddle_google'::text]))));

DROP TABLE session_progress;

-- +goose Up

-- IMM-3675: a session's Claude transcript (the .jsonl files under
-- $CLAUDE_CONFIG_DIR/projects/ on the project's sessions volume) outlives the
-- session row, and the API cannot reach that volume. This table remembers the
-- deleted sessions, so the next launch in their project asks its harness to
-- remove their transcripts (HUDDLE_TRANSCRIPT_PURGE, server/sessiontranscripts.go).
--
-- A trigger writes the row, so every delete is covered: a person's delete, the
-- child sweep (IMM-3115) and a cascade to the sub-sessions (IMM-2652). A
-- project deleted with its sessions leaves no row: its volumes go with it. A
-- row is forgotten by the launch that sent it, once it is older than the grace
-- the launch sets; the session id is never reused, so a repeated purge is safe.
CREATE TABLE session_transcript_purges (
    session_id uuid NOT NULL,
    project_id uuid NOT NULL,
    deleted_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT session_transcript_purges_pkey PRIMARY KEY (session_id)
);

-- What a launch reads and forgets, by project, oldest first.
CREATE INDEX session_transcript_purges_project_idx ON session_transcript_purges (project_id, deleted_at, session_id);

-- +goose StatementBegin
CREATE FUNCTION session_transcript_purge_track() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    -- The EXISTS is false while the project itself is being deleted: its
    -- sessions then go with it, and no purge is owed.
    INSERT INTO session_transcript_purges (session_id, project_id, deleted_at)
    SELECT OLD.id, OLD.project_id, now()
    WHERE EXISTS (SELECT 1 FROM projects WHERE id = OLD.project_id)
    ON CONFLICT (session_id) DO NOTHING;
    RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER sessions_transcript_purge
    AFTER DELETE ON sessions
    FOR EACH ROW
    EXECUTE FUNCTION session_transcript_purge_track();

-- +goose Down

DROP TRIGGER sessions_transcript_purge ON sessions;
DROP FUNCTION session_transcript_purge_track();
DROP INDEX session_transcript_purges_project_idx;
DROP TABLE session_transcript_purges;

-- +goose Up

-- IMM-3417 (epic IMM-3413): an organization admin may link an installation of
-- the GitHub App that already exists, as well as install the App anew. Both
-- flows come back through the App's Setup URL with a one-time state, so the
-- state row says which flow it is for: purpose is install (the App's install
-- page) or link (GitHub's OAuth authorize page). The callback branches on the
-- stored purpose, never on whether GitHub's redirect carries an
-- installation_id.
--
-- A link whose person can access several of the App's installations stores
-- them on the consumed state row as candidates, so the person can choose one
-- in Huddle: a JSON array of {"id", "login", "type"} objects that GitHub
-- listed for the person's own token, valid until candidates_expires_at (10
-- minutes). The user token itself is never stored. Choosing binds only an id
-- in that list, then clears it.
ALTER TABLE integration_install_states
    ADD COLUMN purpose text DEFAULT 'install'::text NOT NULL,
    ADD COLUMN candidates jsonb,
    ADD COLUMN candidates_expires_at timestamp with time zone,
    ADD CONSTRAINT integration_install_states_purpose_check CHECK ((purpose = ANY (ARRAY['install'::text, 'link'::text]))),
    ADD CONSTRAINT integration_install_states_candidates_check CHECK (((candidates IS NULL) = (candidates_expires_at IS NULL)) AND (candidates IS NULL OR jsonb_typeof(candidates) = 'array'::text));
CREATE INDEX integration_install_states_candidates_idx ON integration_install_states (organization_id, user_id)
    WHERE candidates IS NOT NULL;

-- +goose Down

DROP INDEX integration_install_states_candidates_idx;
ALTER TABLE integration_install_states
    DROP CONSTRAINT integration_install_states_candidates_check,
    DROP CONSTRAINT integration_install_states_purpose_check,
    DROP COLUMN candidates_expires_at,
    DROP COLUMN candidates,
    DROP COLUMN purpose;

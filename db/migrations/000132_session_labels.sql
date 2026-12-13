-- +goose Up

-- IMM-3301: project-scoped labels on sessions (epic IMM-3131). A label is a
-- name and a colour a project defines once, and a session carries any number
-- of them, so a list can be told apart and filtered by them.
--
-- The colour is a name from the UI's fixed tone palette (the --tone-* tokens
-- of ui/src/app.css), so no hex value is stored. The routes hold the same
-- list (server/labels.go).
--
-- A name is unique within its project, ignoring case ("Bug" and "bug" are one
-- label). The (id, project_id) key lets session_labels point at a label with
-- its project, so a session can never carry a label of another project.
CREATE TABLE labels (
    id uuid NOT NULL,
    project_id uuid NOT NULL,
    name text NOT NULL,
    color text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT labels_pkey PRIMARY KEY (id),
    CONSTRAINT labels_id_project_key UNIQUE (id, project_id),
    CONSTRAINT labels_project_fkey FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    CONSTRAINT labels_name_check CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 40),
    CONSTRAINT labels_color_check CHECK (color IN ('gray', 'blue', 'green', 'amber', 'red', 'orange', 'purple', 'teal', 'pink'))
);

CREATE UNIQUE INDEX labels_project_name ON labels (project_id, lower(name));

-- The labels on a session. Deleting a label or the session drops its rows.
-- The project is stored so the label's own (id, project_id) key can hold the
-- same-project rule. session_labels.project_id has no foreign key of its own,
-- because sessions has no UNIQUE (id, project_id) to point one at: consistency
-- with the session's project is enforced by the attach queries (AttachLabelToSessions
-- joins sessions.project_id = labels.project_id) and by the routes, not by the schema.
CREATE TABLE session_labels (
    session_id uuid NOT NULL,
    label_id uuid NOT NULL,
    project_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT session_labels_pkey PRIMARY KEY (session_id, label_id),
    CONSTRAINT session_labels_session_fkey FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE,
    CONSTRAINT session_labels_label_fkey FOREIGN KEY (label_id, project_id) REFERENCES labels(id, project_id) ON DELETE CASCADE
);

CREATE INDEX session_labels_label ON session_labels (label_id);

-- +goose Down

DROP TABLE session_labels;
DROP TABLE labels;

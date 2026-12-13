-- IMM-3301: a project's labels and the labels on its sessions. Every query
-- names the project, so an id of another project's label is no row.

-- name: ListProjectLabels :many
SELECT * FROM labels WHERE project_id = sqlc.arg(project_id) ORDER BY lower(name), id;

-- name: GetProjectLabel :one
SELECT * FROM labels WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: CreateLabel :one
-- A name the project already has (ignoring case) is a unique violation.
INSERT INTO labels (id, project_id, name, color)
VALUES (sqlc.arg(id), sqlc.arg(project_id), sqlc.arg(name), sqlc.arg(color))
RETURNING *;

-- name: UpdateLabel :one
-- A change that leaves both fields as they were keeps updated_at.
UPDATE labels SET name = sqlc.arg(name), color = sqlc.arg(color),
    updated_at = CASE WHEN name = sqlc.arg(name) AND color = sqlc.arg(color) THEN updated_at ELSE now() END
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id)
RETURNING *;

-- name: DeleteLabel :execrows
-- Its session_labels rows go with it (ON DELETE CASCADE).
DELETE FROM labels WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: AttachLabelToSessions :execrows
-- Puts the label on each listed session of the project that does not carry it
-- yet, and answers how many were new. The caller has checked the sessions.
INSERT INTO session_labels (session_id, label_id, project_id)
SELECT s.id, l.id, l.project_id
FROM labels l JOIN sessions s ON s.project_id = l.project_id
WHERE l.id = sqlc.arg(label_id) AND l.project_id = sqlc.arg(project_id) AND s.id = ANY(sqlc.arg(session_ids)::uuid[])
ON CONFLICT (session_id, label_id) DO NOTHING;

-- name: DetachLabelFromSession :execrows
DELETE FROM session_labels WHERE session_id = sqlc.arg(session_id) AND label_id = sqlc.arg(label_id) AND project_id = sqlc.arg(project_id);

-- name: ListLabelsOfSessions :many
-- The labels on each of the sessions, for a page of the session list.
SELECT sl.session_id, l.id, l.name, l.color
FROM session_labels sl JOIN labels l ON l.id = sl.label_id
WHERE sl.session_id = ANY(sqlc.arg(session_ids)::uuid[])
ORDER BY sl.session_id, lower(l.name), l.id;

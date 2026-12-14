-- +goose Up

-- IMM-3370 (epic IMM-3362, docs/design/linear-integration.md sections 4 and
-- 5): the workflow state of Linear issues a session's branch names, kept per
-- organization so a session read never calls Linear. A background fetch fills
-- a row on a miss and refreshes one older than the staleness window; the
-- webhook (IMM-3373) will keep rows current. Only workflow metadata is kept:
-- no title, description or comments (owner decision, IMM-3362).
--
-- identifier is the issue key (IMM-1234) in upper case. url is the issue's
-- link on linear.app. linear_updated_at is the issue's own updatedAt: an
-- answer older than it changes nothing, so a late fetch cannot undo a newer
-- webhook. fetched_at is when the row was last confirmed against Linear.
CREATE TABLE linear_issues (
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    identifier text NOT NULL,
    issue_id text NOT NULL,
    team_id text NOT NULL,
    state_id text NOT NULL,
    state_name text NOT NULL,
    state_type text NOT NULL,
    url text NOT NULL,
    linear_updated_at timestamptz NOT NULL,
    fetched_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, identifier),
    CONSTRAINT linear_issues_identifier CHECK (identifier ~ '^[A-Z0-9]{1,16}-[1-9][0-9]{0,8}$'),
    CONSTRAINT linear_issues_ids CHECK (issue_id <> '' AND team_id <> '' AND state_id <> ''),
    CONSTRAINT linear_issues_url CHECK (url LIKE 'https://linear.app/%')
);
CREATE INDEX linear_issues_fetched_idx ON linear_issues (fetched_at);

-- +goose Down

DROP TABLE linear_issues;

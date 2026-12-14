-- +goose Up

-- IMM-3361: when GitHub merged the pull request (the pull_request event's
-- merged_at), for the session header's merged pip. NULL until a merged event
-- carrying the time arrives, and cleared again when a later event says the
-- pull request is not merged (a reopen). Nothing is backfilled.
ALTER TABLE github_pull_requests ADD COLUMN merged_at timestamptz;

-- +goose Down

ALTER TABLE github_pull_requests DROP COLUMN merged_at;

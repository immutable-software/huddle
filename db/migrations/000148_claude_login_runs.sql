-- +goose Up

-- The Claude sign-in single flight (IMM-3464, epic IMM-3447,
-- docs/design/multiple-replicas.md plan row P14). One row per subscription
-- whose sign-in or sign-out pod is running, naming the replica that runs it
-- (owner_boot_id, the boot id of api_replicas). The row is the single flight:
-- a second start on any replica finds it and is refused, and a status or
-- cancel request on another replica is forwarded to the owner. State only:
-- the authorize URL, the code and the credential are never stored here. A
-- row whose owner has no live heartbeat is taken over by the next start and
-- cleared by the next cancel.
CREATE TABLE claude_login_runs (
    subscription_id uuid PRIMARY KEY REFERENCES user_claude_subscriptions (id) ON DELETE CASCADE,
    owner_boot_id   text NOT NULL CHECK (owner_boot_id <> ''),
    action          text NOT NULL,
    started_at      timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE claude_login_runs;

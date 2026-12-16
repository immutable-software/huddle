-- +goose Up

-- The replica registry (IMM-3450, epic IMM-3447, docs/design/multiple-replicas.md
-- section 2 part 1a and plan row P1). One row per live API process, keyed by a
-- boot id the process draws at start. The process upserts its row every 10
-- seconds and deletes it on a clean stop; a replica whose heartbeat_at is
-- older than 30 seconds is dead (the database clock decides, never a pod's).
-- address is where another replica reaches this one; it stays empty until the
-- forwarding work (P5) fills it.
CREATE TABLE api_replicas (
    boot_id      text PRIMARY KEY CHECK (boot_id <> ''),
    pod_name     text NOT NULL DEFAULT '',
    pod_ip       text NOT NULL DEFAULT '',
    address      text NOT NULL DEFAULT '',
    started_at   timestamptz NOT NULL DEFAULT now(),
    heartbeat_at timestamptz NOT NULL DEFAULT now()
);

-- Who runs a session or a workflow run, stamped at the claim. Plain text with
-- no foreign key: a dead replica's row is deleted by a sweep or never was (a
-- crash), and the stamp must survive that, so "owner not in api_replicas or
-- stale" reads as "owner dead". NULL: never claimed since this column existed.
ALTER TABLE sessions ADD COLUMN owner_boot_id text;
ALTER TABLE workflow_runs ADD COLUMN owner_boot_id text;

-- +goose Down
ALTER TABLE workflow_runs DROP COLUMN owner_boot_id;
ALTER TABLE sessions DROP COLUMN owner_boot_id;
DROP TABLE api_replicas;

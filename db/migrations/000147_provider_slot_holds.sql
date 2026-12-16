-- +goose Up

-- Provider concurrency slots in Postgres (IMM-3461, epic IMM-3447,
-- docs/design/multiple-replicas.md plan row P11). A provider's limit is exact
-- across API replicas: a turn holds a slot while its row here has granted_at
-- set, and a row without it is a waiter. A grant runs in a transaction under
-- pg_advisory_xact_lock of the provider, so two replicas never see the same
-- free slot. Waiters are served by launch_at (launch tickets, IMM-2438) after
-- the rest, which go by requested_at. boot_id is the replica that owns the
-- turn; a sweep deletes the rows of a replica that is not alive.
CREATE TABLE provider_slot_holds (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_key text NOT NULL,
    boot_id      text NOT NULL,
    requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    launch_at    timestamptz,
    granted_at   timestamptz
);
CREATE INDEX provider_slot_holds_line ON provider_slot_holds (provider_key, granted_at, launch_at, requested_at);
CREATE INDEX provider_slot_holds_boot ON provider_slot_holds (boot_id);

-- A provider's line: its limit as last read (0: unlimited), and how many
-- grants went to waiters that are not tickets while a ticket waited.
CREATE TABLE provider_slot_lines (
    provider_key text PRIMARY KEY,
    limit_n      integer NOT NULL DEFAULT 0,
    skips        integer NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE provider_slot_lines;
DROP TABLE provider_slot_holds;

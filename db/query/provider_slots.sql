-- name: LockProviderSlots :exec
-- Serializes grants for one provider until the transaction ends.
SELECT pg_advisory_xact_lock(hashtextextended('provider-slots:' || sqlc.arg(provider_key)::text, 0));

-- name: InsertProviderSlotHold :exec
INSERT INTO provider_slot_holds (id, provider_key, boot_id, launch_at)
VALUES (sqlc.arg(id), sqlc.arg(provider_key), sqlc.arg(boot_id), sqlc.narg(launch_at));

-- name: UpsertProviderSlotLine :exec
-- A limit just read replaces the line's; a fallback only sets a new line's.
INSERT INTO provider_slot_lines (provider_key, limit_n)
VALUES (sqlc.arg(provider_key), sqlc.arg(limit_n))
ON CONFLICT (provider_key) DO UPDATE
SET limit_n = CASE WHEN sqlc.arg(authoritative)::boolean THEN EXCLUDED.limit_n ELSE provider_slot_lines.limit_n END;

-- name: GetProviderSlotLine :one
SELECT limit_n, skips FROM provider_slot_lines WHERE provider_key = sqlc.arg(provider_key);

-- name: SetProviderSlotSkips :exec
UPDATE provider_slot_lines SET skips = sqlc.arg(skips) WHERE provider_key = sqlc.arg(provider_key);

-- name: CountProviderSlotsHeld :one
SELECT count(*)::int FROM provider_slot_holds
WHERE provider_key = sqlc.arg(provider_key) AND granted_at IS NOT NULL;

-- name: CountProviderSlotsWaiting :one
SELECT count(*)::int FROM provider_slot_holds
WHERE provider_key = sqlc.arg(provider_key) AND granted_at IS NULL;

-- name: ListProviderSlotWaiters :many
-- The waiters that are not tickets, first come first served.
SELECT id FROM provider_slot_holds
WHERE provider_key = sqlc.arg(provider_key) AND granted_at IS NULL AND launch_at IS NULL
ORDER BY requested_at, id
LIMIT sqlc.arg(max_rows);

-- name: ListProviderSlotTickets :many
-- The launch tickets, by the time of the first message waiting.
SELECT id FROM provider_slot_holds
WHERE provider_key = sqlc.arg(provider_key) AND granted_at IS NULL AND launch_at IS NOT NULL
ORDER BY launch_at, requested_at, id
LIMIT sqlc.arg(max_rows);

-- name: CountProviderSlotTickets :one
SELECT count(*)::int FROM provider_slot_holds
WHERE provider_key = sqlc.arg(provider_key) AND granted_at IS NULL AND launch_at IS NOT NULL;

-- name: GrantProviderSlotHold :exec
UPDATE provider_slot_holds SET granted_at = clock_timestamp() WHERE id = sqlc.arg(id) AND granted_at IS NULL;

-- name: DeleteProviderSlotHold :one
-- Gives a slot back or leaves the line; the provider key says whose line to
-- grant on. No row (swept, or given back twice): nothing.
DELETE FROM provider_slot_holds WHERE id = sqlc.arg(id) RETURNING provider_key;

-- name: PromoteProviderSlotHold :one
-- Moves a waiter to the front of its line, as a waiter and not a ticket. It
-- reports whether the row was waiting.
WITH front AS (
    SELECT COALESCE(min(requested_at) - interval '1 microsecond', clock_timestamp()) AS at
    FROM provider_slot_holds
    WHERE provider_key = (SELECT x.provider_key FROM provider_slot_holds x WHERE x.id = sqlc.arg(id))
      AND granted_at IS NULL
), moved AS (
    UPDATE provider_slot_holds h SET launch_at = NULL, requested_at = front.at
    FROM front
    WHERE h.id = sqlc.arg(id) AND h.granted_at IS NULL
    RETURNING h.provider_key
)
SELECT provider_key FROM moved;

-- name: ListProviderSlotHolds :many
-- Which of these holds exist, and whether each is granted.
SELECT id, (granted_at IS NOT NULL)::boolean AS granted FROM provider_slot_holds
WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListProviderSlotLinePlaces :many
-- Each waiting hold's place in its provider's line (0: next), among these ids.
SELECT id, place::int AS place FROM (
    SELECT id, (row_number() OVER (
        PARTITION BY provider_key
        ORDER BY (launch_at IS NOT NULL), launch_at, requested_at, id
    ) - 1) AS place
    FROM provider_slot_holds
    WHERE granted_at IS NULL AND provider_key = ANY(sqlc.arg(keys)::text[])
) t
WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListProviderSlotBootIDs :many
SELECT DISTINCT boot_id FROM provider_slot_holds;

-- name: DeleteProviderSlotHoldsOfBoot :many
-- The holds of a replica that is gone; returns the providers they were on.
DELETE FROM provider_slot_holds WHERE boot_id = sqlc.arg(boot_id) RETURNING provider_key;

-- IMM-3450: the replica registry (docs/design/multiple-replicas.md, P1).
-- Liveness is judged on the database clock so a replica with a skewed clock
-- cannot call itself alive: a replica is dead 30 seconds after its last
-- heartbeat.

-- name: UpsertReplica :exec
-- Registers a process, and is its heartbeat: the same statement every 10
-- seconds. An existing row (the sweep, or an operator, removed none; a
-- heartbeat that raced a delete re-creates it) keeps started_at.
INSERT INTO api_replicas (boot_id, pod_name, pod_ip, address)
VALUES (sqlc.arg(boot_id), sqlc.arg(pod_name), sqlc.arg(pod_ip), sqlc.arg(address))
ON CONFLICT (boot_id) DO UPDATE
SET pod_name = EXCLUDED.pod_name, pod_ip = EXCLUDED.pod_ip, address = EXCLUDED.address, heartbeat_at = now();

-- name: DeleteReplica :execrows
-- A clean stop. 0 rows: it was not registered.
DELETE FROM api_replicas WHERE boot_id = sqlc.arg(boot_id);

-- name: ReplicaAlive :one
-- Whether a boot id has a heartbeat younger than 30 seconds.
SELECT EXISTS (
    SELECT 1 FROM api_replicas
    WHERE boot_id = sqlc.arg(boot_id) AND heartbeat_at > now() - interval '30 seconds'
);

-- name: ListLiveReplicas :many
-- Every replica with a heartbeat younger than 30 seconds, oldest first.
SELECT boot_id, pod_name, pod_ip, address, started_at, heartbeat_at
FROM api_replicas
WHERE heartbeat_at > now() - interval '30 seconds'
ORDER BY started_at, boot_id;

-- name: DeleteDeadReplicas :execrows
-- IMM-3455: prunes the rows of replicas that died without a clean stop. A
-- row is kept for ten minutes past its last heartbeat (an operator can see
-- what died); a missing row reads as dead anyway, so pruning changes no
-- liveness answer.
DELETE FROM api_replicas WHERE heartbeat_at < now() - interval '10 minutes';

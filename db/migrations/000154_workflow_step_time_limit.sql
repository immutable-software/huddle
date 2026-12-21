-- +goose Up

-- IMM-3530: an optional time limit on one execution of a step, in seconds.
-- Null (every existing step) is no limit, as before. An execution that runs
-- past its limit fails: a prompt step's session is stopped, a sub_workflow or
-- for_each step's child runs are cancelled. The deadline is the execution's
-- started_at plus the limit, so it is derived from stored times and survives
-- an API restart or a takeover by another replica. 60 seconds is the least
-- (a step's session needs most of a minute to get a pod), 86400 (24 hours)
-- the most (a hung step should not hold a run for days). The step route
-- returns 422 outside that range and on approval and join steps.
ALTER TABLE workflow_steps
    ADD COLUMN time_limit integer,
    ADD CONSTRAINT workflow_steps_time_limit_check CHECK (time_limit IS NULL OR time_limit BETWEEN 60 AND 86400);

-- +goose Down

ALTER TABLE workflow_steps
    DROP CONSTRAINT workflow_steps_time_limit_check,
    DROP COLUMN time_limit;

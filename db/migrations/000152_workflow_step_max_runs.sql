-- +goose Up

-- IMM-3526: how many times a step may run in one run (in one item run of a
-- for-each body, in one child run). Before this every step had the engine's
-- fixed cap of 3 (ADR 0005 section 5.6), so every existing step keeps 3. The
-- cap bounds a loop that never converges: a Repeat goes round at most as
-- many times as the lowest cap among its steps. 20 is the most a step may
-- set; the step route returns 422 outside 1 to 20.
ALTER TABLE workflow_steps
    ADD COLUMN max_runs smallint NOT NULL DEFAULT 3,
    ADD CONSTRAINT workflow_steps_max_runs_check CHECK (max_runs BETWEEN 1 AND 20);

-- +goose Down

ALTER TABLE workflow_steps
    DROP CONSTRAINT workflow_steps_max_runs_check,
    DROP COLUMN max_runs;

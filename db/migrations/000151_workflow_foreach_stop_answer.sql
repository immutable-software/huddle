-- +goose Up

-- IMM-3525: a for-each step's stop answer. When an item's run ends on this
-- answer (matched without regard to case, as answers are) no further item
-- starts, the running ones finish, the rest are recorded skipped, and the step
-- finishes normally. Empty is no stop answer, which every existing step keeps.
-- Only a for_each may have one; the step route returns 422 for one on another
-- kind. At most 50 characters, an answer label's cap.
ALTER TABLE workflow_steps
    ADD COLUMN stop_answer text NOT NULL DEFAULT '',
    ADD CONSTRAINT workflow_steps_stop_answer_check CHECK (
        stop_answer = '' OR (kind = 'for_each' AND char_length(stop_answer) <= 50 AND stop_answer = btrim(stop_answer)));

-- +goose Down

ALTER TABLE workflow_steps
    DROP CONSTRAINT workflow_steps_stop_answer_check,
    DROP COLUMN stop_answer;

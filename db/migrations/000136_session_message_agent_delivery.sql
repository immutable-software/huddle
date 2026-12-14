-- +goose Up

-- IMM-3353: a message the agent never receives.
--
-- A participant of a conversation on its owner's Claude subscription who may
-- post but may not run the model (not the owner, and the owner has not shared
-- the subscription) still sends to the chat: the message is stored and shown
-- to everyone, but it is never delivered to the harness, starts no turn and is
-- never delivered later. agent_delivery is '' for every ordinary message and
-- 'not_sent' for such a one, with agent_delivery_reason saying why
-- ('subscription_owner_only').
--
-- The check makes "never delivered" hold in the table, not only in the
-- server: a not_sent row is never queued (so neither the resume of queued
-- messages nor the sweep that resumes sessions with queued messages can
-- pick it up), and it can never be marked started (turn_id) or taken in by
-- the agent (consumed_at). Any write that tried would fail.
ALTER TABLE session_messages
    ADD COLUMN agent_delivery text NOT NULL DEFAULT '',
    ADD COLUMN agent_delivery_reason text NOT NULL DEFAULT '',
    ADD CONSTRAINT session_messages_agent_delivery_check CHECK (agent_delivery IN ('', 'not_sent')),
    ADD CONSTRAINT session_messages_not_sent_check CHECK (
        (agent_delivery = '' AND agent_delivery_reason = '')
        OR (agent_delivery = 'not_sent' AND agent_delivery_reason <> ''
            AND NOT queued AND turn_id = '' AND consumed_at IS NULL));

-- +goose Down

ALTER TABLE session_messages
    DROP CONSTRAINT session_messages_not_sent_check,
    DROP CONSTRAINT session_messages_agent_delivery_check,
    DROP COLUMN agent_delivery_reason,
    DROP COLUMN agent_delivery;

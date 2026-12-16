-- +goose Up

-- Notifications (IMM-3436, epic IMM-3435, docs/design/notifications.md
-- section 5). One row per person per thing that wants their attention.
-- user_id is the recipient's OIDC subject, as in session_participants, so it
-- has no foreign key. No titles or names are stored: they are joined at read
-- time. The unread count is the total across the person's organizations;
-- organization_id stays on the row so the panel can label it.
CREATE TABLE notifications (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         text NOT NULL CHECK (user_id <> ''),
    kind            text NOT NULL CHECK (kind <> ''),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    project_id      uuid REFERENCES projects(id) ON DELETE CASCADE,
    session_id      uuid REFERENCES sessions(id) ON DELETE CASCADE,
    actor_id        text NOT NULL DEFAULT '',
    dedupe_key      text NOT NULL,
    data            jsonb NOT NULL DEFAULT '{}',
    created_at      timestamptz NOT NULL DEFAULT now(),
    read_at         timestamptz,
    dismissed_at    timestamptz,
    resolved_at     timestamptz,
    resolution      text CHECK (resolution IN ('acted', 'withdrawn', 'expired')),
    UNIQUE (user_id, dedupe_key)
);
CREATE INDEX notifications_user_recent ON notifications (user_id, created_at DESC);
CREATE INDEX notifications_user_unread ON notifications (user_id)
    WHERE read_at IS NULL AND dismissed_at IS NULL AND resolved_at IS NULL;

-- Backfill: one unread row per open invitation, so the bell is not empty on
-- the day it ships.
INSERT INTO notifications (user_id, kind, organization_id, project_id, session_id, actor_id, dedupe_key, data, created_at)
SELECT sp.user_id, 'session_invitation', p.organization_id, s.project_id, sp.session_id, sp.invited_by,
       'invite:' || sp.session_id::text || ':' || floor(extract(epoch FROM sp.invited_at) * 1000)::bigint::text,
       CASE WHEN sp.invite_message_n IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('message_n', sp.invite_message_n) END,
       sp.invited_at
FROM session_participants sp
JOIN sessions s ON s.id = sp.session_id
JOIN projects p ON p.id = s.project_id
WHERE sp.state = 'invited'
ON CONFLICT (user_id, dedupe_key) DO NOTHING;

-- +goose Down

DROP TABLE notifications;

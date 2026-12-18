-- +goose Up

-- Editing an API token's role or permission set (IMM-3494) is audited as
-- kind token, action edit, in project_audit_events (a project token) or
-- organization_audit_events (an organization token, and an install token
-- under the install organization). The subject names the token and its role
-- and set before and after the edit, which can run past the 200 characters
-- a subject was held to, so both tables allow 2000. Never a secret.
ALTER TABLE project_audit_events DROP CONSTRAINT project_audit_events_action_check;
ALTER TABLE project_audit_events ADD CONSTRAINT project_audit_events_action_check
    CHECK ((action = ANY (ARRAY['set'::text, 'replace'::text, 'delete'::text, 'enable'::text, 'disable'::text, 'default'::text, 'invite'::text, 'join'::text, 'dismiss'::text, 'leave'::text, 'remove'::text, 'create'::text, 'revoke'::text, 'rotate'::text, 'message'::text, 'open'::text, 'close'::text, 'edit'::text])));
ALTER TABLE organization_audit_events DROP CONSTRAINT organization_audit_events_action_check;
ALTER TABLE organization_audit_events ADD CONSTRAINT organization_audit_events_action_check
    CHECK ((action = ANY (ARRAY['set'::text, 'delete'::text, 'create'::text, 'revoke'::text, 'rotate'::text, 'edit'::text])));
ALTER TABLE project_audit_events DROP CONSTRAINT project_audit_events_subject_check;
ALTER TABLE project_audit_events ADD CONSTRAINT project_audit_events_subject_check
    CHECK (((char_length(subject) >= 1) AND (char_length(subject) <= 2000)));
ALTER TABLE organization_audit_events DROP CONSTRAINT organization_audit_events_subject_check;
ALTER TABLE organization_audit_events ADD CONSTRAINT organization_audit_events_subject_check
    CHECK (((char_length(subject) >= 1) AND (char_length(subject) <= 2000)));

-- +goose Down

DELETE FROM project_audit_events WHERE action = 'edit';
DELETE FROM organization_audit_events WHERE action = 'edit';
UPDATE project_audit_events SET subject = left(subject, 200) WHERE char_length(subject) > 200;
UPDATE organization_audit_events SET subject = left(subject, 200) WHERE char_length(subject) > 200;
ALTER TABLE organization_audit_events DROP CONSTRAINT organization_audit_events_subject_check;
ALTER TABLE organization_audit_events ADD CONSTRAINT organization_audit_events_subject_check
    CHECK (((char_length(subject) >= 1) AND (char_length(subject) <= 200)));
ALTER TABLE project_audit_events DROP CONSTRAINT project_audit_events_subject_check;
ALTER TABLE project_audit_events ADD CONSTRAINT project_audit_events_subject_check
    CHECK (((char_length(subject) >= 1) AND (char_length(subject) <= 200)));
ALTER TABLE organization_audit_events DROP CONSTRAINT organization_audit_events_action_check;
ALTER TABLE organization_audit_events ADD CONSTRAINT organization_audit_events_action_check
    CHECK ((action = ANY (ARRAY['set'::text, 'delete'::text, 'create'::text, 'revoke'::text, 'rotate'::text])));
ALTER TABLE project_audit_events DROP CONSTRAINT project_audit_events_action_check;
ALTER TABLE project_audit_events ADD CONSTRAINT project_audit_events_action_check
    CHECK ((action = ANY (ARRAY['set'::text, 'replace'::text, 'delete'::text, 'enable'::text, 'disable'::text, 'default'::text, 'invite'::text, 'join'::text, 'dismiss'::text, 'leave'::text, 'remove'::text, 'create'::text, 'revoke'::text, 'rotate'::text, 'message'::text, 'open'::text, 'close'::text])));

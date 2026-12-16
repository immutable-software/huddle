-- +goose Up

-- Opening and closing a session shell (IMM-3407, epic IMM-3396) is audited in
-- project_audit_events as kind session_shell, action open or close. The
-- subject names the session and, on a close, the reason, the duration and the
-- byte counts. It never holds terminal input or output.
ALTER TABLE project_audit_events DROP CONSTRAINT project_audit_events_kind_check;
ALTER TABLE project_audit_events ADD CONSTRAINT project_audit_events_kind_check
    CHECK ((kind = ANY (ARRAY['secret'::text, 'egress'::text, 'image'::text, 'permission_mode'::text, 'instructions'::text, 'conversation_title'::text, 'participant'::text, 'mcp_server'::text, 'session_model'::text, 'session_image'::text, 'token'::text, 'skill'::text, 'permission_rule'::text, 'profile'::text, 'session_shell'::text])));
ALTER TABLE project_audit_events DROP CONSTRAINT project_audit_events_action_check;
ALTER TABLE project_audit_events ADD CONSTRAINT project_audit_events_action_check
    CHECK ((action = ANY (ARRAY['set'::text, 'replace'::text, 'delete'::text, 'enable'::text, 'disable'::text, 'default'::text, 'invite'::text, 'join'::text, 'dismiss'::text, 'leave'::text, 'remove'::text, 'create'::text, 'revoke'::text, 'rotate'::text, 'message'::text, 'open'::text, 'close'::text])));

-- +goose Down

DELETE FROM project_audit_events WHERE kind = 'session_shell';
ALTER TABLE project_audit_events DROP CONSTRAINT project_audit_events_action_check;
ALTER TABLE project_audit_events ADD CONSTRAINT project_audit_events_action_check
    CHECK ((action = ANY (ARRAY['set'::text, 'replace'::text, 'delete'::text, 'enable'::text, 'disable'::text, 'default'::text, 'invite'::text, 'join'::text, 'dismiss'::text, 'leave'::text, 'remove'::text, 'create'::text, 'revoke'::text, 'rotate'::text, 'message'::text])));
ALTER TABLE project_audit_events DROP CONSTRAINT project_audit_events_kind_check;
ALTER TABLE project_audit_events ADD CONSTRAINT project_audit_events_kind_check
    CHECK ((kind = ANY (ARRAY['secret'::text, 'egress'::text, 'image'::text, 'permission_mode'::text, 'instructions'::text, 'conversation_title'::text, 'participant'::text, 'mcp_server'::text, 'session_model'::text, 'session_image'::text, 'token'::text, 'skill'::text, 'permission_rule'::text, 'profile'::text])));

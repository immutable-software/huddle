-- +goose Up

-- IMM-3527 (epic IMM-3524): a prompt step's agent (its profile, provider and
-- model) may come from a run input. Each is a name, or a template such as
-- {{implementer_model}} rendered when the step runs and then checked as a
-- literal would be (docs/workflows.md, "Step agent").
--
-- provider_name and model are new; empty is "not set" (the profile's choice,
-- else the project default), as profile_name already is. The profile rule
-- keeps the profile name form for a literal and allows a template (it holds a
-- "{{"), which is checked by the step routes and rendered at the run. A
-- provider is stored by name or id, as a create takes it, and resolved when
-- the step runs. The kind-fields CHECK of 000123 adds the two columns to what
-- only a prompt step may hold.
ALTER TABLE workflow_steps
    ADD COLUMN provider_name text NOT NULL DEFAULT '',
    ADD COLUMN model text NOT NULL DEFAULT '',
    DROP CONSTRAINT workflow_steps_profile_check,
    DROP CONSTRAINT workflow_steps_kind_fields_check,
    ADD CONSTRAINT workflow_steps_profile_check CHECK (
        profile_name = ''
        OR (char_length(profile_name) <= 64 AND profile_name ~ '^[a-z0-9]+(-[a-z0-9]+)*$')
        OR (char_length(profile_name) <= 500 AND strpos(profile_name, '{{') > 0)
    ),
    ADD CONSTRAINT workflow_steps_provider_name_check CHECK (char_length(provider_name) <= 500),
    ADD CONSTRAINT workflow_steps_model_check CHECK (char_length(model) <= 500),
    ADD CONSTRAINT workflow_steps_kind_fields_check CHECK (
        (kind IN ('prompt', 'approval') OR prompt = '')
        AND (kind = 'prompt' OR (skill_name = '' AND profile_name = '' AND provider_name = '' AND model = '' AND memory_limit IS NULL AND memory_request IS NULL AND cpu_limit IS NULL))
        AND (kind IN ('sub_workflow', 'for_each') OR (call_workflow_id IS NULL AND input_map = '{}'::jsonb))
        AND (kind = 'for_each' OR (list_path = '' AND concurrency = 1))
    );

-- +goose Down

-- A templated profile has no meaning before this migration: it is cleared, so
-- the step runs on the project default, as a step with no profile does.
UPDATE workflow_steps SET profile_name = '' WHERE strpos(profile_name, '{{') > 0;
ALTER TABLE workflow_steps
    DROP CONSTRAINT workflow_steps_kind_fields_check,
    DROP CONSTRAINT workflow_steps_model_check,
    DROP CONSTRAINT workflow_steps_provider_name_check,
    DROP CONSTRAINT workflow_steps_profile_check,
    ADD CONSTRAINT workflow_steps_profile_check CHECK (profile_name = '' OR (char_length(profile_name) <= 64 AND profile_name ~ '^[a-z0-9]+(-[a-z0-9]+)*$')),
    ADD CONSTRAINT workflow_steps_kind_fields_check CHECK (
        (kind IN ('prompt', 'approval') OR prompt = '')
        AND (kind = 'prompt' OR (skill_name = '' AND profile_name = '' AND memory_limit IS NULL AND memory_request IS NULL AND cpu_limit IS NULL))
        AND (kind IN ('sub_workflow', 'for_each') OR (call_workflow_id IS NULL AND input_map = '{}'::jsonb))
        AND (kind = 'for_each' OR (list_path = '' AND concurrency = 1))
    ),
    DROP COLUMN model,
    DROP COLUMN provider_name;

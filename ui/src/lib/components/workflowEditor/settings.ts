/**
 * IMM-3243: a prompt step's skill, profile and pod limits in the new editor, checked as the server checks them
 * (server/workflow_steps.go cleanStepSkill and cleanStepProfile, harness/runtime/resources.go through
 * $lib/api/resourceLimits). The server stays the authority: a limit over the install's ceiling is its 422.
 */
import { limitsSummary, validateResourceLimits, type ResourceLimits } from '$lib/api/resourceLimits';
import { NO_SETTINGS, type StepSettings } from './flow';
import { templateProblem } from './prompts';

/** The server's skills.ValidateName: 1 to 64 lowercase letters, digits and single hyphens, none at either end. */
const NAME = /^[a-z0-9]+(-[a-z0-9]+)*$/;
export const validStepName = (name: string): boolean => name.length <= 64 && NAME.test(name);

/** The server's 422 for a skill or profile name it refuses, word for word. */
export const SKILL_NAME_RULE = 'skill must be a skill name: 1 to 64 lowercase letters, digits and single hyphens, or empty for none';
export const PROFILE_NAME_RULE = 'profile must be a profile name: 1 to 64 lowercase letters, digits and single hyphens, or empty for the project default';

/** The warning when a step names both: the server saves it, but a profiled session is offered no skills, so its run fails. */
export const SKILL_AND_PROFILE =
	'A step with both a profile and a skill fails when it runs: a profiled session is offered no skills. Clear one of them.';

/**
 * IMM-3527: a step's profile, provider and model may each be a template such as `{{implementer_model}}`, rendered from
 * the run's inputs and earlier outputs when the step runs, as server/workflow_step_agent.go takes them: a template (it
 * holds `{{`) of at most 500 characters that is well formed; else a literal by its rule. A model tag (`tag:<name>`,
 * IMM-3520) is refused until tags exist.
 */
export const isAgentTemplate = (v: string): boolean => v.includes('{{');
export const MAX_AGENT_TEMPLATE = 500;
export const MAX_PROVIDER_NAME = 100;
export const MAX_MODEL_NAME = 200;
export const MODEL_TAG_PREFIX = 'tag:';

/** IMM-3527: the problem with one agent value in the person's words, or null. */
export function agentValueProblem(field: 'profile' | 'provider' | 'model', v: string): string | null {
	if (v === '') return null;
	const label = field === 'profile' ? 'The profile' : field === 'provider' ? 'The provider' : 'The model';
	if (isAgentTemplate(v)) {
		if (Array.from(v).length > MAX_AGENT_TEMPLATE) return `${label} is a template of more than ${MAX_AGENT_TEMPLATE} characters.`;
		const why = templateProblem(v);
		return why ? `${label} ${why}.` : null;
	}
	switch (field) {
		case 'profile':
			return validStepName(v) ? null : 'A profile name is 1 to 64 lowercase letters, digits and single hyphens.';
		case 'provider':
			// eslint-disable-next-line no-control-regex
			return Array.from(v).length > MAX_PROVIDER_NAME || /[\u0000-\u001f\u007f]/.test(v) ? `A provider is named in at most ${MAX_PROVIDER_NAME} characters.` : null;
		case 'model':
			if (v.startsWith(MODEL_TAG_PREFIX)) return 'Model tags are not available yet: name a model.';
			// eslint-disable-next-line no-control-regex
			return Array.from(v).length > MAX_MODEL_NAME || /[\u0000-\u001f\u007f]/.test(v) ? `A model is named in at most ${MAX_MODEL_NAME} characters.` : null;
	}
}

/** The settings trimmed, as the server stores them. */
export const trimSettings = (s: StepSettings): StepSettings => ({
	skill: s.skill.trim(),
	profile: s.profile.trim(),
	provider: (s.provider ?? '').trim(),
	model: (s.model ?? '').trim(),
	memory_limit: s.memory_limit.trim(),
	memory_request: s.memory_request.trim(),
	cpu_limit: s.cpu_limit.trim()
});

/** The first problem with a step's settings in the person's words, or null. `ceiling` is the install's, when readable. */
export function settingsProblem(s: StepSettings, ceiling?: ResourceLimits | null): string | null {
	const t = trimSettings(s);
	if (t.skill !== '' && !validStepName(t.skill)) return 'A skill name is 1 to 64 lowercase letters, digits and single hyphens.';
	for (const f of ['profile', 'provider', 'model'] as const) {
		const why = agentValueProblem(f, t[f]);
		if (why) return why;
	}
	if (t.provider !== '' && t.model === '') return 'A provider needs a model: a model on one provider says nothing about another.';
	return validateResourceLimits(t, ceiling);
}

/** Whether any setting is set. */
export const hasSettings = (s: StepSettings | undefined): boolean => !!s && Object.values(trimSettings(s)).some((v) => v !== '');

/** The card's one-line summary, such as "skill: review · 4Gi / 2 CPU", or '' when nothing is set. */
export function settingsSummary(s: StepSettings | undefined): string {
	const t = trimSettings({ ...NO_SETTINGS, ...(s ?? {}) });
	return [t.skill && `skill: ${t.skill}`, t.profile && `profile: ${t.profile}`, t.provider && `provider: ${t.provider}`, t.model && `model: ${t.model}`, limitsSummary(t)]
		.filter((x) => !!x)
		.join(' · ');
}

/** IMM-3243: one picker's names as NamePicker takes them. */
export type NameState = { names: string[]; complete: boolean; status: 'loading' | 'ready' | 'unknown' | 'error' };

/**
 * IMM-3243: what the page gives a step's Settings panel through the STEP_OPTIONS context: the skill and profile names
 * (loaded once, when a panel first asks) and the install's resource ceiling when this person may read it. Without it
 * (a card on its own) the pickers offer None and Other only.
 */
export interface StepOptions {
	skills: () => NameState;
	profiles: () => NameState;
	ceiling: () => ResourceLimits | null;
	load: () => void;
}

export const STEP_OPTIONS = Symbol('IMM-3243 step options');

export const NO_NAMES: NameState = { names: [], complete: false, status: 'unknown' };

import { describe, it, expect, vi, afterEach } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import type { ValueOption } from '$lib/workflowValues';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import EditorStepPanel from './EditorStepPanel.svelte';
import { NO_SETTINGS, settingsOf, steps as flowSteps, updateStep, type Flow, type StepNode, type StepSettings } from './flow';
import { PROMPT_HELP, type PromptHelp } from './prompts';
import { applyPlan, fromServer, planSave, type Op } from './serverFlow';
import { agentValueProblem, settingsProblem, settingsSummary, STEP_OPTIONS, type StepOptions } from './settings';

// IMM-3527: a prompt step's profile, provider and model may each be a template over the run's inputs and earlier
// outputs, such as {{implementer_model}}; checked as the server checks them, saved, and edited in the Settings panel.

describe('agent values (IMM-3527)', () => {
	it('takes a literal by its rule and a template when it is well formed', () => {
		expect(agentValueProblem('profile', 'coder')).toBeNull();
		expect(agentValueProblem('profile', '{{reviewer_profile}}')).toBeNull();
		expect(agentValueProblem('profile', 'Big Coder')).toMatch(/profile name is 1 to 64/);
		expect(agentValueProblem('model', 'qwen3:8b')).toBeNull();
		expect(agentValueProblem('model', '{{implementer_model}}')).toBeNull();
		expect(agentValueProblem('model', '{{steps.plan.output.model}}')).toBeNull();
		expect(agentValueProblem('model', '{{implementer_model')).toMatch(/^The model has a \{\{ that is never closed/);
		expect(agentValueProblem('model', 'tag:coder')).toMatch(/Model tags are not available yet/);
		expect(agentValueProblem('model', 'm'.repeat(201))).toMatch(/at most 200/);
		expect(agentValueProblem('provider', 'Local GPU')).toBeNull();
		expect(agentValueProblem('provider', 'p'.repeat(101))).toMatch(/at most 100/);
		expect(agentValueProblem('provider', `{{a}}${'x'.repeat(500)}`)).toMatch(/more than 500/);
	});

	it('needs a model beside a provider, and sums the agent up on the card', () => {
		expect(settingsProblem({ ...NO_SETTINGS, provider: 'local' })).toMatch(/A provider needs a model/);
		expect(settingsProblem({ ...NO_SETTINGS, provider: 'local', model: '{{implementer_model}}' })).toBeNull();
		expect(settingsSummary({ ...NO_SETTINGS, profile: '{{p}}', model: '{{implementer_model}}' })).toBe('profile: {{p}} · model: {{implementer_model}}');
	});
});

function step(id: string, position: number, extra: Partial<WorkflowStep> = {}): WorkflowStep {
	return { id, name: id.toUpperCase(), prompt: `do ${id}`, position, kind: 'prompt', answers: [], output_fields: [], parent_step_id: null, ...extra } as WorkflowStep;
}
const chain = [{ id: 'l1', from_step_id: 'a', to_step_id: 'b', answer_id: null }] as WorkflowStepLink[];
const withSettings = (flow: Flow, id: string, change: Partial<StepSettings>) => updateStep(flow, id, { settings: { ...settingsOf(flowSteps(flow).find((s) => s.id === id)!), ...change } });
const opsOf = (plan: ReturnType<typeof planSave>): Op[] => {
	if ('problem' in plan) throw new Error(plan.problem);
	return plan.ops;
};

describe('saving the agent (IMM-3527)', () => {
	it('loads, patches only what changed, and round trips on the fake server', async () => {
		const steps = [step('a', 0, { profile: '{{reviewer_profile}}' }), step('b', 1)];
		const server = workflowStepsServer(steps, chain);
		const { flow, ids } = fromServer(steps, chain);
		const saved = { steps, links: chain };
		expect(flowSteps(flow)[0].settings).toEqual({ ...NO_SETTINGS, profile: '{{reviewer_profile}}' });
		expect(planSave(flow, saved, ids)).toEqual({ ops: [] });
		const next = withSettings(flow, 'b', { provider: 'Local GPU', model: '{{implementer_model}}' });
		const ops = opsOf(planSave(next, saved, ids));
		expect(ops).toEqual([{ op: 'patch', stepId: 'b', body: { provider: 'Local GPU', model: '{{implementer_model}}' }, fieldNames: [] }]);
		await applyPlan(ops, saved, ids, server.steps, server.links);
		expect(server.state().steps[1]).toMatchObject({ provider: 'Local GPU', model: '{{implementer_model}}' });
		const again = fromServer(server.state().steps, server.state().links);
		expect(flowSteps(again.flow)[1].settings).toEqual({ ...NO_SETTINGS, provider: 'Local GPU', model: '{{implementer_model}}' });
	});

	it('pauses saving on a provider with no model, naming the step', () => {
		const steps = [step('a', 0), step('b', 1)];
		const { flow, ids } = fromServer(steps, chain);
		expect(planSave(withSettings(flow, 'a', { provider: 'local' }), { steps, links: chain }, ids)).toEqual({
			problem: '“A”: A provider needs a model: a model on one provider says nothing about another.'
		});
	});

	it('the fake server refuses what the server refuses', async () => {
		const server = workflowStepsServer([step('a', 0)], []);
		const refused = (detail: RegExp) => ({ status: 422, problem: { detail: expect.stringMatching(detail) } });
		await expect(server.steps.patch('a', { model: 'tag:coder' })).rejects.toMatchObject(refused(/model tags are not available yet/));
		await expect(server.steps.patch('a', { provider: 'local' })).rejects.toMatchObject(refused(/model is required when provider is given/));
		await expect(server.steps.patch('a', { model: '{{implementer_model' })).rejects.toMatchObject(refused(/not a well-formed template/));
		await expect(server.steps.create({ name: 'J', kind: 'join', model: 'm' })).rejects.toMatchObject(refused(/a join step has no model/));
		await expect(server.steps.patch('a', { profile: '{{p}}', provider: '{{q}}', model: '{{r}}' })).resolves.toMatchObject({ profile: '{{p}}', provider: '{{q}}', model: '{{r}}' });
	});
});

const plan: StepNode = { id: 's1', title: 'Plan', prompt: 'do it', outcomes: [] };
const values: ValueOption[] = [
	{ path: 'implementer_model', group: 'Workflow inputs', label: 'Implementer model', type: 'text', source: 'input' },
	{ path: 'reviewer_profile', group: 'Workflow inputs', label: 'Reviewer profile', type: 'text', source: 'input' }
];

function setup(step: StepNode = plan) {
	const onchange = vi.fn();
	const options: StepOptions = {
		skills: () => ({ names: [], complete: true, status: 'ready' }),
		profiles: () => ({ names: ['coder'], complete: true, status: 'ready' }),
		ceiling: () => null,
		load: vi.fn()
	};
	const help: PromptHelp = { values: () => values, inputCount: () => values.length };
	const context = new Map<unknown, unknown>([
		[STEP_OPTIONS, options],
		[PROMPT_HELP, help]
	]);
	render(EditorStepPanel, { props: { step, flow: { rows: [{ id: 'r0', steps: [step] }] }, onchange, ondelete: vi.fn(), onclose: vi.fn() }, context });
	return { onchange };
}
/** IMM-3610: the step panel shows a prompt step's Settings without a menu to open them. */
async function open() {
	return screen.getByRole('group', { name: 'Settings of Plan' });
}
const changed = (onchange: ReturnType<typeof vi.fn>): StepSettings => onchange.mock.calls.at(-1)![0].settings;

describe('Settings panel agent (IMM-3527)', () => {
	afterEach(cleanup);

	it('shows a templated model as chips, and Name turns it back into a name, clearing it', async () => {
		const { onchange } = setup({ ...plan, settings: { ...NO_SETTINGS, model: '{{implementer_model}}' } });
		const panel = await open();
		const field = within(panel).getByRole('button', { name: /^Model: \{\{implementer_model\}\}\. Edit$/ });
		const chip = field.querySelector('.chip');
		expect(chip?.textContent).toBe('{{implementer_model}}');
		expect(chip?.getAttribute('data-kind')).toBe('input');
		await fireEvent.click(within(panel).getByTestId('settings-model-name'));
		expect(changed(onchange).model).toBe('');
		expect((within(panel).getByLabelText('Model') as HTMLInputElement).tagName).toBe('INPUT');
	});

	it('From a value turns the profile picker into a template field that saves what is written', async () => {
		const { onchange } = setup();
		const panel = await open();
		expect(within(panel).getByLabelText('Profile').tagName).toBe('SELECT');
		await fireEvent.click(within(panel).getByRole('button', { name: 'Profile: from a value of the run' }));
		await fireEvent.click(within(panel).getByRole('button', { name: /^Profile: Not set: the project default\. Edit$/ }));
		const area = panel.querySelector('textarea#settings-s1-profile') as HTMLTextAreaElement;
		expect(area).not.toBeNull();
		await fireEvent.input(area, { target: { value: '{{reviewer_profile}}' } });
		await fireEvent.keyDown(area, { key: 'Enter' });
		expect(changed(onchange).profile).toBe('{{reviewer_profile}}');
	});

	it('saves a typed provider and model, and says a provider alone is not saved', async () => {
		const { onchange } = setup();
		const panel = await open();
		const provider = within(panel).getByLabelText('Provider');
		await fireEvent.input(provider, { target: { value: 'Local GPU' } });
		await fireEvent.change(provider);
		expect(onchange).not.toHaveBeenCalled();
		expect(within(panel).getByTestId('settings-error').textContent).toMatch(/A provider needs a model/);
		const model = within(panel).getByLabelText('Model');
		await fireEvent.input(model, { target: { value: 'qwen3:8b' } });
		await fireEvent.change(model);
		expect(changed(onchange)).toMatchObject({ provider: 'Local GPU', model: 'qwen3:8b' });
	});
});

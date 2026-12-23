import { describe, it, expect, vi, afterEach } from 'vitest';
import { cleanup, fireEvent, screen, within } from '@testing-library/svelte';
import { renderOpen as render } from '$lib/testing/openValues';
import EditorStepPanel from './EditorStepPanel.svelte';
import type { Flow, StepNode } from './flow';
import { PROMPT_HELP, type PromptHelp } from './prompts';
import type { ValueOption } from '$lib/workflowValues';

// IMM-3230 (moved from StepCard.test.ts, IMM-3610): an approval gate's answers, shared fields and shown outputs, now
// edited in the step panel, with each change re-rendered as the page would.

const values: ValueOption[] = [
	{ path: 'issue', group: 'Workflow inputs', label: 'Issue', type: 'text', source: 'input' },
	{ path: 'steps.build.answer', group: 'Build', label: 'Answer chosen', type: 'text', source: 'step' },
	{ path: 'steps.build.output.url', group: 'Build', label: 'URL', type: 'text', source: 'step' }
];
const gate = (extra: Partial<StepNode> = {}): StepNode => ({
	id: 'g1',
	title: 'Sign off',
	prompt: 'Ship {{issue}}?',
	kind: 'approval',
	outcomes: [
		{ id: 'o1', label: 'Approve', fields: [] },
		{ id: 'o2', label: 'Request changes', fields: [] }
	],
	showOutputs: [],
	gateFields: [],
	...extra
});
const flowOf = (s: StepNode): Flow => ({ rows: [{ id: 'r0', steps: [s] }] });

function mount(s: StepNode = gate(), extra: { readonly?: boolean; saved?: Record<string, string> } = {}) {
	let current = s;
	const onchange = vi.fn();
	const help: PromptHelp = { values: () => values, inputCount: () => 1, savedName: (id) => extra.saved?.[id] };
	const props = () => ({ step: current, flow: flowOf(current), onchange, ondelete: vi.fn(), onclose: vi.fn(), readonly: extra.readonly });
	const view = render(EditorStepPanel, { props: props(), context: new Map([[PROMPT_HELP, help]]) });
	onchange.mockImplementation((change: Partial<StepNode>) => {
		current = { ...current, ...change };
		void view.rerender(props());
	});
	return { onchange, now: () => current };
}

describe('EditorStepPanel: an approval gate (IMM-3230)', () => {
	afterEach(cleanup);

	it('reads as an Approval: its glyph and label', () => {
		mount();
		const kind = screen.getByTestId('collapsed-kind');
		expect(kind.dataset.kind).toBe('approval');
		expect(kind.textContent?.trim()).toBe('Approval');
		expect(kind.querySelector('svg')).toBeTruthy();
	});

	it('shows its answers, adds one, and keeps the last: it has no remove', async () => {
		const { onchange, now } = mount();
		const answers = screen.getByRole('region', { name: 'Answers' });
		expect(within(answers).getAllByTestId('outcome').map((o) => o.getAttribute('aria-label'))).toEqual(['Answer Approve', 'Answer Request changes']);
		// IMM-3230: no field under an answer: a gate's fields are shared.
		expect(within(answers).queryByRole('button', { name: /Add a field/ })).toBeNull();
		await fireEvent.click(within(answers).getByRole('button', { name: 'Remove answer Request changes' }));
		expect(now().outcomes.map((o) => o.label)).toEqual(['Approve']);
		expect(within(screen.getByRole('region', { name: 'Answers' })).queryByRole('button', { name: /Remove answer/ })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Add an answer to Sign off' }));
		const name = await screen.findByRole('textbox', { name: 'Answer name' });
		await fireEvent.input(name, { target: { value: 'Hold' } });
		await fireEvent.keyDown(name, { key: 'Enter' });
		expect(now().outcomes.map((o) => o.label)).toEqual(['Approve', 'Hold']);
		expect(onchange.mock.calls.some(([, unnamed]) => unnamed === 'add')).toBe(true);
	});

	it('keeps its fields on the gate, not under an answer, and refuses Comment with the reason shown', async () => {
		const { now } = mount(gate({ gateFields: [{ id: 'f1', label: 'Risk', type: 'text' }] }));
		expect(screen.queryByRole('button', { name: 'Remove all outputs of Sign off' })).toBeNull();
		expect(screen.getAllByTestId('output-field')).toHaveLength(1);
		await fireEvent.click(screen.getByRole('button', { name: 'Edit field: Risk, Text' }));
		const name = await screen.findByRole('textbox', { name: 'Field name' });
		await fireEvent.input(name, { target: { value: 'Comment' } });
		await fireEvent.keyDown(name, { key: 'Enter' });
		expect(screen.getByRole('alert').textContent).toMatch(/already keeps the person’s comment/);
		expect(name.getAttribute('aria-invalid')).toBe('true');
		await fireEvent.input(name, { target: { value: 'Impact' } });
		await fireEvent.keyDown(name, { key: 'Enter' });
		expect(now().gateFields!.map((f) => f.label)).toEqual(['Impact']);
		expect(now().outcomes.every((o) => o.fields.length === 0)).toBe(true);
	});

	it('checks a saved field’s saved name, not its label: notes relabelled Comment is kept', async () => {
		const { now } = mount(gate({ gateFields: [{ id: 'f1', label: 'Notes', type: 'text' }] }), { saved: { f1: 'notes' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Edit field: Notes, Text' }));
		const name = await screen.findByRole('textbox', { name: 'Field name' });
		await fireEvent.input(name, { target: { value: 'Comment' } });
		await fireEvent.keyDown(name, { key: 'Enter' });
		expect(screen.queryByRole('alert')).toBeNull();
		expect(now().gateFields!.map((f) => f.label)).toEqual(['Comment']);
	});

	it('picks an output to show from the earlier steps’ outputs, or takes a typed one it checks, and removes one', async () => {
		const { now } = mount();
		const pick = screen.getByRole('combobox', { name: 'Pick an output to show' }) as HTMLSelectElement;
		// IMM-3230: only outputs: a step's answer is not one.
		expect([...pick.options].map((o) => o.value)).toEqual(['', 'steps.build.output.url']);
		await fireEvent.change(pick, { target: { value: 'steps.build.output.url' } });
		expect(now().showOutputs).toEqual(['steps.build.output.url']);
		expect(within(screen.getByTestId('gate-shown')).getByText('steps.build.output.url')).toBeTruthy();

		const path = screen.getByRole('textbox', { name: 'Output path to show' });
		await fireEvent.input(path, { target: { value: 'steps.build.answer' } });
		await fireEvent.keyDown(path, { key: 'Enter' });
		expect(screen.getByRole('alert').textContent).toMatch(/earlier output/);
		await fireEvent.input(path, { target: { value: 'steps.lint.output' } });
		await fireEvent.keyDown(path, { key: 'Enter' });
		expect(now().showOutputs).toEqual(['steps.build.output.url', 'steps.lint.output']);

		await fireEvent.click(screen.getByRole('button', { name: 'Stop showing steps.build.output.url' }));
		expect(now().showOutputs).toEqual(['steps.lint.output']);
	});

	it('offers no more outputs to show once it shows 10', () => {
		mount(gate({ showOutputs: Array.from({ length: 10 }, (_, i) => `steps.s${i}.output`) }));
		expect(screen.queryByRole('textbox', { name: 'Output path to show' })).toBeNull();
		expect(screen.queryByRole('combobox', { name: 'Pick an output to show' })).toBeNull();
	});

	it('read-only shows its message, outputs, fields and answers with nothing to edit', () => {
		mount(gate({ showOutputs: ['steps.build.output.url'], gateFields: [{ id: 'f1', label: 'Risk', type: 'number' }] }), { readonly: true });
		expect(screen.getByTestId('collapsed-kind').textContent?.trim()).toBe('Approval');
		expect(screen.getByTestId('gate-shown').textContent).toContain('steps.build.output.url');
		expect(screen.getByRole('region', { name: 'Answers' }).textContent).toContain('Request changes');
		expect(screen.getByText('Risk')).toBeTruthy();
		expect(screen.queryByRole('textbox', { name: 'Output path to show' })).toBeNull();
		expect(screen.queryByRole('button', { name: '+ Field' })).toBeNull();
		expect(screen.queryByRole('button', { name: /^Stop showing/ })).toBeNull();
		expect(screen.queryByRole('button', { name: /^Add an answer/ })).toBeNull();
	});
});

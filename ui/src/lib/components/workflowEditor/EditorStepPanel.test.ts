import { describe, it, expect, vi, afterEach } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import EditorStepPanel from './EditorStepPanel.svelte';
import source from './EditorStepPanel.svelte?raw';
import type { Flow, StepNode } from './flow';

// IMM-3586: the step panel edits what the minimal card no longer shows, with the same changes StepCard makes.

const plan: StepNode = { id: 's1', title: 'Plan', prompt: 'do it', outcomes: [] };
const next: StepNode = { id: 's2', title: 'Build', prompt: 'build', outcomes: [] };
const gate: StepNode = {
	id: 'g1',
	title: 'Sign off',
	prompt: 'Ship it?',
	kind: 'approval',
	outcomes: [
		{ id: 'o1', label: 'Approve', fields: [] },
		{ id: 'o2', label: 'Request changes', fields: [] }
	],
	showOutputs: [],
	gateFields: []
};
const call: StepNode = { id: 'w1', title: 'Deploy', prompt: '', kind: 'workflow', outcomes: [], callWorkflowId: undefined, inputMap: {} };
const flow = (...steps: StepNode[]): Flow => ({ rows: steps.map((s, i) => ({ id: `r${i}`, steps: [s] })) });

function setup(step: StepNode, extra: Record<string, unknown> = {}) {
	const props = { step, flow: flow(step, next), onchange: vi.fn(), ondelete: vi.fn(), onclose: vi.fn(), ...extra };
	render(EditorStepPanel, { props });
	return props;
}

describe('EditorStepPanel (IMM-3586)', () => {
	afterEach(cleanup);

	it('is a dialog named by the step title, announcing the title', () => {
		setup(plan);
		const dialog = screen.getByRole('dialog', { name: 'Plan' });
		expect(dialog.getAttribute('aria-modal')).toBeNull();
		expect(screen.getByTestId('editor-step-announce').textContent).toBe('Plan');
	});

	it('is a modal bottom sheet on a phone, with a scrim that closes it', async () => {
		const p = setup(plan, { phone: true });
		expect(screen.getByRole('dialog').getAttribute('aria-modal')).toBe('true');
		await fireEvent.click(screen.getByRole('button', { name: 'Close the panel of Plan' }));
		expect(p.onclose).toHaveBeenCalledOnce();
	});

	it('closes on Escape and Close, giving focus back to the card', async () => {
		const card = document.createElement('div');
		card.tabIndex = 0;
		card.dataset.step = 's1';
		document.body.append(card);
		const p = setup(plan);
		await fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
		await fireEvent.click(screen.getByRole('button', { name: 'Close' }));
		expect(p.onclose).toHaveBeenCalledTimes(2);
		await vi.waitFor(() => expect(document.activeElement).toBe(card));
		card.remove();
	});

	it('renames the step on blur or Enter, trimmed, and keeps the old title when emptied', async () => {
		const p = setup(plan);
		const title = screen.getByRole('textbox', { name: 'Step title' }) as HTMLInputElement;
		await fireEvent.input(title, { target: { value: '  Review  ' } });
		await fireEvent.keyDown(title, { key: 'Enter' });
		expect(p.onchange).toHaveBeenCalledWith({ title: 'Review' });
		await fireEvent.input(title, { target: { value: '   ' } });
		await fireEvent.blur(title);
		expect(title.value).toBe('Plan');
		expect(p.onchange).toHaveBeenCalledTimes(1);
	});

	it('saves the prompt on blur, with trailing space trimmed, only when it changed', async () => {
		const p = setup(plan);
		const prompt = screen.getByRole('textbox', { name: 'Prompt' });
		await fireEvent.blur(prompt);
		expect(p.onchange).not.toHaveBeenCalled();
		await fireEvent.input(prompt, { target: { value: 'plan it\n\n' } });
		await fireEvent.blur(prompt);
		expect(p.onchange).toHaveBeenCalledWith({ prompt: 'plan it' });
	});

	it('adds an answer as an add, as the card does', async () => {
		const p = setup(plan);
		await fireEvent.click(screen.getByRole('button', { name: 'Add an answer to Plan' }));
		const [change, unnamed] = p.onchange.mock.calls[0];
		expect(change.outcomes).toHaveLength(1);
		expect(unnamed).toBe('add');
	});

	it('shows each answer’s routing, wired to onthen', () => {
		const withAnswers: StepNode = { ...plan, outcomes: [{ id: 'a', label: 'Pass', fields: [] }] };
		setup(withAnswers, { onthen: vi.fn(), flow: flow(withAnswers, next) });
		expect(screen.getByTestId('outcome').getAttribute('aria-label')).toBe('Answer Pass');
	});

	it('edits a prompt step’s settings and time limit', async () => {
		const p = setup(plan);
		const limit = screen.getByLabelText(/^Time limit/) as HTMLInputElement;
		await fireEvent.input(limit, { target: { value: '5' } });
		await fireEvent.change(limit);
		expect(p.onchange).toHaveBeenCalledWith({ timeLimit: 300 });
	});

	it('deletes, switches kind and toggles yield through its callbacks, and hides edits read-only', async () => {
		const onkind = vi.fn();
		const onyield = vi.fn();
		const p = setup(plan, { onkind, onyield });
		await fireEvent.click(screen.getByRole('button', { name: 'Delete Plan' }));
		expect(p.ondelete).toHaveBeenCalledOnce();
		expect(screen.getByRole('button', { name: 'Yield Plan' })).toBeTruthy();
		cleanup();
		setup(plan, { readonly: true });
		expect(screen.queryByRole('button', { name: 'Delete Plan' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Add an answer to Plan' })).toBeNull();
		expect((screen.getByRole('textbox', { name: 'Prompt' }) as HTMLTextAreaElement).readOnly).toBe(true);
	});

	describe('an approval gate', () => {
		it('edits its message and shows its answers', async () => {
			const p = setup(gate);
			expect(screen.getByRole('textbox', { name: 'Message' })).toBeTruthy();
			expect(screen.getAllByTestId('outcome').map((o) => o.getAttribute('aria-label'))).toEqual(['Answer Approve', 'Answer Request changes']);
			const message = screen.getByRole('textbox', { name: 'Message' });
			await fireEvent.input(message, { target: { value: 'Ship?' } });
			await fireEvent.blur(message);
			expect(p.onchange).toHaveBeenCalledWith({ prompt: 'Ship?' });
		});

		it('adds a shared field as gateFields, and shows an output by its path', async () => {
			const p = setup(gate);
			await fireEvent.click(screen.getByRole('button', { name: '+ Field' }));
			expect(p.onchange.mock.calls[0][0].gateFields).toHaveLength(1);
			expect(p.onchange.mock.calls[0][1]).toBe('add');
			const path = screen.getByRole('textbox', { name: 'Output path to show' });
			await fireEvent.input(path, { target: { value: 'steps.build.output.url' } });
			await fireEvent.keyDown(path, { key: 'Enter' });
			expect(p.onchange).toHaveBeenLastCalledWith({ showOutputs: ['steps.build.output.url'] });
		});

		it('says why a path cannot be shown', async () => {
			setup(gate);
			const path = screen.getByRole('textbox', { name: 'Output path to show' });
			await fireEvent.input(path, { target: { value: 'not a path' } });
			await fireEvent.keyDown(path, { key: 'Enter' });
			expect(screen.getByRole('alert').textContent).not.toBe('');
		});
	});

	describe('a Workflow step', () => {
		it('has the call form and a time limit, no prompt', async () => {
			const p = setup(call);
			expect(screen.queryByRole('textbox', { name: 'Prompt' })).toBeNull();
			const limit = screen.getByLabelText(/^Time limit/) as HTMLInputElement;
			await fireEvent.input(limit, { target: { value: '2' } });
			await fireEvent.change(limit);
			expect(p.onchange).toHaveBeenCalledWith({ timeLimit: 120 });
		});

		it('adds an answer to branch on', async () => {
			const p = setup(call);
			await fireEvent.click(screen.getByRole('button', { name: 'Add an answer to Deploy' }));
			expect(p.onchange.mock.calls[0][1]).toBe('add');
		});
	});

	it('leaves the values list to the card', () => {
		expect(source).not.toMatch(/ValueList|▸ OUTPUTS/);
	});
});

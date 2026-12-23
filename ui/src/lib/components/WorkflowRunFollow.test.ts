import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import WorkflowRunGraph from './WorkflowRunGraph.svelte';
import { clearRunViews } from './runViewState';

// IMM-3556: following a run step by step: previous, next, current; Executed only; the pass dropdown.
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
afterEach(() => {
	cleanup();
	clearRunViews();
});

const ex = (step_id: string, status: string, over: Record<string, unknown> = {}) => ({ id: step_id + over.seq, step_id, step_name: step_id, status, answer: '', error: '', seq: 0, ...over });
const plan = { id: 'plan', name: 'Plan', position: 0, prompt: 'plan', answers: [], output_fields: [{ name: 'items', label: 'Items', type: 'text_list' }] };
const inner = [
	{ id: 'in', name: 'Inner', position: 0, prompt: 'go', answers: [{ id: 'ok', label: 'ok', condition: '' }, { id: 'no', label: 'no', condition: '' }] },
	{ id: 'alt', name: 'Alternative', position: 1, prompt: '', answers: [] },
	{ id: 'fin', name: 'Finish', position: 2, prompt: '', answers: [] }
];
const body = { steps: inner, links: [{ from_step_id: 'in', answer_id: 'ok', to_step_id: 'fin' }, { from_step_id: 'in', answer_id: 'no', to_step_id: 'alt' }] };
const snap = {
	name: 'Deliver',
	description: '',
	workflow_id: 'w',
	inputs: [],
	steps: [plan, { id: 'each', name: 'Passes', kind: 'for_each', position: 1, prompt: '', answers: [], call_workflow_id: null, list_path: 'steps.plan.output.items', body }],
	links: [{ from_step_id: 'plan', to_step_id: 'each' }]
};
const childSnap = { name: 'Body', description: '', workflow_id: 'w2', inputs: [], steps: inner, links: body.links };

/** A run with `n` passes, each having run Inner (answer ok) then Finish. */
function run(n: number) {
	const ids = Array.from({ length: n }, (_, i) => `c${i + 1}`);
	const out = { answer: 'Any', output: { count: n, items: ids.map((id, i) => ({ index: i, run_id: id, status: 'finished' })) } };
	return {
		id: 'top',
		status: 'finished',
		snapshot: snap,
		steps: [ex('plan', 'finished', { seq: 0 }), ex('each', 'finished', { seq: 1, step_kind: 'for_each', output: out, id: 'e1' })],
		children: ids.map((id, i) => ({ id, parent_step_execution_id: 'e1', item_index: i, status: 'finished', workflow_name: 'Body', error: '', depth: 1 }))
	} as any;
}
const read = async (id: string) => ({ id, status: 'finished', snapshot: childSnap, steps: [ex('in', 'finished', { seq: 0, answer: 'ok', answer_id: 'ok' }), ex('fin', 'finished', { seq: 1 })], children: [] }) as any;
const panelTitle = () => within(screen.getByTestId('run-step-panel')).getByRole('heading', { level: 2 }).textContent;
const card = (id: string) => document.querySelector(`[data-testid="minimal-card"][data-step="${id}"]`);
const btn = (id: string) => screen.getByTestId(id) as HTMLButtonElement;
/** The order needs every pass's run: wait until the next button says where it goes after the first pass. */
const ready = async () => {
	await screen.findByTestId('step-next');
	await waitFor(() => expect(btn('step-current').title).toContain('pass 3'));
};

describe('following a run (IMM-3556)', () => {
	it('opens the first step, with previous off and the others saying where they go', async () => {
		render(WorkflowRunGraph, { props: { run: run(3), read } });
		await ready();
		expect(panelTitle()).toBe('Plan');
		expect(btn('step-prev').disabled).toBe(true);
		expect(btn('step-next').getAttribute('aria-label')).toBe('Next step: Inner (pass 1)');
		expect(btn('step-current').getAttribute('aria-label')).toBe('Current step: Finish (pass 3)');
		expect(screen.getByTestId('step-announce').textContent).toBe('Selected step: Plan');
	});

	it('walks every step in the order they ran, across passes, switching the pass shown', async () => {
		render(WorkflowRunGraph, { props: { run: run(3), read } });
		await ready();
		const seen: string[] = [];
		for (let i = 0; i < 6; i++) {
			await fireEvent.click(btn('step-next'));
			seen.push(`${panelTitle()}@${screen.getByTestId('pass-of').textContent}`);
		}
		expect(seen).toEqual(['Inner@Pass 1 of 3', 'Finish@Pass 1 of 3', 'Inner@Pass 2 of 3', 'Finish@Pass 2 of 3', 'Inner@Pass 3 of 3', 'Finish@Pass 3 of 3']);
		expect(btn('step-next').disabled).toBe(true);
		expect(btn('step-current').disabled).toBe(true);
		await fireEvent.click(btn('step-prev'));
		expect(panelTitle()).toBe('Inner');
		expect(screen.getByTestId('pass-of').textContent).toBe('Pass 3 of 3');
		await fireEvent.click(btn('step-prev'));
		expect(screen.getByTestId('pass-of').textContent).toBe('Pass 2 of 3');
	});

	it('jumps to the latest step with current', async () => {
		render(WorkflowRunGraph, { props: { run: run(3), read } });
		await ready();
		await fireEvent.click(btn('step-current'));
		expect(panelTitle()).toBe('Finish');
		expect(screen.getByTestId('pass-of').textContent).toBe('Pass 3 of 3');
	});

	it('keeps focus on the button while the selection moves', async () => {
		render(WorkflowRunGraph, { props: { run: run(3), read } });
		await ready();
		btn('step-next').focus();
		await fireEvent.click(btn('step-next'));
		await new Promise((r) => setTimeout(r, 10));
		expect(document.activeElement).toBe(btn('step-next'));
	});

	it('Executed only drops the steps that did not run, and keeps the one answer a step gave', async () => {
		render(WorkflowRunGraph, { props: { run: run(2), read } });
		await screen.findByTestId('step-next');
		await waitFor(() => expect(btn('step-current').title).toContain('pass 2'));
		await waitFor(() => expect(card('in')).toBeTruthy());
		expect(card('alt')).toBeTruthy();
		const ports = () => within(card('in') as HTMLElement).queryAllByTestId('port').length;
		const before = ports();
		await fireEvent.click(screen.getByTestId('executed-only'));
		expect(screen.getByTestId('executed-only').getAttribute('aria-pressed')).toBe('true');
		expect(card('alt')).toBeNull();
		expect(card('fin')).toBeTruthy();
		expect(card('in')).toBeTruthy();
		expect(ports()).toBeLessThanOrEqual(before);
		// The pass selector stays.
		expect(screen.getByTestId('frame-run')).toBeTruthy();
		await fireEvent.click(screen.getByTestId('executed-only'));
		expect(card('alt')).toBeTruthy();
	});

	it('shows one button per pass up to five, and a dropdown above', async () => {
		render(WorkflowRunGraph, { props: { run: run(5), read } });
		await screen.findByTestId('frame-run');
		expect(screen.getAllByRole('option').length).toBe(5);
		expect(screen.queryByTestId('pass-select')).toBeNull();
		cleanup();
		render(WorkflowRunGraph, { props: { run: run(7), read } });
		const select = (await screen.findByTestId('pass-select')) as HTMLSelectElement;
		expect(screen.queryAllByRole('option', { name: /Item/ }).length).toBe(0);
		expect([...select.options].map((o) => o.textContent)).toContain('Pass 7 · done');
		await ready7();
	});

	it('selects a pass’s first step when it is chosen from the dropdown, and the pass buttons step through started passes', async () => {
		render(WorkflowRunGraph, { props: { run: run(7), read } });
		await ready7();
		const select = screen.getByTestId('pass-select') as HTMLSelectElement;
		await fireEvent.change(select, { target: { value: '4' } });
		expect(screen.getByTestId('pass-of').textContent).toBe('Pass 5 of 7');
		expect(panelTitle()).toBe('Inner');
		await fireEvent.click(screen.getByRole('button', { name: 'Next pass' }));
		expect(screen.getByTestId('pass-of').textContent).toBe('Pass 6 of 7');
		await fireEvent.click(screen.getByRole('button', { name: 'Previous pass' }));
		expect(screen.getByTestId('pass-of').textContent).toBe('Pass 5 of 7');
	});

	it('lists a pass that has not started and cannot be chosen', async () => {
		const r = run(7);
		r.children = r.children.slice(0, 6).concat([{ id: 'c7', parent_step_execution_id: 'e1', item_index: 6, status: 'pending', workflow_name: 'Body', error: '', depth: 1 }]);
		r.steps[1].output.output.items[6] = { index: 6, status: 'pending' };
		render(WorkflowRunGraph, { props: { run: r, read } });
		const select = (await screen.findByTestId('pass-select')) as HTMLSelectElement;
		expect([...select.options].find((o) => o.textContent?.startsWith('Pass 7'))?.disabled).toBe(true);
	});
});

async function ready7() {
	await screen.findByTestId('pass-select');
	await waitFor(() => expect(btn('step-current').title).toContain('pass 7'));
}

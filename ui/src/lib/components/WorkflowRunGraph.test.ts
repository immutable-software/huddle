import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import WorkflowRunGraph from './WorkflowRunGraph.svelte';

// The run's graph on the new editor's FlowGraph (IMM-3248). Behaviours ported from the xyflow graph's tests (IMM-3174).
const goto = vi.fn();
vi.mock('$app/navigation', () => ({ goto: (...a: unknown[]) => goto(...a) }));
afterEach(() => {
	cleanup();
	goto.mockReset();
});

const snapshot = {
	name: 'Flow',
	description: '',
	workflow_id: 'w',
	inputs: [],
	steps: [
		{ id: 'a', name: 'Code', position: 0, prompt: 'write it', profile: '', skill: '', answers: [{ id: 'ok', label: 'ok', condition: '' }] },
		{ id: 'b', name: 'Review', position: 1, prompt: '', profile: '', skill: '', answers: [] },
		{ id: 'c', name: 'Ship', position: 2, prompt: '', profile: '', skill: '', answers: [] }
	],
	links: [
		{ from_step_id: 'a', answer_id: 'ok', to_step_id: 'b' },
		{ from_step_id: 'b', to_step_id: 'c' }
	]
};
const ex = (step_id: string, status: string, over: Record<string, unknown> = {}) => ({ id: step_id + status, step_id, step_name: step_id, status, answer: '', error: '', seq: 0, ...over });
const show = (status: string, steps: unknown[], snap: unknown = snapshot, extra: Record<string, unknown> = {}) => render(WorkflowRunGraph, { props: { run: { id: 'top', status, snapshot: snap, steps, ...extra } as any } });
const card = (id: string) => document.querySelector(`[data-step-id="${id}"] [data-testid="step-card"]`) as HTMLElement;

describe('WorkflowRunGraph', () => {
	it('draws the snapshot steps on the editor graph, read-only, with no editing controls', async () => {
		show('pending', []);
		expect(await screen.findByText('Code')).toBeTruthy();
		expect(screen.getByText('Review')).toBeTruthy();
		expect(screen.getByTestId('run-graph')).toBeTruthy();
		expect(screen.queryByTestId('run-steps-fallback')).toBeNull();
		expect(screen.queryByRole('button', { name: /Delete|Add a step|Edit prompt/ })).toBeNull();
		expect(card('a').dataset.runState).toBe('pending');
	});

	it('shows a finished step, an unreached one skipped, and a count of its rounds', async () => {
		show('finished', [ex('a', 'finished', { answer: 'ok', answer_id: 'ok', seq: 0 }), ex('b', 'finished', { answer: 'Any', seq: 1 }), ex('a', 'finished', { id: 'a2', answer: 'ok', answer_id: 'ok', seq: 2 })]);
		expect(card('a').dataset.runState).toBe('finished');
		expect(within(card('a')).getByTestId('run-rounds').textContent).toBe('×2');
		expect(card('c').dataset.runState).toBe('skipped');
	});

	it('shows a failed step, and opens its details with the error and its session on a press (IMM-3549)', async () => {
		show('failed', [ex('a', 'failed', { error: 'harness died', session_id: 'sess-9' })]);
		expect(card('a').dataset.runState).toBe('failed');
		// No hover menu in the run view: a press on the card opens the details panel.
		await fireEvent.pointerEnter(card('a'));
		expect(screen.queryByTestId('run-step-menu')).toBeNull();
		await fireEvent.click(card('a'));
		const panel = await screen.findByTestId('run-step-panel');
		expect(within(panel).getByTestId('run-step-panel-error').textContent).toContain('harness died');
		expect(within(panel).getByRole('link', { name: 'Open session' }).getAttribute('href')).toContain('sess-9');
		expect(within(panel).getByRole('tab', { name: 'Details' }).getAttribute('aria-selected')).toBe('true');
		// The prompt, which the compact card leaves out, is in the details.
		expect(within(panel).getByTestId('run-step-panel-prompt').textContent).toBe('write it');
		await fireEvent.keyDown(panel, { key: 'Escape' });
		expect(screen.queryByTestId('run-step-panel')).toBeNull();
	});

	it('marks the running step, and the others pending', () => {
		show('running', [ex('a', 'running')]);
		expect(card('a').dataset.runState).toBe('running');
		expect(card('b').dataset.runState).toBe('pending');
	});

	it('marks the route a run took out of a step', async () => {
		show('finished', [ex('a', 'finished', { answer: 'ok', answer_id: 'ok' })], { ...snapshot, links: [{ from_step_id: 'a', answer_id: 'ok' }] });
		await screen.findByText('Code');
		expect(screen.getAllByTestId('flow-end').length).toBeGreaterThan(0);
		expect(document.querySelectorAll('[data-testid="output-node"]').length).toBeGreaterThan(0);
	});
});

describe('WorkflowRunGraph with parallel branches (IMM-3169)', () => {
	const snap = {
		...snapshot,
		steps: [
			{ id: 'p', name: 'Plan', kind: 'prompt', prompt: 'plan', answers: [] },
			{ id: 'x', name: 'Build', kind: 'prompt', prompt: 'build', answers: [] },
			{ id: 'y', name: 'Test', kind: 'prompt', prompt: 'test', answers: [] },
			{ id: 'j', name: 'Wait', kind: 'join', answers: [] }
		],
		links: [
			{ from_step_id: 'p', to_step_id: 'x' },
			{ from_step_id: 'p', to_step_id: 'y' },
			{ from_step_id: 'x', to_step_id: 'j' },
			{ from_step_id: 'y', to_step_id: 'j' }
		]
	};

	it('says how many steps run at once, and names them', async () => {
		show('running', [ex('p', 'finished'), ex('x', 'running'), ex('y', 'running')], snap);
		expect(screen.getByTestId('run-parallel').textContent).toBe('2 steps running in parallel: Build, Test.');
	});

	it('does not claim parallelism for a single running step', () => {
		show('running', [ex('p', 'finished'), ex('x', 'running')], snap);
		expect(screen.queryByTestId('run-parallel')).toBeNull();
	});
});

describe('WorkflowRunGraph for-each items and child runs (IMM-3181, IMM-3229)', () => {
	const plan = { id: 'plan', name: 'Plan', position: 0, prompt: 'plan', answers: [], output_fields: [{ name: 'items', label: 'Items', type: 'text_list' }] };
	const snap = {
		name: 'Deliver',
		description: '',
		workflow_id: 'w',
		inputs: [],
		steps: [plan, { id: 'each', name: 'Burn down', kind: 'for_each', position: 1, prompt: '', answers: [], list_path: 'steps.plan.output.items', call_workflow_id: '00000000-0000-4000-8000-00000000bbbb', call_workflow_name: 'Issue flow' }],
		links: [{ from_step_id: 'plan', to_step_id: 'each' }]
	};
	const kid = (id: string, exec: string, status: string, item_index = 0) => ({ id, parent_step_execution_id: exec, item_index, status, workflow_name: 'Issue flow', error: '', depth: 1 });
	const output = { answer: 'Any', output: { count: 3, finished: 1, failed: 1, skipped: 1, items: [{ index: 0, run_id: 'c1', status: 'finished' }, { index: 1, run_id: 'c2', status: 'failed' }, { index: 2, status: 'skipped' }] } };

	it('shows a for-each with its progress and a strip of items', async () => {
		render(WorkflowRunGraph, {
			props: {
				run: { id: 'top', status: 'finished', snapshot: snap, steps: [ex('plan', 'finished'), ex('each', 'finished', { id: 'e1', step_kind: 'for_each', output })], children: [kid('c1', 'e1', 'finished', 0), kid('c2', 'e1', 'failed', 1)] } as any,
				runHref: (id: string) => `/runs/${id}`
			}
		});
		expect((await screen.findByTestId('frame-run')).textContent).toContain('1 of 3 items done');
		expect(screen.getByTestId('frame-run').textContent).toContain('1 failed');
	});

	it('links the item that needs an answer to its child run', async () => {
		render(WorkflowRunGraph, {
			props: {
				run: { id: 'top', status: 'waiting', snapshot: snap, steps: [ex('each', 'running', { id: 'e1', step_kind: 'for_each' })], children: [kid('c1', 'e1', 'waiting', 0)] } as any,
				runHref: (id: string) => `/runs/${id}`
			}
		});
		const link = await screen.findByTestId('frame-run-waiting');
		expect(link.getAttribute('href')).toBe('/runs/c1');
	});

	it('keeps the body cards mounted when an unread pass is selected, and only their state changes (IMM-3555)', async () => {
		const bodySnap = { ...snap, steps: [plan, { id: 'each', name: 'Burn down', kind: 'for_each', position: 1, prompt: '', answers: [], list_path: 'steps.plan.output.items', body: { steps: [{ id: 'in', name: 'Inner', kind: 'prompt', position: 2, prompt: 'go', answers: [] }], links: [] } }] };
		const childSnap = { name: 'Body', description: '', workflow_id: 'w2', inputs: [], steps: [{ id: 'in', name: 'Inner', kind: 'prompt', position: 0, prompt: 'go', answers: [] }], links: [] };
		const out = { answer: 'Any', output: { count: 2, finished: 2, failed: 0, skipped: 0, items: [{ index: 0, run_id: 'c1', status: 'running' }, { index: 1, run_id: 'c2', status: 'finished' }] } };
		let release: () => void = () => {};
		const gate = new Promise<void>((r) => (release = r));
		const read = vi.fn(async (id: string) => {
			if (id === 'c2') await gate;
			return { id, status: id === 'c1' ? 'running' : 'finished', snapshot: childSnap, steps: [ex('in', id === 'c1' ? 'finished' : 'failed')], children: [] } as any;
		});
		render(WorkflowRunGraph, {
			props: { run: { id: 'top', status: 'finished', snapshot: bodySnap, steps: [ex('each', 'finished', { id: 'e1', step_kind: 'for_each', output: out })], children: [kid('c1', 'e1', 'finished', 0), kid('c2', 'e1', 'finished', 1)] } as any, read }
		});
		await waitFor(() => expect(card('in').dataset.runState).toBe('finished'));
		const before = card('in');
		await fireEvent.click(screen.getAllByRole('option')[1]);
		await waitFor(() => expect(read).toHaveBeenCalledWith('c2'));
		// While the pass loads, the same card stays, as loading.
		expect(card('in')).toBe(before);
		expect(card('in').dataset.runState).toBe('pending');
		expect(card('in').textContent).toContain('loading');
		release();
		await waitFor(() => expect(card('in').dataset.runState).toBe('failed'));
		expect(card('in')).toBe(before);
	});

	it('reads the selected item’s child run and polls it while live', async () => {
		const bodySnap = { ...snap, steps: [plan, { id: 'each', name: 'Burn down', kind: 'for_each', position: 1, prompt: '', answers: [], call_workflow_id: null, list_path: 'steps.plan.output.items', body: { steps: [{ id: 'in', name: 'Inner', kind: 'prompt', position: 2, prompt: 'go', answers: [] }], links: [] } }] };
		const childSnap = { name: 'Body', description: '', workflow_id: 'w2', inputs: [], steps: [{ id: 'in', name: 'Inner', kind: 'prompt', position: 0, prompt: 'go', answers: [] }], links: [] };
		const read = vi.fn(async (id: string) => ({ id, status: 'running', snapshot: childSnap, steps: [ex('in', 'running')], children: [] }) as any);
		render(WorkflowRunGraph, {
			props: {
				run: { id: 'top', status: 'running', snapshot: bodySnap, steps: [ex('each', 'running', { id: 'e1', step_kind: 'for_each' })], children: [kid('c1', 'e1', 'running', 0)] } as any,
				read
			}
		});
		await waitFor(() => expect(read).toHaveBeenCalledWith('c1'));
		await waitFor(() => expect(card('in').dataset.runState).toBe('running'));
	});
});

describe('WorkflowRunGraph fallback list (IMM-3248)', () => {
	// A for-each whose body holds an unbalanced flow is one the editor can't represent: the list stands in.
	const bad = {
		...snapshot,
		steps: [
			{ id: 'a', name: 'Code', position: 0, prompt: '', answers: [] },
			{ id: 'a', name: 'Dup', position: 1, prompt: '', answers: [] }
		],
		links: []
	};

	it('lists the steps in order with their states and session links, and says why', () => {
		show('failed', [ex('a', 'failed', { session_id: 'sess-1' })], bad);
		expect(screen.queryByTestId('run-graph')).toBeNull();
		const list = screen.getByTestId('run-steps-fallback');
		expect(list.textContent).toContain("The run's snapshot can't be shown");
		const items = within(list).getAllByRole('listitem');
		expect(items.map((i) => i.querySelector('strong')?.textContent)).toEqual(['Code', 'Dup']);
		expect(items[0].textContent).toContain('Failed');
		expect(within(items[0]).getByRole('link').getAttribute('href')).toContain('sess-1');
	});

	it('is never blank for a snapshot with no steps', () => {
		show('finished', [], { ...snapshot, steps: [], links: [] });
		expect(screen.getByTestId('run-steps-fallback').textContent).toContain('no steps');
	});
	describe('collapsed Workflow step label (IMM-3548)', () => {
		const CALLEE = '11111111-1111-4111-8111-111111111111';
		const snap = (called: unknown, stepName?: string) => ({
			...snapshot,
			steps: [{ id: 'w1', name: 'Call fix', kind: 'sub_workflow', position: 0, prompt: '', profile: '', skill: '', answers: [], call_workflow_id: CALLEE, call_workflow_name: stepName }],
			links: [],
			called
		});
		const label = async (snapshotIn: unknown, extra: Record<string, unknown> = {}) => {
			localStorage.setItem('huddle.workflowCollapse.wf-run', JSON.stringify(['w1']));
			show('finished', [], snapshotIn, { workflow_id: 'wf-run', ...extra });
			const c = await screen.findByTestId('workflow-step-card');
			return c.textContent ?? '';
		};
		afterEach(() => localStorage.clear());

		it("names the callee from the snapshot's called map", async () => {
			expect(await label(snap({ [CALLEE]: { name: 'Fix one issue' } }))).toContain('Run workflow: Fix one issue');
		});
		it("falls back to a child run's workflow name, then to (none)", async () => {
			expect(await label(snap({}), { children: [{ id: 'k', workflow_id: CALLEE, workflow_name: 'Child name', status: 'finished', item_index: 0, parent_step_execution_id: 'x' }] })).toContain('Run workflow: Child name');
			cleanup();
			expect(await label(snap({}))).toContain('Run workflow: (none)');
		});
	});
});

describe('the run view’s compact graph (IMM-3549)', () => {
	it('shows a card’s type, state and title, and leaves the prompt to its details', async () => {
		show('running', [ex('a', 'finished', { started_at: '2026-12-21T10:00:00Z', finished_at: '2026-12-21T10:01:00Z' }), ex('b', 'running')]);
		await screen.findByText('Code');
		const a = card('a');
		expect(a.classList.contains('compact')).toBe(true);
		// IMM-3557: the kind leads the title as an icon, the state trails it; a step not started has no state icon.
		expect(within(a).getByTestId('kind-icon-prompt').getAttribute('title')).toBe('Agent step');
		expect(within(a).getByTestId('state-icon-finished').getAttribute('title')).toBe('Done');
		expect(within(card('b')).getByTestId('state-icon-running').getAttribute('title')).toBe('Running');
		expect(within(card('c')).queryByTestId('run-badge')).toBeTruthy();
		expect(within(card('c')).queryByTestId('state-icon-pending')).toBeNull();
		expect(within(a).queryByTestId('prompt-text')).toBeNull();
		expect(a.textContent).not.toContain('write it');
		// Its outputs are still drawn, named, with their nodes.
		expect(within(document.querySelector('[data-step-id="a"]') as HTMLElement).getByText('ok')).toBeTruthy();
	});

	it('titles a Workflow step "Run workflow: <name>" from the run, and its step name moves to the details', async () => {
		const CALLEE = '22222222-2222-4222-8222-222222222222';
		const snap = { ...snapshot, steps: [{ id: 'w', name: 'Call fix', kind: 'sub_workflow', position: 0, prompt: '', answers: [], call_workflow_id: CALLEE, call_workflow_name: 'Fix one issue' }], links: [] };
		show('running', [ex('w', 'running', { step_kind: 'sub_workflow' })], snap);
		const c = await screen.findByTestId('workflow-step-card');
		expect(within(c).getByTestId('workflow-run-title').textContent).toContain('Run workflow: Fix one issue');
		expect(within(c).getByTestId('kind-icon-workflow').getAttribute('title')).toBe('Runs another workflow');
		expect(c.textContent).not.toContain('Call fix');
		expect(c.dataset.runState).toBe('running');
		expect(within(c).getByTestId('state-icon-running')).toBeTruthy();
		await fireEvent.click(within(c).getByTestId('run-badge'));
		const panel = await screen.findByTestId('run-step-panel');
		expect(within(panel).getByRole('heading', { name: 'Run workflow: Fix one issue' })).toBeTruthy();
		expect(panel.textContent).toContain('Step: Call fix');
	});

	it('gives a Workflow step that ran a button to open its child run, named by the workflow (IMM-3557)', async () => {
		const CALLEE = '22222222-2222-4222-8222-222222222222';
		const snap = { ...snapshot, steps: [{ id: 'w', name: 'Call fix', kind: 'sub_workflow', position: 0, prompt: '', answers: [], call_workflow_id: CALLEE, call_workflow_name: 'Fix one issue' }], links: [] };
		const run = { id: 'top', status: 'running', snapshot: snap, steps: [ex('w', 'running', { id: 'e1', step_kind: 'sub_workflow' })], children: [{ id: 'kid', parent_step_execution_id: 'e1', item_index: 0, status: 'running', workflow_name: 'Fix one issue', error: '' }] };
		render(WorkflowRunGraph, { props: { run: run as any, runHref: (id: string) => `/runs/${id}` } });
		const open = await screen.findByTestId('open-child-run');
		expect(open.getAttribute('href')).toBe('/runs/kid');
		expect(open.getAttribute('aria-label')).toBe('Open the run of Fix one issue');
	});

	it('has no open button for a Workflow step that has not run', async () => {
		const CALLEE = '22222222-2222-4222-8222-222222222222';
		const snap = { ...snapshot, steps: [{ id: 'w', name: 'Call fix', kind: 'sub_workflow', position: 0, prompt: '', answers: [], call_workflow_id: CALLEE, call_workflow_name: 'Fix one issue' }], links: [] };
		render(WorkflowRunGraph, { props: { run: { id: 'top', status: 'running', snapshot: snap, steps: [] } as any, runHref: (id: string) => `/runs/${id}` } });
		await screen.findByTestId('workflow-step-card');
		expect(screen.queryByTestId('open-child-run')).toBeNull();
	});

	it('shows the run as it was left, with the same step open, when the page comes back to it (IMM-3557)', async () => {
		show('finished', [ex('a', 'finished')]);
		await screen.findByText('Code');
		await fireEvent.click(within(card('a')).getByTestId('run-badge'));
		await screen.findByTestId('run-step-panel');
		cleanup();
		show('finished', [ex('a', 'finished')]);
		expect(await screen.findByTestId('run-step-panel')).toBeTruthy();
		expect(card('a').classList.contains('opened')).toBe(true);
	});

	it('opens the details from the state pill with the keyboard, and gives focus back on close', async () => {
		show('finished', [ex('a', 'finished')]);
		await screen.findByText('Code');
		const badge = within(card('a')).getByTestId('run-badge');
		badge.focus();
		await fireEvent.click(badge);
		expect(badge.getAttribute('aria-expanded')).toBe('true');
		const panel = await screen.findByTestId('run-step-panel');
		expect(panel.getAttribute('role')).toBe('dialog');
		await fireEvent.click(within(panel).getByRole('button', { name: /Close/ }));
		expect(screen.queryByTestId('run-step-panel')).toBeNull();
		expect(document.activeElement).toBe(badge);
	});

	it('marks a for-each whose items run as running, with its glyph and word', async () => {
		const snap = {
			...snapshot,
			steps: [
				{ id: 'plan', name: 'Plan', position: 0, prompt: 'plan', answers: [], output_fields: [{ name: 'items', label: 'Items', type: 'text_list' }] },
				{ id: 'each', name: 'Burn down', kind: 'for_each', position: 1, prompt: '', answers: [], call_workflow_id: null, list_path: 'steps.plan.output.items', body: { steps: [{ id: 'in', name: 'Inner', kind: 'prompt', position: 2, prompt: 'go', answers: [] }], links: [] } }
			],
			links: [{ from_step_id: 'plan', to_step_id: 'each' }]
		};
		show('running', [ex('plan', 'finished'), ex('each', 'running', { id: 'e1', step_kind: 'for_each' })], snap, { children: [{ id: 'c1', parent_step_execution_id: 'e1', item_index: 0, status: 'running', workflow_name: 'Body', error: '' }] });
		const frame = (await screen.findByTestId('frame-run')).closest('li') as HTMLElement;
		expect(frame.classList.contains('run-frame')).toBe(true);
		expect(frame.dataset.runState).toBe('running');
		expect(screen.getByTestId('frame-run').textContent).toContain('Running');
		// The compact header says its settings rather than offering them.
		expect(screen.getByTestId('foreach-at').textContent).toMatch(/at a time/);
		expect(screen.queryByRole('combobox', { name: 'Items at a time' })).toBeNull();
	});

	it('spans its pane with no frame or height cap and scrolls sideways, with a legend of the states', async () => {
		const src = (await import('./WorkflowRunGraph.svelte?raw')).default;
		expect(src).toMatch(/\.viewport \{[^}]*overflow-x: auto;/);
		expect(src).not.toMatch(/\.viewport \{[^}]*max-height/);
		const graph = (await import('./workflowEditor/FlowGraph.svelte?raw')).default;
		expect(graph).toMatch(/\.graph \{[^}]*width: max-content;[^}]*min-width: 100%;/);
		// The graph's own smaller type, the editor's as well as the run's.
		expect(graph).toMatch(/\.graph \{[^}]*--text-s: 0\.75rem;/);
		show('running', [ex('a', 'running')]);
		await screen.findByText('Code');
		const legend = screen.getByRole('list', { name: 'States' });
		expect(within(legend).getAllByTestId('run-pill').map((p) => p.textContent?.trim())).toEqual(['Running', 'Needs answer', 'Done', 'Failed', 'Skipped', 'Not started']);
	});
});

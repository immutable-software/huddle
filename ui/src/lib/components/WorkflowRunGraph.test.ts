import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import WorkflowRunGraph from './WorkflowRunGraph.svelte';

// The run's graph on the minimal graph (IMM-3553, was FlowGraph IMM-3248). Behaviours ported from the xyflow graph's tests (IMM-3174).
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
const card = (id: string) => document.querySelector(`[data-testid="minimal-card"][data-step="${id}"]`) as HTMLElement;
/** A card's state in the run: the class its slot carries (`run-<state>`). */
const stateOf = (id: string) => [...(card(id).closest('.slot')?.classList ?? [])].find((c) => c.startsWith('run-'))?.slice(4);
const lines = (cls: string) => document.querySelectorAll(`[data-testid="line"].${cls}`).length;

describe('WorkflowRunGraph', () => {
	it('draws the snapshot steps on the editor graph, read-only, with no editing controls', async () => {
		show('pending', []);
		expect(await screen.findAllByText('Code')).toBeTruthy();
		expect(screen.getByText('Review')).toBeTruthy();
		expect(screen.getByTestId('run-graph')).toBeTruthy();
		expect(screen.queryByTestId('run-steps-fallback')).toBeNull();
		expect(screen.queryByRole('button', { name: /Delete|Add a step|Edit prompt/ })).toBeNull();
		expect(stateOf('a')).toBe('pending');
		expect(screen.queryByTestId('edit-workflow')).toBeNull();
	});

	it('shows a finished step, an unreached one skipped, and a count of its rounds', async () => {
		show('finished', [ex('a', 'finished', { answer: 'ok', answer_id: 'ok', seq: 0 }), ex('b', 'finished', { answer: 'Any', seq: 1 }), ex('a', 'finished', { id: 'a2', answer: 'ok', answer_id: 'ok', seq: 2 })]);
		expect(stateOf('a')).toBe('finished');
		expect(within(card('a')).getByTestId('run-rounds').textContent).toBe('×2');
		expect(stateOf('c')).toBe('skipped');
	});

	it('shows a failed step, and opens its details with the error and its session on a press (IMM-3549)', async () => {
		show('failed', [ex('a', 'failed', { error: 'harness died', session_id: 'sess-9' })]);
		expect(stateOf('a')).toBe('failed');
		// The first step opens on its own (IMM-3556); close it to press the card.
		await fireEvent.keyDown(await screen.findByTestId('run-step-panel'), { key: 'Escape' });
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
		expect(stateOf('a')).toBe('running');
		expect(stateOf('b')).toBe('pending');
	});

	it('marks the route a run took out of a step', async () => {
		show('finished', [ex('a', 'finished', { answer: 'ok', answer_id: 'ok' })], { ...snapshot, links: [{ from_step_id: 'a', answer_id: 'ok' }] });
		await screen.findAllByText('Code');
		// The path taken is solid and the rest faint dashes; the port it left by is filled, and the End it reached is lit.
		expect(lines('taken')).toBeGreaterThan(0);
		expect(lines('idle')).toBeGreaterThan(0);
		expect(document.querySelectorAll('[data-testid^="port-"][data-taken]').length).toBe(1);
		expect(screen.getByTestId('terminal-end').classList.contains('lit')).toBe(true);
		expect(screen.getByTestId('terminal-start').classList.contains('lit')).toBe(true);
	});

	it('lights Fail, in red, when a failed step leaves by it', async () => {
		const snap = { ...snapshot, steps: [...snapshot.steps.slice(0, 2), { ...snapshot.steps[2], answers: [{ id: 'bad', label: 'Failed', condition: '' }] }] };
		show('failed', [ex('a', 'finished', { answer: 'ok', answer_id: 'ok' }), ex('b', 'finished'), ex('c', 'failed', { error: 'x', answer: 'Failed', answer_id: 'bad' })], snap);
		await screen.findAllByText('Code');
		expect(screen.getByTestId('terminal-fail').classList.contains('lit')).toBe(true);
		expect(screen.getByTestId('terminal-end').classList.contains('lit')).toBe(false);
	});

	it('draws a step that has not run faded, and a waiting one with its own class', async () => {
		show('waiting', [ex('a', 'finished'), ex('b', 'waiting')]);
		await screen.findAllByText('Code');
		expect(stateOf('b')).toBe('waiting');
		expect(within(card('b')).getByTestId('state-icon-waiting')).toBeTruthy();
		expect(stateOf('c')).toBe('pending');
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
		const head = (await screen.findByTestId('frame-run')).textContent ?? '';
		expect(within(screen.getByTestId('frame-run')).getAllByTestId('item-pill').length).toBe(3);
		expect(head).toContain('Pass 2 of 3');
		expect(screen.getByTestId('pass-of').textContent).toBe('Pass 2 of 3');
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
		await waitFor(() => expect(stateOf('in')).toBe('finished'));
		const before = card('in');
		await fireEvent.click(screen.getAllByRole('option')[1]);
		await waitFor(() => expect(read).toHaveBeenCalledWith('c2'));
		// While the pass loads, the same card stays, as loading.
		expect(card('in')).toBe(before);
		expect(stateOf('in')).toBe('pending');
		expect(card('in').textContent).toContain('loading');
		release();
		await waitFor(() => expect(stateOf('in')).toBe('failed'));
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
		await waitFor(() => expect(stateOf('in')).toBe('running'));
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
	describe('Workflow step title (IMM-3548)', () => {
		const CALLEE = '11111111-1111-4111-8111-111111111111';
		const snap = (called: unknown, stepName?: string) => ({
			...snapshot,
			steps: [{ id: 'w1', name: 'Call fix', kind: 'sub_workflow', position: 0, prompt: '', profile: '', skill: '', answers: [], call_workflow_id: CALLEE, call_workflow_name: stepName }],
			links: [],
			called
		});
		const label = async (snapshotIn: unknown, extra: Record<string, unknown> = {}) => {
			show('finished', [], snapshotIn, { workflow_id: 'wf-run', ...extra });
			return (await screen.findByTestId('minimal-card')).textContent ?? '';
		};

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
		await screen.findAllByText('Code');
		const a = card('a');
		// IMM-3557: the kind leads the title as an icon, the state trails it; a step not started has no state icon.
		expect(within(a).getByTestId('kind-icon-prompt').getAttribute('title')).toBe('Agent step');
		expect(within(a).getByTestId('state-icon-finished').getAttribute('title')).toBe('Done');
		expect(within(card('b')).getByTestId('state-icon-running').getAttribute('title')).toBe('Running');
		expect(within(card('c')).queryByTestId('run-badge')).toBeTruthy();
		expect(within(card('c')).queryByTestId('state-icon-pending')).toBeNull();
		expect(within(a).queryByTestId('prompt-text')).toBeNull();
		expect(a.textContent).not.toContain('write it');
		// Its answer port is drawn, named.
		expect(within(a).getAllByTestId('port-label').map((l) => l.textContent)).toContain('ok');
	});

	it('titles a Workflow step "Run workflow: <name>" from the run, and its step name moves to the details', async () => {
		const CALLEE = '22222222-2222-4222-8222-222222222222';
		const snap = { ...snapshot, steps: [{ id: 'w', name: 'Call fix', kind: 'sub_workflow', position: 0, prompt: '', answers: [], call_workflow_id: CALLEE, call_workflow_name: 'Fix one issue' }], links: [] };
		show('running', [ex('w', 'running', { step_kind: 'sub_workflow' })], snap);
		const c = await screen.findByTestId('minimal-card');
		expect(c.textContent).toContain('Run workflow: Fix one issue');
		expect(within(c).getByTestId('kind-icon-workflow').getAttribute('title')).toBe('Runs another workflow');
		expect(c.textContent).not.toContain('Call fix');
		expect(stateOf('w')).toBe('running');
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
		await screen.findByTestId('minimal-card');
		expect(screen.queryByTestId('open-child-run')).toBeNull();
	});

	it('shows the run as it was left, with the same step open, when the page comes back to it (IMM-3557)', async () => {
		show('finished', [ex('a', 'finished')]);
		await screen.findAllByText('Code');
		await fireEvent.click(within(card('a')).getByTestId('run-badge'));
		await screen.findByTestId('run-step-panel');
		cleanup();
		show('finished', [ex('a', 'finished')]);
		expect(await screen.findByTestId('run-step-panel')).toBeTruthy();
		expect(card('a').closest('.slot')?.classList.contains('opened')).toBe(true);
	});

	it('opens the details from the state pill with the keyboard, and gives focus back on close', async () => {
		show('finished', [ex('a', 'finished')]);
		await screen.findAllByText('Code');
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

	it('marks a for-each whose items run as running, with its state and the pass strip in its header', async () => {
		const snap = {
			...snapshot,
			steps: [
				{ id: 'plan', name: 'Plan', position: 0, prompt: 'plan', answers: [], output_fields: [{ name: 'items', label: 'Items', type: 'text_list' }] },
				{ id: 'each', name: 'Burn down', kind: 'for_each', position: 1, prompt: '', answers: [], call_workflow_id: null, list_path: 'steps.plan.output.items', body: { steps: [{ id: 'in', name: 'Inner', kind: 'prompt', position: 2, prompt: 'go', answers: [] }], links: [] } }
			],
			links: [{ from_step_id: 'plan', to_step_id: 'each' }]
		};
		show('running', [ex('plan', 'finished'), ex('each', 'running', { id: 'e1', step_kind: 'for_each' })], snap, { children: [{ id: 'c1', parent_step_execution_id: 'e1', item_index: 0, status: 'running', workflow_name: 'Body', error: '' }] });
		const frame = (await screen.findByTestId('foreach-frame')) as HTMLElement;
		expect(frame.classList.contains('run-running')).toBe(true);
		expect(within(frame).getByTestId('frame-run').dataset.runState).toBe('running');
		expect(within(frame).getByTestId('pass-of').textContent).toBe('Pass 1 of 1');
		// Nothing here edits the loop.
		expect(screen.queryByRole('combobox', { name: 'Items at a time' })).toBeNull();
	});

	it('is drawn by the minimal graph, which scrolls inside its own pane (IMM-3553)', async () => {
		const src = (await import('./WorkflowRunGraph.svelte?raw')).default;
		expect(src).toMatch(/<MinimalGraph/);
		expect(src).not.toMatch(/<FlowGraph/);
		const graph = (await import('./workflowEditor/MinimalGraph.svelte?raw')).default;
		expect(graph).toMatch(/\.pane \{[^}]*overflow: auto;/);
		show('running', [ex('a', 'running')]);
		await screen.findAllByText('Code');
		expect(screen.queryByRole('list', { name: 'States' })).toBeNull();
		expect(screen.getByTestId('minimal-graph')).toBeTruthy();
	});
});

const A1 = '00000000-0000-4000-8000-0000000000a1';
const A2 = '00000000-0000-4000-8000-0000000000a2';
describe('WorkflowRunGraph Repeat rounds and call-form for-each (IMM-3600)', () => {
	const st = (id: string, name: string, position: number, answers: unknown[] = []) => ({ id, name, position, prompt: 'go', profile: '', skill: '', answers });
	const repeatSnap = {
		name: 'Loop',
		description: '',
		workflow_id: 'w',
		inputs: [],
		steps: [st('a', 'Draft', 0), st('b', 'Review', 1, [{ id: A1, label: 'Yes', condition: '' }, { id: A2, label: 'No', condition: '' }]), st('z', 'Ship', 2)],
		links: [
			{ from_step_id: 'a', to_step_id: 'b' },
			{ from_step_id: 'b', to_step_id: 'a' },
			{ from_step_id: 'b', answer_id: A1, to_step_id: 'z' }
		]
	};

	it('labels the loop line of a Repeat with its round and the most it may go', async () => {
		show('running', [ex('a', 'finished', { seq: 0 }), ex('b', 'finished', { seq: 1 }), ex('a', 'finished', { id: 'a2', seq: 2 }), ex('b', 'running', { id: 'b2', seq: 3 })], repeatSnap);
		await screen.findAllByText('Draft');
		const note = await screen.findByTestId('line-note');
		expect(note.textContent).toBe('round 2 of 3');
		expect(document.querySelectorAll('[data-testid="line-note"]').length).toBe(1);
	});

	it('labels no round before the Repeat has started', async () => {
		show('pending', [], repeatSnap);
		await screen.findByText('Draft');
		expect(screen.queryByTestId('line-note')).toBeNull();
	});

	const callSnap = {
		name: 'Deliver',
		description: '',
		workflow_id: 'w',
		inputs: [],
		steps: [{ ...st('plan', 'Plan', 0), output_fields: [{ name: 'items', label: 'Items', type: 'text_list' }] }, { id: 'each', name: 'Burn down', kind: 'for_each', position: 1, prompt: '', answers: [], list_path: 'steps.plan.output.items', call_workflow_id: '00000000-0000-4000-8000-00000000bbbb', call_workflow_name: 'Issue flow' }],
		links: [{ from_step_id: 'plan', to_step_id: 'each' }]
	};
	const kids = [
		{ id: 'c1', parent_step_execution_id: 'e1', item_index: 0, status: 'finished', workflow_name: 'Issue flow', error: '', depth: 1 },
		{ id: 'c2', parent_step_execution_id: 'e1', item_index: 1, status: 'failed', workflow_name: 'Issue flow', error: '', depth: 1 }
	];
	const out = { answer: 'Any', output: { count: 2, finished: 1, failed: 1, skipped: 0, items: [{ index: 0, run_id: 'c1', status: 'finished' }, { index: 1, run_id: 'c2', status: 'failed' }] } };

	it('draws a call-form for-each as one Run workflow card in the shown pass state, not an empty frame', async () => {
		show('failed', [ex('plan', 'finished'), ex('each', 'failed', { id: 'e1', step_kind: 'for_each', output: out })], callSnap, { children: kids });
		const call = await screen.findByText('Run workflow: Issue flow');
		const slot = call.closest('.slot') as HTMLElement;
		expect(slot.classList.contains('run-failed')).toBe(true);
		await fireEvent.click(screen.getAllByRole('option')[0]);
		await waitFor(() => expect((screen.getByText('Run workflow: Issue flow').closest('.slot') as HTMLElement).classList.contains('run-finished')).toBe(true));
	});

	it('draws the call card not started when no pass has started', async () => {
		show('running', [ex('plan', 'finished')], callSnap);
		const call = await screen.findByText('Run workflow: Issue flow');
		expect((call.closest('.slot') as HTMLElement).classList.contains('run-pending')).toBe(true);
	});
});

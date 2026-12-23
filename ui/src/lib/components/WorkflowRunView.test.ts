import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { workflowRunsRegistry } from '$lib/api/workflowRuns';
import WorkflowRunView from './WorkflowRunView.svelte';

const goto = vi.hoisted(() => vi.fn());
vi.mock('$app/navigation', () => ({ goto }));

// The run page for child runs (IMM-3181): the breadcrumb up to the top run and a for-each step's items list.
vi.mock('$lib/api/workflowRuns', async (importOriginal) => {
	const actual = await importOriginal<typeof import('$lib/api/workflowRuns')>();
	return { ...actual, workflowRunsRegistry: vi.fn() };
});
class MeasuringResizeObserver {
	constructor(private cb: ResizeObserverCallback) {}
	observe(el: Element) {
		this.cb([{ target: el, contentRect: { width: 800, height: 600 } } as ResizeObserverEntry], this as unknown as ResizeObserver);
	}
	unobserve() {}
	disconnect() {}
}
beforeAll(() => {
	vi.stubGlobal('ResizeObserver', MeasuringResizeObserver);
	Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get: () => 100 });
	Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, get: () => 100 });
});
afterAll(() => vi.unstubAllGlobals());
afterEach(cleanup);

const get = vi.fn();
beforeEach(() => {
	vi.mocked(workflowRunsRegistry).mockReturnValue({ get } as never);
});
const base = { status: 'finished', started_by: 'u', created_at: '2026-12-09T10:00:00Z', inputs: {}, error: '', snapshot: { name: 'x', description: '', workflow_id: 'w', inputs: [], steps: [], links: [] }, steps: [], children: [] };
const href = (id: string) => `/p?tab=workflows&run=${id}`;
const show = (runID: string, o: Record<string, unknown> = {}) => render(WorkflowRunView, { props: { projectID: 'p1', runID, back: '/p?tab=workflows', runHref: href, pollMs: 100000, ...o } });

describe('the run page of a child run (IMM-3181)', () => {
	it('shows a breadcrumb from the runs list through every ancestor to this run', async () => {
		const runs: Record<string, unknown> = {
			top: { ...base, id: 'top', workflow_name: 'Deliver' },
			mid: { ...base, id: 'mid', workflow_name: 'Split', parent_run_id: 'top', root_run_id: 'top' },
			leaf: { ...base, id: 'leaf', workflow_name: 'Issue flow', parent_run_id: 'mid', root_run_id: 'top' }
		};
		get.mockImplementation(async (id: string) => runs[id]);
		show('leaf');
		const nav = await screen.findByRole('navigation', { name: 'Run ancestry' });
		await within(nav).findByText('Deliver');
		const links = within(nav).getAllByRole('link');
		expect(links.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
			['Runs', '/p?tab=workflows'],
			['Deliver', '/p?tab=workflows&run=top'],
			['Split', '/p?tab=workflows&run=mid']
		]);
		expect(within(nav).getByText('Issue flow').getAttribute('aria-current')).toBe('page');
	});

	it('shows no breadcrumb on a top run', async () => {
		get.mockResolvedValue({ ...base, id: 'top', workflow_name: 'Deliver' });
		show('top');
		await screen.findByRole('heading', { name: 'Deliver' });
		expect(screen.queryByRole('navigation', { name: 'Run ancestry' })).toBeNull();
	});

	it('expands a for-each step into its items with status and a link to each item run', async () => {
		const output = { answer: 'Any', output: { count: 3, finished: 1, failed: 1, skipped: 1, items: [{ index: 0, run_id: 'c1', status: 'finished' }, { index: 1, run_id: 'c2', status: 'failed' }, { index: 2, status: 'skipped' }] } };
		get.mockResolvedValue({
			...base,
			id: 'top',
			workflow_name: 'Deliver',
			snapshot: { ...base.snapshot, steps: [{ id: 'each', name: 'Burn down', kind: 'for_each', answers: [], position: 0 }] },
			steps: [{ id: 'e1', seq: 0, step_id: 'each', step_name: 'Burn down', step_kind: 'for_each', status: 'finished', answer: 'Any', error: '', output }],
			children: [
				{ id: 'c1', parent_step_execution_id: 'e1', item_index: 0, status: 'finished', workflow_name: 'Issue flow', error: '', depth: 1 },
				{ id: 'c2', parent_step_execution_id: 'e1', item_index: 1, status: 'failed', workflow_name: 'Issue flow', error: '', depth: 1 }
			]
		});
		show('top');
		const items = await screen.findByTestId('item-runs');
		expect(items.querySelector('summary')?.textContent).toContain('1 of 3 done, 1 failed, 1 skipped');
		const rows = within(items).getAllByRole('listitem');
		expect(rows.map((r) => r.textContent?.replace(/\s+/g, ' ').trim())).toEqual(['Item 1: finished Open run of item 1', 'Item 2: failed Open run of item 2', 'Item 3: skipped']);
		expect(within(rows[1]).getByRole('link').getAttribute('href')).toBe('/p?tab=workflows&run=c2');
	});
});

describe('the run page’s permission mode chip (IMM-3236)', () => {
	it('names a run in Auto', async () => {
		get.mockResolvedValue({ ...base, id: 'top', workflow_name: 'Deliver', permission_mode: 'auto' });
		show('top');
		expect((await screen.findByTestId('run-mode-chip')).textContent).toBe('Permission mode: Auto');
	});

	it('names a run in Auto-accept edits', async () => {
		get.mockResolvedValue({ ...base, id: 'top', workflow_name: 'Deliver', permission_mode: 'accept_edits' });
		show('top');
		expect((await screen.findByTestId('run-mode-chip')).textContent).toBe('Permission mode: Auto-accept edits');
	});

	it('shows nothing for Ask or an inherited mode (null)', async () => {
		for (const permission_mode of ['ask', null]) {
			get.mockResolvedValue({ ...base, id: 'top', workflow_name: 'Deliver', permission_mode });
			show('top');
			await screen.findByRole('heading', { name: 'Deliver' });
			expect(screen.queryByTestId('run-mode-chip')).toBeNull();
			cleanup();
		}
	});
});

describe('the run page’s graph (IMM-3248)', () => {
	it('draws the snapshot on the editor graph, and lists the steps when it can’t be drawn', async () => {
		const step = (id: string, name: string, position: number) => ({ id, name, position, prompt: '', answers: [] });
		get.mockResolvedValue({ ...base, id: 'top', workflow_name: 'Deliver', snapshot: { ...base.snapshot, steps: [step('a', 'Code', 0)] }, steps: [{ id: 'e1', seq: 0, step_id: 'a', step_name: 'Code', status: 'finished', answer: 'Any', error: '' }] });
		show('top');
		expect(await screen.findByTestId('run-graph')).toBeTruthy();
		cleanup();
		get.mockResolvedValue({ ...base, id: 'top', workflow_name: 'Deliver', snapshot: { ...base.snapshot, steps: [step('a', 'Code', 0), step('a', 'Again', 1)] }, steps: [] });
		show('top');
		expect((await screen.findByTestId('run-steps-fallback')).textContent).toContain('Code');
		expect(screen.queryByTestId('run-graph')).toBeNull();
	});
});

// IMM-3350: the project's Workflows page keeps its chrome; Home's main pane (chrome off) shows none.
describe('the run page chrome (IMM-3350)', () => {
	const runs: Record<string, unknown> = {
		top: { ...base, id: 'top', workflow_name: 'Deliver' },
		leaf: { ...base, id: 'leaf', workflow_name: 'Issue flow', parent_run_id: 'top', root_run_id: 'top' }
	};
	beforeEach(() => get.mockImplementation(async (id: string) => runs[id]));

	it('on its own page: Back to runs, the ancestry breadcrumb and a visible run heading', async () => {
		show('leaf');
		const heading = await screen.findByRole('heading', { level: 2, name: 'Issue flow' });
		expect(heading.classList.contains('visually-hidden')).toBe(false);
		expect(screen.getByRole('link', { name: 'Back to runs' })).toBeTruthy();
		expect(await screen.findByRole('navigation', { name: 'Run ancestry' })).toBeTruthy();
	});

	it('with chrome off: no Back to runs, the heading for screen readers only', async () => {
		show('leaf', { chrome: false });
		const heading = await screen.findByRole('heading', { level: 2, name: 'Issue flow' });
		expect(heading.classList.contains('visually-hidden')).toBe(true);
		// The region keeps its name from the hidden heading.
		expect(screen.getByRole('region', { name: 'Issue flow' })).toBeTruthy();
		expect(screen.queryByRole('link', { name: 'Back to runs' })).toBeNull();
	});
});

describe('going into a child run in place (IMM-3557)', () => {
	const runs: Record<string, unknown> = {
		top: { ...base, id: 'top', workflow_name: 'Epic flow', steps: [{ id: 'x1', step_id: 's', step_name: 'Implement', status: 'finished', seq: 1 }], children: [{ id: 'mid', parent_step_execution_id: 'x1', item_index: 1, item: 'two', status: 'finished', workflow_name: 'Epic flow: implement', error: '' }] },
		mid: { ...base, id: 'mid', workflow_name: 'Epic flow: implement', parent_run_id: 'top', root_run_id: 'top' }
	};
	beforeEach(() => {
		goto.mockClear();
		get.mockImplementation(async (id: string) => runs[id]);
	});

	it('names each level by the step opened, and says where Back goes, on Home’s pane too', async () => {
		show('mid', { chrome: false });
		const nav = await screen.findByRole('navigation', { name: 'Run ancestry' });
		await within(nav).findByText('Epic flow');
		expect(within(nav).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['Epic flow', '/p?tab=workflows&run=top']]);
		expect(within(nav).getByText('Implement, item 2').getAttribute('aria-current')).toBe('page');
		const back = screen.getByTestId('back-to-parent');
		expect(back.textContent).toContain('Back to Epic flow');
		expect(back.getAttribute('href')).toBe('/p?tab=workflows&run=top');
	});

	it('goes up a level on Escape, but not from a field or on a top run', async () => {
		show('mid');
		await within(await screen.findByRole('navigation', { name: 'Run ancestry' })).findByText('Epic flow');
		await fireEvent.keyDown(document.body, { key: 'Escape' });
		expect(goto).toHaveBeenCalledWith('/p?tab=workflows&run=top');
		goto.mockClear();
		const field = document.createElement('input');
		document.body.append(field);
		await fireEvent.keyDown(field, { key: 'Escape' });
		expect(goto).not.toHaveBeenCalled();
		field.remove();
		cleanup();
		show('top');
		await screen.findByRole('heading', { level: 2, name: 'Epic flow' });
		await fireEvent.keyDown(document.body, { key: 'Escape' });
		expect(goto).not.toHaveBeenCalled();
	});
});

describe('the run view’s layout (IMM-3549)', () => {
	const gateSnap = {
		name: 'x', description: '', workflow_id: 'w',
		inputs: [{ name: 'epic', label: 'Epic', type: 'text' }, { name: 'ok', label: 'Merge', type: 'yes_no' }],
		steps: [{ id: 'g', name: 'Sign off', kind: 'approval', position: 0, prompt: 'Ship it?', answers: [{ id: 'a1', label: 'Approve', condition: '' }] }],
		links: []
	};
	const waiting = { ...base, id: 'top', workflow_name: 'Deliver', status: 'waiting', waiting_gates: 1, inputs: { epic: 'IMM-1', ok: 'true' }, snapshot: gateSnap, steps: [{ id: 'e-g', step_id: 'g', step_name: 'Sign off', status: 'waiting', step_kind: 'approval', seq: 1, answer: '', error: '' }] };

	it('puts gates behind an "Answer gate (N)" button by the status, which opens them', async () => {
		get.mockResolvedValue(waiting);
		show('top', { canRun: true });
		const button = await screen.findByRole('button', { name: 'Answer gate (1)' });
		expect(button.getAttribute('aria-expanded')).toBe('false');
		// Nothing about the gate sits between the header and the graph until it is opened.
		expect(screen.queryByRole('region', { name: 'Gates waiting for an answer' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
		await fireEvent.click(button);
		const gates = screen.getByRole('region', { name: 'Gates waiting for an answer' });
		expect(within(gates).getByRole('button', { name: 'Approve' })).toBeTruthy();
		expect(button.getAttribute('aria-expanded')).toBe('true');
		await fireEvent.click(within(gates).getByRole('button', { name: 'Close' }));
		expect(screen.queryByRole('region', { name: 'Gates waiting for an answer' })).toBeNull();
	});

	it('shows no gate button when nothing waits', async () => {
		get.mockResolvedValue({ ...base, id: 'top', workflow_name: 'Deliver' });
		show('top');
		await screen.findByRole('heading', { name: 'Deliver' });
		expect(screen.queryByRole('button', { name: /Answer gate/ })).toBeNull();
	});

	it('keeps the inputs in a collapsed toggle in the header, and starts the graph right under it', async () => {
		get.mockResolvedValue(waiting);
		show('top', { canRun: true });
		const toggle = await screen.findByRole('button', { name: 'Inputs (2)' });
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		expect(toggle.closest('header')).toBeTruthy();
		// No inputs list in the page's flow; the graph is the header's next sibling but for error lines.
		expect(screen.queryByRole('heading', { name: 'Inputs' })).toBeNull();
		const header = toggle.closest('header') as HTMLElement;
		const graph = await screen.findByTestId('run-graph');
		expect(header.compareDocumentPosition(graph) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		const steps = screen.getByRole('heading', { name: 'Steps' });
		expect(graph.compareDocumentPosition(steps) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(screen.getByTestId('run-status').textContent?.trim()).toBe('Waiting for approval');
	});
});

describe('Edit workflow link (IMM-3553)', () => {
	it("links to the editor of the run's own workflow, a child run's included", async () => {
		const runs: Record<string, unknown> = {
			top: { ...base, id: 'top', workflow_name: 'Deliver', workflow_id: 'wf-top' },
			kid: { ...base, id: 'kid', workflow_name: 'Issue flow', workflow_id: 'wf-kid', parent_run_id: 'top', root_run_id: 'top' }
		};
		get.mockImplementation(async (id: string) => runs[id]);
		show('kid', { editorHref: (id: string) => `/orgs/acme/workflows/${id}/editor` });
		const link = await screen.findByTestId('edit-workflow');
		expect(link.getAttribute('href')).toBe('/orgs/acme/workflows/wf-kid/editor');
		expect(link.getAttribute('aria-label')).toBe('Edit workflow');
		expect(link.textContent).toContain('Edit workflow');
	});

	it('has no link without a target for the editor', async () => {
		get.mockResolvedValue({ ...base, id: 'top', workflow_name: 'Deliver', workflow_id: 'wf' });
		show('top');
		await screen.findByRole('heading', { name: 'Deliver' });
		expect(screen.queryByTestId('edit-workflow')).toBeNull();
	});
});

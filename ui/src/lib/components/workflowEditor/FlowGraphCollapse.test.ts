import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import type { WorkflowRunDetail, WorkflowRunStep } from '$lib/api/workflowRuns';
import FlowGraph, { type GraphRun } from './FlowGraph.svelte';
import { runGraph } from './runGraph';
import { collapseStorageKey } from './collapse.svelte';
import type { Flow, StepNode } from './flow';
import type { ForEachCalls } from './calls';

// IMM-3548: collapsing step cards to their type and title, in the editor and in run mode.

const node = (id: string, extra: Partial<StepNode> = {}): StepNode => ({ id, title: id.toUpperCase(), prompt: `do ${id}`, outcomes: [], ...extra });
const wfStep = node('w', { kind: 'workflow', callWorkflowId: 'w-fix', inputMap: {}, title: 'Call fix' } as Partial<StepNode>);
const flow = (): Flow => ({ rows: [{ id: 'r1', steps: [node('a')] }, { id: 'r2', steps: [node('b'), node('c')], mode: 'parallel' }, { id: 'r3', steps: [wfStep] }] });
const noop = () => {};
const base = { onchange: noop, ondelete: noop, onmove: noop, onadd: noop, onrowchange: noop, onforeach: noop, onremoveforeach: noop, ongiveoutcomes: noop };
const calls: ForEachCalls = {
	workflows: () => Promise.resolve([{ id: 'w-fix', name: 'Fix one issue', inputs: [] }]),
	steps: () => Promise.resolve([]),
	href: (id) => `/wf/${id}`,
	open: () => Promise.resolve(null),
	create: () => Promise.resolve(null)
};
const card = (title: string) => screen.getByText(title, { selector: '.title' }).closest('.card') as HTMLElement;

describe('collapsing cards (IMM-3548)', () => {
	beforeEach(() => localStorage.clear());
	afterEach(cleanup);

	it('collapses and expands one card, leaving the others, and says so with aria-expanded', async () => {
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-1', ...base });
		const a = card('A');
		expect(a.textContent).toContain('do a');
		const toggle = within(a).getByTestId('collapse-toggle');
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		expect(toggle.getAttribute('title')).toBe('Collapse A');
		await fireEvent.click(toggle);
		const after = card('A');
		expect(after.classList.contains('collapsed')).toBe(true);
		expect(within(after).getByTestId('collapse-toggle').getAttribute('aria-expanded')).toBe('false');
		expect(after.textContent).not.toContain('do a');
		// The type and the title stay; editing actions are gone until it is expanded.
		expect(within(after).getByTestId('collapsed-kind').textContent).toContain('Step');
		expect(within(after).queryByRole('button', { name: /More actions/ })).toBeNull();
		expect(card('B').textContent).toContain('do b');
		await fireEvent.click(within(after).getByTestId('collapse-toggle'));
		expect(card('A').textContent).toContain('do a');
		expect(within(card('A')).getByRole('button', { name: /More actions for A/ })).toBeTruthy();
	});

	it('collapses and expands every card with Collapse all and Expand all', async () => {
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-1', ...base });
		await fireEvent.click(screen.getByTestId('collapse-all'));
		for (const t of ['A', 'B', 'C', 'Call fix']) expect(card(t).classList.contains('collapsed')).toBe(true);
		expect((screen.getByTestId('collapse-all') as HTMLButtonElement).disabled).toBe(true);
		await fireEvent.click(screen.getByTestId('expand-all'));
		for (const t of ['A', 'B', 'C', 'Call fix']) expect(card(t).classList.contains('collapsed')).toBe(false);
	});

	it("collapses a group's members from the group's own button", async () => {
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-1', ...base });
		const label = screen.getByRole('group', { name: 'How this group runs' });
		await fireEvent.click(within(label).getByTestId('collapse-toggle'));
		expect(card('B').classList.contains('collapsed')).toBe(true);
		expect(card('C').classList.contains('collapsed')).toBe(true);
		expect(card('A').classList.contains('collapsed')).toBe(false);
		expect(within(label).getByTestId('collapse-toggle').getAttribute('aria-expanded')).toBe('false');
	});

	it('shows "Run workflow: <name>" on a collapsed Workflow step, from the called workflows', async () => {
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-1', ...base });
		await fireEvent.click(within(card('Call fix')).getByTestId('collapse-toggle'));
		const c = card('Call fix');
		expect(within(c).getByTestId('collapsed-kind').textContent).toContain('Workflow');
		expect(await within(c).findByText('Run workflow: Fix one issue')).toBeTruthy();
		expect(within(c).queryByRole('combobox')).toBeNull();
	});

	it('remembers the collapsed cards per workflow in localStorage and restores them', async () => {
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-1', ...base });
		await fireEvent.click(within(card('A')).getByTestId('collapse-toggle'));
		expect(JSON.parse(localStorage.getItem(collapseStorageKey('wf-1'))!)).toEqual(['a']);
		expect(localStorage.getItem(collapseStorageKey('wf-2'))).toBeNull();
		cleanup();
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-1', ...base });
		expect(card('A').classList.contains('collapsed')).toBe(true);
		expect(card('B').classList.contains('collapsed')).toBe(false);
		cleanup();
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-2', ...base });
		expect(card('A').classList.contains('collapsed')).toBe(false);
		// Expanding everything forgets the key.
		cleanup();
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-1', ...base });
		await fireEvent.click(screen.getByTestId('expand-all'));
		expect(localStorage.getItem(collapseStorageKey('wf-1'))).toBeNull();
	});

	it('ignores a damaged stored value', () => {
		localStorage.setItem(collapseStorageKey('wf-1'), '{not json');
		render(FlowGraph, { flow: flow(), calls, collapseKey: 'wf-1', ...base });
		expect(card('A').classList.contains('collapsed')).toBe(false);
	});
});

describe('collapsed cards in run mode (IMM-3548)', () => {
	beforeEach(() => localStorage.clear());
	afterEach(cleanup);

	const f: Flow = { rows: [{ id: 'r1', steps: [node('a')] }, { id: 'r2', steps: [node('b')] }] };
	const server = new Map([['a', 'a'], ['b', 'b']]);
	const snapshot = { steps: ['a', 'b'].map((id, i) => ({ id, name: id, position: i, kind: 'prompt' })), links: [] } as unknown as WorkflowRunDetail['snapshot'];
	const exec = (step: string, status: WorkflowRunStep['status'], n: number) => ({ id: `x${n}`, seq: n, step_id: step, step_name: step, step_kind: 'prompt', status, answer: '', error: '', branch: '', created_at: '' }) as WorkflowRunStep;
	const menu = createRawSnippet(() => ({ render: () => '<p>menu</p>' }));

	it('keeps the state indicator and the run menu on a card collapsed from the editor', async () => {
		localStorage.setItem(collapseStorageKey('wf-1'), JSON.stringify(['a', 'b']));
		const graph = runGraph(f, (id) => server.get(id), { status: 'running', snapshot, steps: [exec('a', 'finished', 0), exec('b', 'failed', 1)], children: [] } as unknown as WorkflowRunDetail);
		const run: GraphRun = { graph, now: 0, menu };
		render(FlowGraph, { flow: f, readonly: true, run, collapseKey: 'wf-1', ...base });
		const a = card('A');
		expect(a.classList.contains('collapsed')).toBe(true);
		expect(a.textContent).not.toContain('do a');
		expect(within(a).getByTestId('collapsed-kind').textContent).toContain('Step');
		expect(within(a).getByTestId('run-badge').className).toContain('finished');
		expect(within(card('B')).getByTestId('run-badge').className).toContain('failed');
		// Its run details still open from the badge.
		await fireEvent.click(within(a).getByTestId('run-badge'));
		expect(screen.getByRole('region', { name: 'Run details for A' }) ?? screen.getByRole('dialog', { name: 'Run details for A' })).toBeTruthy();
		// And it can be expanded in the run view too.
		await fireEvent.click(within(a).getByTestId('collapse-toggle'));
		expect(card('A').textContent).toContain('do a');
		expect(JSON.parse(localStorage.getItem(collapseStorageKey('wf-1'))!)).toEqual(['b']);
	});
});

describe('collapse store', () => {
	it('works without a workflow id, for the page only', async () => {
		localStorage.clear();
		render(FlowGraph, { flow: flow(), calls, ...base });
		await fireEvent.click(screen.getByTestId('collapse-all'));
		expect(card('A').classList.contains('collapsed')).toBe(true);
		expect(localStorage.length).toBe(0);
		cleanup();
	});
});

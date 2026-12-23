import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { renderOpen } from '$lib/testing/openValues';
import ForEachPanel from './ForEachPanel.svelte';
import MinimalGraph from './MinimalGraph.svelte';
import type { ForEachCalls } from './calls';
import type { Flow, ForEach, OutputFieldDraft, Row, StepNode } from './flow';

// IMM-3602: a for-each's settings in a panel, opened from its frame header on the minimal graph.

const items: OutputFieldDraft = { id: 'f', label: 'Tasks', type: 'text', list: true, description: '' };
const st = (id: string, extra: Partial<StepNode> = {}): StepNode => ({ id, title: id, prompt: '', outcomes: [], ...extra });
const each = (extra: Partial<ForEach> = {}): ForEach => ({ stepId: 'a', fieldId: 'f', concurrency: 2, workflowId: null, inputMap: {}, name: 'Each task', ...extra });
const flowOf = (fe: ForEach, body?: Row[]): Flow => ({
	rows: [
		{ id: 'row-1', steps: [st('a', { outcomes: [{ id: 'o', label: null, fields: [items] }] })] },
		{ id: 'row-2', steps: [], forEach: { ...fe, body } },
		{ id: 'row-3', steps: [st('z')] }
	] as Row[]
});
const calls = (): ForEachCalls => ({
	workflows: vi.fn(async () => [{ id: 'wf-1', name: 'Implement', inputs: [{ name: 'item' }] }]),
	steps: vi.fn(async () => ['Plan', 'Build']),
	href: (id: string) => `/wf/${id}`,
	open: vi.fn(async () => null),
	create: vi.fn(async () => null)
});

function setup(flow: Flow, extra: Record<string, unknown> = {}) {
	const props = {
		row: flow.rows[1],
		flow,
		calls: calls(),
		inBody: true,
		onrowchange: vi.fn(),
		onrowyield: vi.fn(),
		onrowthen: vi.fn(),
		onremoveforeach: vi.fn(),
		onunyieldcall: vi.fn(),
		onclose: vi.fn(),
		...extra
	};
	renderOpen(ForEachPanel, { props });
	return props;
}

describe('ForEachPanel (IMM-3602)', () => {
	afterEach(cleanup);

	it('names the list and edits the name', async () => {
		const p = setup(flowOf(each()));
		expect(screen.getByRole('dialog', { name: 'For each settings' })).toBeTruthy();
		expect(screen.getByText('Tasks')).toBeTruthy();
		const name = screen.getByRole('textbox', { name: 'For each name' });
		await fireEvent.input(name, { target: { value: 'Every task' } });
		await fireEvent.blur(name);
		expect(p.onrowchange).toHaveBeenCalledWith('row-2', { forEach: expect.objectContaining({ name: 'Every task' }) });
	});

	it('sets items at a time, the stop answer and the time limit', async () => {
		const body: Row[] = [{ id: 'row-9', steps: [st('b', { outcomes: [{ id: 'ob', label: 'Done', fields: [] }] })] }];
		const p = setup(flowOf(each(), body));
		await fireEvent.change(screen.getByRole('combobox', { name: 'Items at a time' }), { target: { value: '3' } });
		expect(p.onrowchange).toHaveBeenLastCalledWith('row-2', { forEach: expect.objectContaining({ concurrency: 3 }) });
		await fireEvent.change(screen.getByRole('combobox', { name: 'Stops on' }), { target: { value: 'Done' } });
		expect(p.onrowchange).toHaveBeenLastCalledWith('row-2', { forEach: expect.objectContaining({ stopAnswer: 'Done' }) });
		const time = screen.getByRole('textbox', { name: /Time limit of Each task/ });
		await fireEvent.input(time, { target: { value: '30' } });
		await fireEvent.change(time);
		expect(p.onrowchange).toHaveBeenLastCalledWith('row-2', { forEach: expect.objectContaining({ timeLimit: expect.anything() }) });
	});

	it('yields in a body, and says what the body yields', async () => {
		const p = setup(flowOf(each(), [{ id: 'row-9', steps: [st('b', { yield: true })] }]));
		expect(screen.getByTestId('foreach-yields').textContent).toContain('Yields: b');
		await fireEvent.click(screen.getByRole('button', { name: /Yield/ }));
		expect(p.onrowyield).toHaveBeenCalledWith('row-2', true);
	});

	it('offers no Yield at the top level', () => {
		setup(flowOf(each()), { inBody: false });
		expect(screen.queryByRole('button', { name: /Yield/ })).toBeNull();
	});

	it('removes the for-each and routes its own output', async () => {
		const p = setup(flowOf(each()));
		await fireEvent.click(screen.getByRole('button', { name: 'Remove for each over Tasks' }));
		expect(p.onremoveforeach).toHaveBeenCalledWith('row-2');
		await fireEvent.click(screen.getByTestId('output-node'));
		expect(screen.getByRole('menu')).toBeTruthy();
	});

	it('picks a workflow for the call form, and stops yielding', async () => {
		const p = setup(flowOf(each({ workflowId: 'wf-1', inputMap: { item: '{{item}}' } })));
		expect(screen.getByTestId('foreach-body')).toBeTruthy();
		expect(await screen.findByText('Implement')).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Yield Workflow step' }));
		expect(p.onunyieldcall).toHaveBeenCalledWith('row-2');
	});

	it('is read-only: no remove, controls disabled', () => {
		setup(flowOf(each()), { readonly: true });
		expect(screen.queryByRole('button', { name: /Remove for each/ })).toBeNull();
		expect((screen.getByRole('combobox', { name: 'Items at a time' }) as HTMLSelectElement).disabled).toBe(true);
	});

	it('Close and Escape close it', async () => {
		const p = setup(flowOf(each()));
		await fireEvent.click(screen.getByRole('button', { name: 'Close' }));
		await fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
		expect(p.onclose).toHaveBeenCalledTimes(2);
	});
});

describe('MinimalGraph for-each header (IMM-3602)', () => {
	beforeEach(() => {
		vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
	});
	afterEach(() => {
		cleanup();
		vi.unstubAllGlobals();
	});

	it('selects a frame on click and Enter, and outlines the selected one', async () => {
		const onselectrow = vi.fn();
		const flow = flowOf(each(), [{ id: 'row-9', steps: [st('b')] }]);
		const { container, rerender } = render(MinimalGraph, { flow, onselectrow });
		const head = container.querySelector<HTMLElement>('[data-fhead="row-2"]')!;
		await fireEvent.click(head);
		expect(onselectrow).toHaveBeenCalledWith('row-2');
		await fireEvent.keyDown(head, { key: 'Enter' });
		expect(onselectrow).toHaveBeenCalledTimes(2);
		expect(screen.getByTestId('foreach-frame').classList.contains('selected')).toBe(false);
		await rerender({ flow, onselectrow, selectedRow: 'row-2' });
		expect(screen.getByTestId('foreach-frame').classList.contains('selected')).toBe(true);
	});

	it('Escape and Close return focus to the frame header', async () => {
		const flow = flowOf(each(), [{ id: 'row-9', steps: [st('b')] }]);
		const { container } = render(MinimalGraph, { flow, onselectrow: vi.fn() });
		renderOpen(ForEachPanel, { props: { row: flow.rows[1], flow, onrowchange: vi.fn(), onclose: vi.fn() } });
		const head = container.querySelector<HTMLElement>('[data-fhead="row-2"]')!;
		await fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
		await waitFor(() => expect(document.activeElement).toBe(head));
		(document.activeElement as HTMLElement).blur();
		await fireEvent.click(screen.getByRole('button', { name: 'Close' }));
		await waitFor(() => expect(document.activeElement).toBe(head));
	});
});

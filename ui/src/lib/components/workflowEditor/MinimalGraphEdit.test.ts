import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import { fromServer, type Saved } from './serverFlow';
import type { Flow } from './flow';
import { graphModel } from './graphModel';
import { fitLayout } from './graphLayout';
import { shownBands, type SectionDraft, type SectionOps } from './sections';
import { dropMark, dropSnapshot, nudgeTarget, rowSpans } from './graphDrop';
import MinimalGraph from './MinimalGraph.svelte';

/** IMM-3590: drag-to-reorder and section editing on the minimal graph, through the renderer. */
const step = (id: string) => ({ id, title: id, prompt: '', outcomes: [] });
const flow: Flow = { rows: [{ id: 'row-a', steps: [step('a')] }, { id: 'row-b', steps: [step('b')] }, { id: 'row-c', steps: [step('c')] }, { id: 'row-d', steps: [step('d')] }] };
const sections: SectionDraft[] = [
	{ key: 's1', name: 'Gather', color: 'teal', first: 'a' },
	{ key: 's2', name: 'Consolidate', color: 'amber', first: 'c' }
];
const group: Flow = { rows: [{ id: 'row-a', steps: [step('a')] }, { id: 'row-g', steps: [step('g1'), step('g2')], mode: 'parallel' }, { id: 'row-z', steps: [step('z')] }] };

function ops(): SectionOps {
	return { add: vi.fn(), addAtEnd: vi.fn(), rename: vi.fn(), recolor: vi.fn(), move: vi.fn(), remove: vi.fn() };
}

/** A card's box from its slot's inline position. */
function box(id: string) {
	const slot = document.querySelector(`[data-step="${id}"]`)!.closest('.slot') as HTMLElement;
	const x = parseFloat(slot.style.left);
	const y = parseFloat(slot.style.top);
	const w = parseFloat(slot.style.width);
	// jsdom has no layout: the card is the layout's own height.
	const l = fitLayout(graphModel(current, { sections: currentSections }), Infinity);
	const h = l.boxes.find((b) => b.id === id)!.h;
	return { x, y, w, h, cx: x + w / 2, cy: y + h / 2, right: x + w, bottom: y + h };
}

let current: Flow = flow;
let currentSections: SectionDraft[] = [];

const ptr = (type: string, x: number, y: number, extra: MouseEventInit = {}) => new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 0, buttons: type === 'pointerup' ? 0 : 1, ...extra });
function drag(id: string, to: { x: number; y: number }, opts: { release?: boolean; shift?: boolean } = {}) {
	const b = box(id);
	const card = document.querySelector(`[data-step="${id}"]`)!;
	card.dispatchEvent(ptr('pointerdown', b.cx, b.cy, { shiftKey: opts.shift }));
	window.dispatchEvent(ptr('pointermove', b.cx + 1, b.cy));
	window.dispatchEvent(ptr('pointermove', to.x, to.y));
	if (opts.release !== false) window.dispatchEvent(ptr('pointerup', to.x, to.y));
}

function setup(f: Flow, extra: Record<string, unknown> = {}, secs: SectionDraft[] = []) {
	current = f;
	currentSections = secs;
	const onmove = vi.fn();
	const onmoverow = vi.fn();
	render(MinimalGraph, { flow: f, sections: secs, onmove, onmoverow, ...extra });
	return { onmove, onmoverow };
}

describe('MinimalGraph reorder (IMM-3590)', () => {
	beforeEach(() => {
		vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
	});
	afterEach(() => {
		cleanup();
		vi.unstubAllGlobals();
	});

	it('drops a card between two ranks as a row of its own, with a bar where it lands', async () => {
		const { onmove } = setup(flow);
		const a = box('a');
		const b = box('b');
		drag('d', { x: a.cx, y: (a.bottom + b.y) / 2 }, { release: false });
		expect(await screen.findByTestId('drop-mark')).toBeTruthy();
		window.dispatchEvent(ptr('pointerup', a.cx, (a.bottom + b.y) / 2));
		expect(onmove).toHaveBeenCalledWith('d', { kind: 'row', before: 'row-b' });
		await waitFor(() => expect(screen.queryByTestId('drop-mark')).toBeNull());
	});

	it('drops beside a sibling to join its group', () => {
		const { onmove } = setup(flow);
		const b = box('b');
		drag('d', { x: b.right + 20, y: b.cy });
		expect(onmove).toHaveBeenCalledWith('d', { kind: 'beside', stepId: 'b', side: 'after' });
	});

	it('drops past the last rank to the end', () => {
		const { onmove } = setup(flow);
		const d = box('d');
		drag('a', { x: d.cx, y: d.bottom + 30 });
		expect(onmove).toHaveBeenCalledWith('a', { kind: 'row', before: null });
	});

	it('does not drag below a few pixels, so a click still selects', async () => {
		const onselect = vi.fn();
		const { onmove } = setup(flow, { onselect });
		const card = screen.getAllByTestId('minimal-card')[1];
		const b = box('b');
		card.dispatchEvent(ptr('pointerdown', b.cx, b.cy));
		window.dispatchEvent(ptr('pointermove', b.cx + 1, b.cy));
		window.dispatchEvent(ptr('pointerup', b.cx + 1, b.cy));
		await fireEvent.click(card);
		expect(onmove).not.toHaveBeenCalled();
		expect(onselect).toHaveBeenCalledWith('b');
	});

	it('Escape cancels a drag and the click that ends one does not select', async () => {
		const onselect = vi.fn();
		const { onmove } = setup(flow, { onselect });
		const a = box('a');
		drag('d', { x: a.cx, y: a.y - 10 }, { release: false });
		await fireEvent.keyDown(window, { key: 'Escape' });
		expect(onmove).not.toHaveBeenCalled();
		expect(screen.queryByTestId('drop-mark')).toBeNull();
		drag('d', { x: a.cx, y: a.y - 10 });
		await fireEvent.click(document.querySelector('[data-step="d"]')!);
		expect(onselect).not.toHaveBeenCalled();
	});

	it('is for editing only: a read-only graph, or one with no move handler, does not drag', () => {
		const { onmove } = setup(flow, { readonly: true });
		const a = box('a');
		drag('d', { x: a.cx, y: a.y - 10 });
		expect(onmove).not.toHaveBeenCalled();
		expect(screen.queryByTestId('drop-hint')).toBeNull();
	});

	it('Shift drags the whole group the card is in', () => {
		const { onmove, onmoverow } = setup(group);
		const a = box('a');
		drag('g1', { x: a.cx, y: a.y - 10 }, { shift: true });
		expect(onmove).not.toHaveBeenCalled();
		expect(onmoverow).toHaveBeenCalledWith('row-g', { kind: 'row', before: 'row-a' });
	});

	it('drags a for-each by its header as a row', () => {
		const loop: Flow = { rows: [{ id: 'row-a', steps: [step('a')] }, { id: 'fe', steps: [], forEach: { name: 'Each', fieldId: 'f', stepId: 'a', concurrency: 1, body: [{ id: 'in', steps: [step('inner')] }] } as never }] };
		const { onmoverow } = setup(loop);
		const head = document.querySelector('[data-grip="fe"]')!;
		const a = box('a');
		head.dispatchEvent(ptr('pointerdown', 10, 400));
		window.dispatchEvent(ptr('pointermove', 12, 380));
		window.dispatchEvent(ptr('pointermove', a.cx, a.y - 10));
		window.dispatchEvent(ptr('pointerup', a.cx, a.y - 10));
		expect(onmoverow).toHaveBeenCalledWith('fe', { kind: 'row', before: 'row-a' });
	});

	it('moves a focused card one place with Alt+arrow, a whole group with Shift too, and not past the ends', async () => {
		const { onmove, onmoverow } = setup(flow);
		const card = (id: string) => document.querySelector(`[data-step="${id}"]`)!;
		await fireEvent.keyDown(card('a'), { key: 'ArrowUp', altKey: true });
		expect(onmove).not.toHaveBeenCalled();
		await fireEvent.keyDown(card('a'), { key: 'ArrowDown', altKey: true });
		expect(onmove).toHaveBeenLastCalledWith('a', { kind: 'row', before: 'row-c' });
		await fireEvent.keyDown(card('d'), { key: 'ArrowUp', altKey: true });
		expect(onmove).toHaveBeenLastCalledWith('d', { kind: 'row', before: 'row-c' });
		await fireEvent.keyDown(card('d'), { key: 'ArrowDown', altKey: true });
		expect(onmove).toHaveBeenCalledTimes(2);
		cleanup();
		const g = setup(group);
		await fireEvent.keyDown(document.querySelector('[data-step="g1"]')!, { key: 'ArrowDown', altKey: true, shiftKey: true });
		expect(g.onmoverow).toHaveBeenCalledWith('row-g', { kind: 'row', before: null });
		await fireEvent.keyDown(document.querySelector('[data-step="g1"]')!, { key: 'ArrowUp', altKey: true });
		expect(g.onmove).toHaveBeenCalledWith('g1', { kind: 'row', before: 'row-g' });
		expect(onmoverow).not.toHaveBeenCalled();
	});

	it('offers Move up and Move down from the card menu', async () => {
		const { onmove } = setup(flow);
		await fireEvent.contextMenu(document.querySelector('[data-step="b"]')!);
		const menu = await screen.findByRole('menu');
		expect(within(menu).getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['Move up', 'Move down']);
		await fireEvent.click(within(menu).getByRole('menuitem', { name: 'Move down' }));
		expect(onmove).toHaveBeenCalledWith('b', { kind: 'row', before: 'row-d' });
		expect(screen.queryByRole('menu')).toBeNull();
	});
});

describe('MinimalGraph sections (IMM-3590)', () => {
	beforeEach(() => {
		vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
	});
	afterEach(() => {
		cleanup();
		vi.unstubAllGlobals();
	});

	it('draws a band per section in its tone with its label, and the initial section above the first', () => {
		setup(flow, {}, [sections[1]]);
		const bands = screen.getAllByTestId('section-band');
		expect(bands.map((b) => b.dataset.color)).toEqual(['gray', 'amber']);
		expect(bands[1].style.getPropertyValue('--tone')).toBe('var(--tone-amber)');
		expect(screen.getAllByTestId('section-label').map((l) => l.textContent?.trim())).toEqual(['Section 1', 'Consolidate']);
	});

	it('draws no band with no sections', () => {
		setup(flow);
		expect(screen.queryAllByTestId('section-band')).toHaveLength(0);
	});

	it('renames, recolours and removes a section from its label, and not when read-only', async () => {
		const o = ops();
		setup(flow, { sectionOps: o }, sections);
		await fireEvent.click(screen.getByText('Consolidate'));
		const field = screen.getByRole('textbox', { name: 'Section name' });
		await fireEvent.input(field, { target: { value: 'Merge' } });
		await fireEvent.keyDown(field, { key: 'Enter' });
		expect(o.rename).toHaveBeenCalledWith('s2', 'Merge');
		await fireEvent.click(screen.getByRole('button', { name: /Colour of section Gather/ }));
		await fireEvent.click(screen.getAllByRole('radio', { name: 'Red' })[0]);
		expect(o.recolor).toHaveBeenCalledWith('s1', 'red');
		await fireEvent.click(screen.getByRole('button', { name: /Colour of section Gather/ }));
		await fireEvent.click(screen.getByRole('button', { name: 'Delete section' }));
		expect(o.remove).toHaveBeenCalledWith('s1');
		cleanup();
		setup(flow, { sectionOps: o, readonly: true }, sections);
		expect(screen.queryByTitle('Rename this section')).toBeNull();
	});

	it('starts a section, or moves a boundary, from a step\'s menu', async () => {
		const o = ops();
		setup(flow, { sectionOps: o }, sections);
		await fireEvent.contextMenu(document.querySelector('[data-step="b"]')!);
		let menu = await screen.findByRole('menu');
		expect(within(menu).getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['Move up', 'Move down', 'New section here', 'Start “Gather” here', 'Start “Consolidate” here']);
		await fireEvent.click(within(menu).getByRole('menuitem', { name: 'New section here' }));
		expect(o.add).toHaveBeenCalledWith('row-b');
		await fireEvent.contextMenu(document.querySelector('[data-step="d"]')!);
		menu = await screen.findByRole('menu');
		await fireEvent.click(within(menu).getByRole('menuitem', { name: 'Start “Consolidate” here' }));
		expect(o.move).toHaveBeenCalledWith('s2', 'row-d');
	});

	it('moves a step into or out of a section by where it is dropped relative to the label', () => {
		const { onmove } = setup(flow, {}, sections);
		const b = box('b');
		const c = box('c');
		// Just above the label: the section above (Gather). Just under it, on the row: Consolidate.
		drag('d', { x: c.cx, y: c.y - 19 });
		expect(onmove).toHaveBeenLastCalledWith('d', { kind: 'row', before: 'row-c', section: 's1' });
		drag('d', { x: c.cx, y: c.y - 4 });
		expect(onmove).toHaveBeenLastCalledWith('d', { kind: 'row', before: 'row-c', section: 's2' });
		expect(b.bottom).toBeLessThan(c.y);
	});

	it('names the section a drop lands in on its bar', async () => {
		setup(flow, {}, sections);
		const c = box('c');
		drag('d', { x: c.cx, y: c.y - 4 }, { release: false });
		expect((await screen.findByTestId('drop-mark')).dataset.section).toBe('s2');
		window.dispatchEvent(ptr('pointerup', c.cx, c.y - 4));
	});
});

describe('graphDrop', () => {
	const layout = (f: Flow, s: SectionDraft[] = []) => fitLayout(graphModel(f, { sections: s }), Infinity);

	it('nudges one place, out of a group, and not past the ends', () => {
		expect(nudgeTarget(flow, 'a', 'step', 'up')).toBeNull();
		expect(nudgeTarget(flow, 'b', 'step', 'up')).toEqual({ kind: 'row', before: 'row-a' });
		expect(nudgeTarget(flow, 'b', 'step', 'down')).toEqual({ kind: 'row', before: 'row-d' });
		expect(nudgeTarget(flow, 'd', 'step', 'down')).toBeNull();
		expect(nudgeTarget(group, 'g2', 'step', 'up')).toEqual({ kind: 'row', before: 'row-g' });
		expect(nudgeTarget(group, 'row-g', 'row', 'up')).toEqual({ kind: 'row', before: 'row-a' });
		expect(nudgeTarget(flow, 'zz', 'step', 'up')).toBeNull();
	});

	it('snapshots every card but the dragged one, rows by centre, and keeps a dragged section start reachable', () => {
		const l = layout(flow, sections);
		const bands = shownBands(flow, sections);
		const snap = dropSnapshot(flow, l, bands, { kind: 'step', id: 'c' });
		expect(snap.cards.map((c) => c.stepId)).toEqual(['a', 'b', 'd']);
		// c's row holds only c and starts Consolidate: it stays, standing for the row after it.
		expect(snap.rows.map((r) => r.rowId)).toEqual(['row-a', 'row-b', 'row-d', 'row-d']);
		expect(snap.rows.find((r) => r.section === 's2')?.rowId).toBe('row-d');
		expect(snap.width).toBe(l.width);
	});

	it('marks a row drop across the graph between its neighbours, and beside a card as a bar', () => {
		const l = layout(flow);
		const spans = rowSpans(flow, l);
		const m = dropMark(flow, l, { kind: 'row', before: 'row-b' }, { kind: 'step', id: 'd' })!;
		expect(m.w).toBe(l.width);
		expect(m.y).toBeGreaterThan(spans[0].box.bottom - 2);
		expect(m.y).toBeLessThan(spans[1].box.top);
		const side = dropMark(flow, l, { kind: 'beside', stepId: 'b', side: 'before' }, { kind: 'step', id: 'd' })!;
		expect(side.h).toBe(spans[1].box.bottom - spans[1].box.top);
		expect(dropMark(flow, l, { kind: 'row', before: 'gone' }, { kind: 'step', id: 'd' })).toBeNull();
	});
});

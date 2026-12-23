import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import type { Flow, StepNode } from './flow';
import { collapseStorageKey } from './collapse.svelte';
import { rowKey, sectionKey, stepKey } from './search';
import { graphModel } from './graphModel';
import { fitLayout } from './graphLayout';
import type { SectionDraft, SectionOps } from './sections';
import MinimalGraph from './MinimalGraph.svelte';

/** IMM-3603: Add a step / + Section, search marks, Collapse all / Expand all, and the Delete key on the minimal graph. */
const node = (id: string, extra: Partial<StepNode> = {}): StepNode => ({ id, title: id, prompt: '', outcomes: [], ...extra });
const withFields = (id: string): StepNode =>
	node(id, { outcomes: [{ id: `${id}-o`, label: null, fields: [{ id: 'f1', name: 'Name', type: 'text' }], then: undefined }] } as unknown as Partial<StepNode>);
const loop = (): Flow => ({
	rows: [
		{ id: 'r-a', steps: [withFields('a')] },
		{ id: 'r-fe', steps: [], forEach: { stepId: 'a', fieldId: 'f1', concurrency: 2, name: 'Each', body: [{ id: 'r-in', steps: [node('inner')] }] } as never },
		{ id: 'r-z', steps: [node('z')] }
	]
});
const sections: SectionDraft[] = [{ key: 's1', name: 'One', color: 'teal', first: 'a' }];
const ops = (): SectionOps => ({ add: vi.fn(), addAtEnd: vi.fn(), rename: vi.fn(), recolor: vi.fn(), move: vi.fn(), remove: vi.fn() });
const slot = (id: string) => document.querySelector<HTMLElement>(`.slot [data-step="${id}"]`)!.closest<HTMLElement>('.slot')!;

beforeEach(() => localStorage.clear());
afterEach(cleanup);

describe('add buttons', () => {
	it('adds a step at the top level and in a for-each body, and a section at the end', async () => {
		const onadd = vi.fn();
		const so = ops();
		render(MinimalGraph, { flow: loop(), onadd, sectionOps: so, sections });
		await fireEvent.click(screen.getByRole('button', { name: 'Add a step' }));
		expect(onadd).toHaveBeenLastCalledWith(null);
		await fireEvent.click(screen.getByRole('button', { name: 'Add a step to Each' }));
		expect(onadd).toHaveBeenLastCalledWith('r-fe');
		await fireEvent.click(screen.getByRole('button', { name: 'Add a section with a new step' }));
		expect(so.addAtEnd).toHaveBeenCalled();
	});

	it('draws none when readonly or without onadd', () => {
		render(MinimalGraph, { flow: loop(), readonly: true, onadd: vi.fn(), sectionOps: ops() });
		expect(screen.queryByRole('button', { name: /Add a/ })).toBeNull();
	});
});

describe('search', () => {
	let scrolled: Element[];
	beforeEach(() => {
		scrolled = [];
		Element.prototype.scrollIntoView = vi.fn(function (this: Element) {
			scrolled.push(this);
		});
	});

	it('marks nothing without a search', () => {
		render(MinimalGraph, { flow: loop() });
		expect(document.querySelectorAll('[data-search]')).toHaveLength(0);
	});

	it('rings the current match, marks others, dims cards, and scrolls the current one into view', async () => {
		const hits = new Set([stepKey('a'), stepKey('z'), rowKey('r-fe'), sectionKey('s1')]);
		const view = render(MinimalGraph, { flow: loop(), sections, search: { hits, current: stepKey('a') } });
		expect(slot('a').dataset.search).toBe('current');
		expect(slot('z').dataset.search).toBe('match');
		expect(slot('inner').dataset.search).toBe('dim');
		expect(document.querySelector<HTMLElement>('[data-testid="foreach-frame"]')!.dataset.search).toBe('match');
		await vi.waitFor(() => expect(scrolled).toEqual([slot('a')]));
		await view.rerender({ flow: loop(), sections, search: { hits, current: rowKey('r-fe') } });
		await vi.waitFor(() => expect(scrolled.at(-1)).toBe(document.querySelector('[data-testid="foreach-frame"]')));
	});

	it('unfolds a frame holding the current match', async () => {
		localStorage.setItem(collapseStorageKey('wf'), JSON.stringify(['r-fe']));
		render(MinimalGraph, { flow: loop(), collapseKey: 'wf', search: { hits: new Set([stepKey('inner')]), current: stepKey('inner') } });
		await vi.waitFor(() => expect(document.querySelector('[data-step="inner"]')).not.toBeNull());
	});
});

describe('collapse', () => {
	it('folds every for-each to its header and closes OUTPUTS, remembered under collapseKey; expand undoes it', async () => {
		render(MinimalGraph, { flow: loop(), collapseKey: 'wf' });
		const full = fitLayout(graphModel(loop()), Infinity).boxes.find((b) => b.id === 'r-fe')!.h;
		expect(document.querySelector('[data-step="inner"]')).not.toBeNull();
		await fireEvent.click(screen.getByTestId('collapse-all'));
		expect(document.querySelector('[data-step="inner"]')).toBeNull();
		expect(JSON.parse(localStorage.getItem(collapseStorageKey('wf'))!)).toEqual(['r-fe']);
		const frame = document.querySelector<HTMLElement>('[data-testid="foreach-frame"]')!;
		expect(parseFloat(frame.style.height)).toBeLessThan(full);
		expect(parseFloat(frame.style.height)).toBe(24);
		expect((screen.getByTestId('collapse-all') as HTMLButtonElement).disabled).toBe(true);
		await fireEvent.click(screen.getByTestId('expand-all'));
		expect(document.querySelector('[data-step="inner"]')).not.toBeNull();
		expect(localStorage.getItem(collapseStorageKey('wf'))).toBeNull();
	});

	it('opens every OUTPUTS list on Expand all', async () => {
		render(MinimalGraph, { flow: loop() });
		const toggle = () => document.querySelector('[data-testid="minimal-outputs"] button[aria-expanded]') as HTMLElement | null;
		const before = toggle()?.getAttribute('aria-expanded');
		await fireEvent.click(screen.getByTestId('expand-all'));
		expect(toggle()?.getAttribute('aria-expanded')).toBe('true');
		expect(before).not.toBe('true');
	});

	it('folds one frame with its own toggle', async () => {
		render(MinimalGraph, { flow: loop() });
		await fireEvent.click(screen.getByRole('button', { name: 'Collapse the for-each Each' }));
		expect(document.querySelector('[data-step="inner"]')).toBeNull();
	});

	it('does not also select the for-each when its header’s add or fold button is pressed (IMM-3587)', async () => {
		const onadd = vi.fn();
		const onselectrow = vi.fn();
		const onselect = vi.fn();
		render(MinimalGraph, { flow: loop(), onadd, onselectrow, onselect });
		await fireEvent.click(screen.getByRole('button', { name: 'Add a step to Each' }));
		expect(onadd).toHaveBeenCalledWith('r-fe');
		await fireEvent.click(screen.getByRole('button', { name: 'Collapse the for-each Each' }));
		expect(document.querySelector('[data-step="inner"]')).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Expand the for-each Each' }));
		expect(document.querySelector('[data-step="inner"]')).not.toBeNull();
		expect(onselectrow).not.toHaveBeenCalled();
		expect(onselect).not.toHaveBeenCalled();
		// The header itself still selects it.
		await fireEvent.click(document.querySelector<HTMLElement>('[data-fhead="r-fe"]')!);
		expect(onselectrow).toHaveBeenCalledExactlyOnceWith('r-fe');
	});
});

describe('Delete key', () => {
	it('deletes the selected card, but not from a field, readonly, or with nothing selected', async () => {
		const ondelete = vi.fn();
		const view = render(MinimalGraph, { flow: loop(), selected: 'z', ondelete });
		await fireEvent.keyDown(document.querySelector('[data-step="z"]')!, { key: 'Delete' });
		expect(ondelete).toHaveBeenCalledWith('z');
		ondelete.mockClear();
		const input = document.createElement('input');
		slot('z').append(input);
		await fireEvent.keyDown(input, { key: 'Delete' });
		expect(ondelete).not.toHaveBeenCalled();
		await view.rerender({ flow: loop(), selected: null, ondelete });
		await fireEvent.keyDown(document.querySelector('[data-step="z"]')!, { key: 'Delete' });
		await view.rerender({ flow: loop(), selected: 'z', ondelete, readonly: true });
		await fireEvent.keyDown(document.querySelector('[data-step="z"]')!, { key: 'Delete' });
		expect(ondelete).not.toHaveBeenCalled();
	});
});

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import MinimalGraph from './MinimalGraph.svelte';
import { OTHER_SCOPE_HINT } from './connect';
import type { Flow, Outcome, StepNode, Then } from './flow';

/** IMM-3588: connecting by dragging from a port on the minimal graph (the row list's FlowGraphConnect.test.ts, ported). */
const out = (id: string, label: string | null, then?: Then): Outcome => ({ id, label, fields: [], ...(then ? { then } : {}) });
const node = (id: string, outcomes: Outcome[] = [], then?: Then): StepNode => ({ id, title: id[0].toUpperCase() + id.slice(1), prompt: '', outcomes, ...(then ? { then } : {}) });

/** Plan, Review (Approve on to Ship, Later next), a for-each over Plan's list with X in its body, then Ship. */
const flow = (): Flow => ({
	rows: [
		{ id: 'row-1', steps: [node('plan')] },
		{ id: 'row-2', steps: [node('review', [out('o-ok', 'Approve', { step: 'ship' }), out('o-later', 'Later')])] },
		{ id: 'row-4', steps: [], forEach: { stepId: 'plan', fieldId: 'f', concurrency: 1, workflowId: null, inputMap: {}, name: 'Each', body: [{ id: 'row-5', steps: [node('x')] }] } },
		{ id: 'row-6', steps: [node('ship')] }
	]
});

function graph(extra: Record<string, unknown> = {}) {
	const onthen = vi.fn();
	render(MinimalGraph, { flow: flow(), onthen, ...extra });
	return { onthen };
}

const port = (route: string) => (document.querySelector<HTMLElement>(`[data-route="${route}"] .dot`) ?? document.querySelector<HTMLElement>(`[data-route="${route}"]`))!;
const card = (id: string) => document.querySelector<HTMLElement>(`[data-step="${id}"]`)!;
const slot = (id: string) => card(id).closest<HTMLElement>('.slot')!;
const endOf = (scope = '') => document.querySelector<HTMLElement>(`[data-term="${scope}#end"]`)!;
const line = () => screen.queryByTestId('connect-line');
const down = (el: Element) => fireEvent.pointerDown(el, { clientX: 100, clientY: 100, button: 0, pointerType: 'mouse' });
const moveTo = (el: Element, extra: PointerEventInit = {}) => fireEvent.pointerMove(el, { clientX: 100, clientY: 200, buttons: 1, pointerType: 'mouse', ...extra });
const upOn = (el: Element) => fireEvent.pointerUp(el, { clientX: 100, clientY: 200, pointerType: 'mouse' });

describe('dragging from a port to connect it (IMM-3588)', () => {
	beforeEach(() => vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} }));
	afterEach(() => {
		cleanup();
		vi.unstubAllGlobals();
	});

	it('draws a line from the port, outlines the targets it may take, and routes forward to the one it is dropped on', async () => {
		const { onthen } = graph();
		await down(port('review:o-later'));
		expect(line()).toBeNull();
		await moveTo(card('ship'));
		expect(line()!.dataset.state).toBe('ok');
		expect(slot('ship').dataset.connect).toBe('over');
		expect(['plan', 'review'].map((id) => slot(id).dataset.connect)).toEqual(['ok', 'ok']);
		expect(slot('x').dataset.connect).toBeUndefined();
		await upOn(card('ship'));
		expect(onthen).toHaveBeenCalledWith('review', 'o-later', { step: 'ship' });
		expect(line()).toBeNull();
		expect(slot('ship').dataset.connect).toBeUndefined();
		expect(screen.getByTestId('connect-announce').textContent).toBe('Review, Later now goes to Ship');
	});

	it('routes back (a loop) to an earlier step', async () => {
		const { onthen } = graph();
		await down(port('review:o-later'));
		await moveTo(card('plan'));
		await upOn(card('plan'));
		expect(onthen).toHaveBeenCalledWith('review', 'o-later', { loop: 'plan' });
	});

	it('ends the run when dropped on End, and leaves a target it has already alone', async () => {
		const { onthen } = graph();
		await down(port('review:o-later'));
		await moveTo(endOf());
		expect(endOf().dataset.connect).toBe('over');
		expect(endOf('row-4').dataset.connect).toBeUndefined();
		await upOn(endOf());
		expect(onthen).toHaveBeenLastCalledWith('review', 'o-later', 'end');
		await down(port('review:o-ok'));
		await moveTo(card('ship'));
		await upOn(card('ship'));
		expect(onthen).toHaveBeenCalledTimes(1);
	});

	it('adds a target with Shift instead of replacing', async () => {
		const { onthen } = graph();
		await down(port('review:o-ok'));
		await moveTo(card('plan'), { shiftKey: true });
		await fireEvent.pointerUp(card('plan'), { clientX: 100, clientY: 200, pointerType: 'mouse', shiftKey: true });
		expect(onthen).toHaveBeenCalledWith('review', 'o-ok', { steps: ['ship', 'plan'] });
	});

	it('refuses another scope, saying why, and sets nothing when dropped there', async () => {
		const { onthen } = graph();
		await down(port('review:o-later'));
		await moveTo(card('x'));
		expect(slot('x').dataset.connect).toBe('no');
		expect(line()!.dataset.state).toBe('no');
		expect(screen.getByTestId('connect-hint').textContent).toBe(OTHER_SCOPE_HINT);
		await upOn(card('x'));
		expect(onthen).not.toHaveBeenCalled();
		expect(screen.queryByTestId('connect-hint')).toBeNull();
	});

	it('cancels on Escape, on a release on empty space, and when the window loses focus', async () => {
		const { onthen } = graph();
		await down(port('review:o-later'));
		await moveTo(card('ship'));
		await fireEvent.keyDown(window, { key: 'Escape' });
		expect(line()).toBeNull();
		await upOn(card('ship'));
		await down(port('review:o-later'));
		await moveTo(card('ship'));
		await upOn(document.body);
		expect(line()).toBeNull();
		await down(port('review:o-later'));
		await moveTo(card('ship'));
		await fireEvent.blur(window);
		expect(line()).toBeNull();
		expect(onthen).not.toHaveBeenCalled();
	});

	it('stops when the release was lost (a move with the button up), and ignores another pointer', async () => {
		const { onthen } = graph();
		await fireEvent.pointerDown(port('review:o-later'), { clientX: 100, clientY: 100, button: 0, pointerId: 1, pointerType: 'mouse' });
		await moveTo(card('ship'), { pointerId: 1 });
		await moveTo(card('plan'), { pointerId: 2, buttons: 0 });
		expect(line()).not.toBeNull();
		await moveTo(card('ship'), { pointerId: 1, buttons: 0 });
		expect(line()).toBeNull();
		expect(onthen).not.toHaveBeenCalled();
	});

	it('does not start from a press that barely moves, nor read-only, nor on touch, and a card still drags as before', async () => {
		const { onthen } = graph({ onmove: vi.fn() });
		await down(port('review:o-later'));
		await moveTo(card('ship'), { clientX: 102, clientY: 101 });
		expect(line()).toBeNull();
		await upOn(card('ship'));
		await fireEvent.pointerDown(port('review:o-later'), { clientX: 100, clientY: 100, button: 0, pointerType: 'touch' });
		await moveTo(card('ship'));
		expect(line()).toBeNull();
		expect(onthen).not.toHaveBeenCalled();
		cleanup();
		const ro = graph({ readonly: true });
		await down(port('review:o-later'));
		await moveTo(card('ship'));
		expect(line()).toBeNull();
		await upOn(card('ship'));
		expect(ro.onthen).not.toHaveBeenCalled();
	});

	it('routes a for-each’s exit port too', async () => {
		const { onthen } = graph();
		await down(port('row-4:any'));
		await moveTo(card('review'));
		await upOn(card('review'));
		expect(onthen).toHaveBeenCalledWith('row-4', null, { loop: 'review' });
	});
});

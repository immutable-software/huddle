import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import { fromServer, type Saved } from './serverFlow';
import type { Flow } from './flow';
import { graphModel, type GraphScope } from './graphModel';
import { layoutGraph } from './graphLayout';
import MinimalGraph from './MinimalGraph.svelte';

const files = import.meta.glob('./__epicflow__/*.steps.json', { eager: true, import: 'default' }) as Record<string, { name: string; steps: WorkflowStep[]; links: WorkflowStepLink[] }>;
for (const wf of Object.values(files)) for (const s of wf.steps) if (!s.max_runs) s.max_runs = 3;

const load = (wf: { steps: WorkflowStep[]; links: WorkflowStepLink[] }): Flow => {
	const callees = [...new Set(wf.steps.map((s) => s.call_workflow_id).filter((x): x is string => !!x))];
	const saved = workflowStepsServer(wf.steps, wf.links, [], { workflows: callees }).state() as Saved;
	return fromServer(saved.steps, saved.links).flow;
};
const epic = Object.entries(files).find(([k]) => k.endsWith('/epic-flow.steps.json'))![1];
const flow = load(epic);

const walk = (s: GraphScope, f: (n: GraphScope['nodes'][number]) => void) => s.nodes.forEach((n) => (f(n), n.inner && walk(n.inner, f)));
const kinds = (s: GraphScope, kind: string) => {
	let n = 0;
	walk(s, (x) => x.kind === kind && n++);
	return n;
};
const edgeCount = (s: GraphScope): number => s.edges.length + s.nodes.reduce((a, n) => a + (n.inner ? edgeCount(n.inner) : 0), 0);

/** A ResizeObserver whose `fire(width)` runs the pane's callback as a resize would. */
class FakeObserver {
	static all: FakeObserver[] = [];
	constructor(private cb: ResizeObserverCallback) {
		FakeObserver.all.push(this);
	}
	els = new Set<Element>();
	observe(el: Element) {
		this.els.add(el);
	}
	unobserve(el: Element) {
		this.els.delete(el);
	}
	disconnect() {
		this.els.clear();
	}
	fire(width: number) {
		if (this.els.size === 0) return;
		this.cb([...this.els].map((target) => ({ target, contentRect: { width } }) as unknown as ResizeObserverEntry), this as unknown as ResizeObserver);
	}
}
const resizePane = (width: number) => FakeObserver.all.forEach((o) => o.fire(width));

describe('MinimalGraph (IMM-3585)', () => {
	beforeEach(() => {
		vi.stubGlobal('ResizeObserver', FakeObserver);
		vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0) as unknown as number);
	});
	afterEach(() => {
		cleanup();
		vi.unstubAllGlobals();
	});

	it('draws the epic flow: one card per step, one path per edge, terminals, a frame per for-each', () => {
		const model = graphModel(flow);
		render(MinimalGraph, { flow });
		expect(screen.getAllByTestId('minimal-card')).toHaveLength(kinds(model, 'step'));
		expect(screen.getAllByTestId('line')).toHaveLength(edgeCount(model));
		expect(document.querySelectorAll('[data-testid="line"] path:not(.head)').length).toBe(edgeCount(model));
		expect(screen.getAllByTestId('terminal-start').length).toBe(kinds(model, 'start'));
		expect(screen.getAllByTestId('terminal-end').length).toBe(kinds(model, 'end'));
		expect(screen.getAllByTestId('foreach-frame')).toHaveLength(kinds(model, 'foreach'));
		for (const c of screen.getAllByTestId('minimal-card')) expect(c.getAttribute('data-step')).toBeTruthy();
	});

	it('marks loops and Fail lines, and takes the run view seams', () => {
		const model = graphModel(flow);
		let loops = 0;
		let fails = 0;
		const count = (s: GraphScope) => {
			loops += s.edges.filter((e) => e.back).length;
			fails += s.edges.filter((e) => e.fail).length;
			s.nodes.forEach((n) => n.inner && count(n.inner));
		};
		count(model);
		const lit = vi.fn((id: string) => id.endsWith('#start'));
		render(MinimalGraph, { flow, lineClass: (k) => `k-${k.length > 0}`, cardClass: () => 'ran', termLit: lit });
		expect(document.querySelectorAll('.line.loop')).toHaveLength(loops);
		expect(document.querySelectorAll('.line.fail')).toHaveLength(fails);
		expect(document.querySelectorAll('.line.k-true').length).toBe(edgeCount(model));
		expect(document.querySelectorAll('.slot.ran').length).toBe(kinds(model, 'step'));
		expect(lit).toHaveBeenCalled();
		expect(document.querySelectorAll('[data-testid="terminal-start"].lit').length).toBeGreaterThan(0);
	});

	it('selects a card, and clears the selection on empty space', async () => {
		const onselect = vi.fn();
		render(MinimalGraph, { flow, onselect, selected: null });
		const card = screen.getAllByTestId('minimal-card')[0];
		await fireEvent.click(card);
		expect(onselect).toHaveBeenLastCalledWith(card.getAttribute('data-step'));
		await fireEvent.click(screen.getByTestId('minimal-graph'));
		expect(onselect).toHaveBeenLastCalledWith(null);
	});

	it('switches to the split layout below the threshold without remounting', async () => {
		render(MinimalGraph, { flow });
		const pane = screen.getByTestId('minimal-graph');
		const card = screen.getAllByTestId('minimal-card')[0];
		const wide = layoutGraph(graphModel(flow)).width;
		expect(pane.getAttribute('data-split')).toBeNull();
		resizePane(wide + 100);
		expect(pane.getAttribute('data-split')).toBeNull();
		resizePane(390);
		await waitFor(() => expect(pane.getAttribute('data-split')).toBe('true'));
		expect(screen.getAllByTestId('minimal-card')[0]).toBe(card);
		expect(document.querySelectorAll('.port.hi').length).toBeGreaterThan(0);
		resizePane(wide + 100);
		await waitFor(() => expect(pane.getAttribute('data-split')).toBeNull());
	});

	it('re-lays out when a card opens its OUTPUTS', async () => {
		const natural = vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
			if (!this.matches('[data-testid="minimal-card"]')) return 0;
			return this.querySelector('[aria-expanded="true"]') ? 120 : 0;
		});
		render(MinimalGraph, { flow });
		const toggle = screen.getAllByTestId('values-toggle')[0];
		const slot = toggle.closest('.slot') as HTMLElement;
		const below = (id: string) => parseFloat((document.querySelector(`[data-step="${id}"]`)!.closest('.slot') as HTMLElement).style.top);
		const ids = screen.getAllByTestId('minimal-card').map((c) => c.getAttribute('data-step')!);
		const before = ids.map(below);
		await fireEvent.click(toggle);
		await waitFor(() => expect(toggle.getAttribute('aria-expanded')).toBe('true'));
		resizePane(5000);
		await waitFor(() => expect(ids.map(below).some((t, i) => t > before[i])).toBe(true));
		expect(slot.isConnected).toBe(true);
		natural.mockRestore();
	});

	it('is not wired in with a page-level import', async () => {
		const src = (await import('./MinimalGraph.svelte?raw')).default;
		expect(src).not.toMatch(/FlowGraph/);
	});
});

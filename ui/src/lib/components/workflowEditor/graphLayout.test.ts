import { describe, it, expect } from 'vitest';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import { fromServer, type Saved } from './serverFlow';
import type { Flow } from './flow';
import { graphModel } from './graphModel';
import { crossings, layoutGraph, overlaps, GAP_X, type GraphLayout } from './graphLayout';

const files = import.meta.glob('./__epicflow__/*.steps.json', {
	eager: true,
	import: 'default'
}) as Record<string, { name: string; steps: WorkflowStep[]; links: WorkflowStepLink[] }>;
for (const wf of Object.values(files)) for (const s of wf.steps) if (!s.max_runs) s.max_runs = 3;

const load = (wf: { steps: WorkflowStep[]; links: WorkflowStepLink[] }): Flow => {
	const callees = [...new Set(wf.steps.map((s) => s.call_workflow_id).filter((x): x is string => !!x))];
	const saved = workflowStepsServer(wf.steps, wf.links, [], { workflows: callees }).state() as Saved;
	return fromServer(saved.steps, saved.links).flow;
};

const box = (l: GraphLayout, id: string) => l.boxes.find((b) => b.id === id)!;

describe('graphLayout on the epic flow fixtures', () => {
	expect(Object.keys(files).length).toBe(7);
	for (const wf of Object.values(files)) {
		describe(wf.name, () => {
			const model = graphModel(load(wf));
			const layout = layoutGraph(model);

			it('has no card overlap and no line behind a card', () => {
				expect(overlaps(layout)).toEqual([]);
				expect(crossings(layout)).toEqual([]);
			});
			it('lays out every node and line, inside its width, with real numbers', () => {
				const count = (s: typeof model): number => s.nodes.reduce((a, n) => a + 1 + (n.inner ? count(n.inner) : 0), 0);
				const edges = (s: typeof model): number => s.edges.length + s.nodes.reduce((a, n) => a + (n.inner ? edges(n.inner) : 0), 0);
				expect(layout.boxes.length).toBe(count(model));
				expect(layout.lines.length).toBe(edges(model));
				for (const b of layout.boxes) {
					expect([b.x, b.y, b.w, b.h].every(Number.isFinite)).toBe(true);
					expect(b.x).toBeGreaterThanOrEqual(-0.01);
					expect(b.x + b.w).toBeLessThanOrEqual(layout.width + 0.01);
					expect(b.y + b.h).toBeLessThanOrEqual(layout.height + 0.01);
				}
				for (const l of layout.lines) {
					expect(l.d.startsWith('M')).toBe(true);
					expect(l.head).not.toBe('');
					for (const p of l.pts) expect(p.x).toBeGreaterThanOrEqual(-0.01);
				}
			});
			it('puts each for-each body inside its frame, with room for the header', () => {
				for (const f of layout.frames) {
					const inner = layout.boxes.filter((b) => b.id !== f.id && b.x >= f.x && b.x + b.w <= f.x + f.w && b.y >= f.y && b.y + b.h <= f.y + f.h);
					expect(inner.length).toBeGreaterThan(0);
					for (const b of inner) expect(b.y).toBeGreaterThanOrEqual(f.y + f.header);
				}
			});
		});
	}

	const epic = Object.values(files).find((w) => w.name === 'epic-flow' || /epic.?flow$/i.test(w.name)) ?? Object.values(files)[0];
	it('lays the epic flow out about 640-700px wide', () => {
		const wf = Object.values(files).reduce((a, b) => (b.steps.length > a.steps.length ? b : a), epic);
		const layout = layoutGraph(graphModel(load(wf)));
		expect(layout.width).toBeGreaterThan(560);
		expect(layout.width).toBeLessThan(760);
	});

	it('drops a single-target port straight to its step in the next rank', () => {
		const wf = Object.values(files).reduce((a, b) => (b.steps.length > a.steps.length ? b : a), epic);
		const model = graphModel(load(wf));
		const layout = layoutGraph(model);
		const observe = (function find(s: typeof model): typeof model | undefined {
			for (const n of s.nodes) {
				if (n.title.toLowerCase() === 'observe') return s;
				const i = n.inner && find(n.inner);
				if (i) return i;
			}
		})(model)!;
		const node = observe.nodes.find((n) => n.title.toLowerCase() === 'observe')!;
		let checked = 0;
		for (const p of node.ports) {
			const es = observe.edges.filter((e) => e.from === node.id && e.port === p.key);
			if (es.length !== 1) continue;
			const t = observe.nodes.find((n) => n.id === es[0].to)!;
			const feeders = observe.edges.filter((e) => e.to === t.id && !e.back);
			if (t.rank !== node.rank + 1 || feeders.length !== 1) continue;
			const port = box(layout, node.id).ports.find((q) => q.key === p.key)!;
			const tb = box(layout, t.id);
			expect(port.x).toBeCloseTo(tb.x + tb.w / 2, 0);
			checked++;
		}
		expect(checked).toBeGreaterThanOrEqual(2);
	});

	it('flags loops and Fail lines', () => {
		const all = Object.values(files).map((w) => layoutGraph(graphModel(load(w))));
		expect(all.some((l) => l.lines.some((x) => x.loop))).toBe(true);
		expect(all.some((l) => l.lines.some((x) => x.fail))).toBe(true);
		for (const l of all) for (const x of l.lines) if (x.fail) expect(x.to.endsWith('#fail') || l.boxes.some((b) => b.id === x.from && b.ports.some((p) => p.fail))).toBe(true);
	});

	it('keeps 16px between cards of a rank', () => {
		for (const wf of Object.values(files)) {
			const l = layoutGraph(graphModel(load(wf)));
			for (const a of l.boxes) for (const b of l.boxes) if (a !== b && a.kind !== 'foreach' && b.kind !== 'foreach' && Math.abs(a.y - b.y) < 0.5 && a.x < b.x) expect(b.x - (a.x + a.w)).toBeGreaterThanOrEqual(GAP_X - 0.01);
		}
	});
});

describe('graphLayout on small graphs', () => {
	const S = (id: string, position: number, answers: string[] = []) =>
		({ id, name: id, prompt: id, position, kind: 'prompt', max_runs: 3, answers: answers.map((label) => ({ id: `${id}:${label}`, label, condition: '' })), output_fields: [] }) as unknown as WorkflowStep;
	let n = 0;
	const L = (from: string, to: string | null, answer?: string) => ({ id: `l${++n}`, from_step_id: from, to_step_id: to, answer_id: answer ? `${from}:${answer}` : null }) as WorkflowStepLink;
	const layoutOf = (steps: WorkflowStep[], links: WorkflowStepLink[]) => layoutGraph(graphModel(load({ steps, links })));

	it('lays a single step out under Start, one line each way', () => {
		const l = layoutOf([S('a', 0)], []);
		expect(l.boxes.map((b) => b.kind).sort()).toEqual(['end', 'start', 'step']);
		expect(overlaps(l)).toEqual([]);
		const a = box(l, 'a');
		const start = l.boxes.find((b) => b.kind === 'start')!;
		expect(start.x + start.w / 2).toBeCloseTo(a.x + a.w / 2, 1);
	});

	it('runs a skipped rank down a side channel and a loop up one', () => {
		const l = layoutOf(
			[S('a', 0, ['X', 'Y']), S('b', 1), S('c', 2, ['Again', 'Done']), S('d', 3)],
			[L('a', 'b', 'X'), L('a', 'd', 'Y'), L('b', 'c'), L('c', 'b', 'Again'), L('c', 'd', 'Done')]
		);
		expect(overlaps(l)).toEqual([]);
		expect(crossings(l)).toEqual([]);
		expect(l.lines.filter((x) => x.loop)).toHaveLength(1);
		const skip = l.lines.find((x) => x.key.startsWith('a:') && x.to === 'd')!;
		const xs = l.boxes.filter((b) => b.id === 'b' || b.id === 'c');
		expect(skip.pts.some((p) => xs.every((b) => p.x < b.x || p.x > b.x + b.w))).toBe(true);
	});

	it('routes an answer with no link to End, and Failed to Fail', () => {
		const l = layoutOf([S('a', 0, ['Ok', 'Failed'])], []);
		expect(l.lines.filter((x) => x.fail)).toHaveLength(1);
		expect(overlaps(l)).toEqual([]);
		expect(crossings(l)).toEqual([]);
	});

	it('shares one lane between lines into one target (a bus)', () => {
		const l = layoutOf([S('a', 0, ['X', 'Y']), S('b', 1), S('c', 2), S('d', 3)], [L('a', 'b', 'X'), L('a', 'c', 'Y'), L('b', 'd'), L('c', 'd')]);
		const into = l.lines.filter((x) => x.to === 'd');
		expect(into).toHaveLength(2);
		const lanes = into.map((x) => x.pts[1].y);
		expect(lanes[0]).toBe(lanes[1]);
		expect(crossings(l)).toEqual([]);
	});
});

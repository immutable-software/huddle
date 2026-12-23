import { describe, it, expect } from 'vitest';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import { fromServer, type Saved } from './serverFlow';
import { newOutcome, type Flow, type Outcome, type Row, type StepNode } from './flow';
import { graphModel, TITLE_LINE, titleLineWidth, type GraphScope } from './graphModel';
import { textWidth } from './textWidth';

const files = import.meta.glob('./__epicflow__/*.steps.json', {
	eager: true,
	import: 'default'
}) as Record<string, { name: string; steps: WorkflowStep[]; links: WorkflowStepLink[] }>;
for (const wf of Object.values(files)) for (const s of wf.steps) if (!s.max_runs) s.max_runs = 3;

const load = (wf: { steps: WorkflowStep[]; links: WorkflowStepLink[] }): Flow => {
	const callees = [...new Set(wf.steps.map((s) => s.call_workflow_id).filter((x): x is string => !!x))];
	const saved = workflowStepsServer(wf.steps, wf.links, [], {
		workflows: callees
	}).state() as Saved;
	return fromServer(saved.steps, saved.links).flow;
};

const scopes = (m: GraphScope): GraphScope[] => [m, ...m.nodes.flatMap((n) => (n.inner ? scopes(n.inner) : []))];
const titles = (m: GraphScope) => m.ranks.map((r) => r.map((id) => m.nodes.find((n) => n.id === id)!.title));

describe('graphModel on the epic flow fixtures', () => {
	expect(Object.keys(files).length).toBe(7);
	for (const wf of Object.values(files)) {
		describe(wf.name, () => {
			const flow = load(wf);
			const model = graphModel(flow);
			it('gives every answer an edge, inside its scope', () => {
				for (const s of scopes(model)) {
					const ids = new Set(s.nodes.map((n) => n.id));
					for (const n of s.nodes) for (const p of n.ports) expect(s.edges.filter((e) => e.from === n.id && e.port === p.key).length, `${n.title} ${p.label}`).toBeGreaterThan(0);
					for (const e of s.edges) {
						expect(ids.has(e.from) && ids.has(e.to), e.key).toBe(true);
						expect(e.key.startsWith(e.port)).toBe(true);
					}
					expect(new Set(s.edges.map((e) => e.key)).size).toBe(s.edges.length);
				}
			});
			it('has one Start per scope, and End or Fail only with an edge to it', () => {
				for (const s of scopes(model)) {
					expect(s.nodes.filter((n) => n.kind === 'start').length).toBe(1);
					for (const n of s.nodes.filter((x) => x.kind === 'end' || x.kind === 'fail')) expect(s.edges.some((e) => e.to === n.id)).toBe(true);
				}
			});
			it('ranks monotonically along non-back edges, with End and Fail last', () => {
				for (const s of scopes(model)) {
					const rank = new Map(s.nodes.map((n) => [n.id, n.rank]));
					for (const e of s.edges) if (!e.back) expect(rank.get(e.to)!, e.key).toBeGreaterThan(rank.get(e.from)!);
					const last = Math.max(...s.nodes.filter((n) => n.kind === 'step' || n.kind === 'foreach').map((n) => n.rank), 0);
					for (const n of s.nodes.filter((x) => x.kind === 'end' || x.kind === 'fail')) expect(n.rank).toBe(last + 1);
				}
			});
			it('marks a Repeat’s loop edge back', () => {
				const walk = (rows: Row[]): Row[] => rows.flatMap((r) => (r.forEach ? walk(r.forEach.body ?? []) : r.repeat ? [r] : []));
				for (const r of walk(flow.rows)) {
					const s = scopes(model).find((x) => x.nodes.some((n) => n.id === r.steps[0].id))!;
					const loops = s.edges.filter((e) => e.to === r.steps[0].id && r.steps.some((x) => x.id === e.from) && e.from === r.steps[r.steps.length - 1].id);
					expect(loops.length).toBeGreaterThan(0);
					expect(loops.every((e) => e.back)).toBe(true);
				}
			});
		});
	}

	it('snapshots the epic flow’s ranks as titles per row', () => {
		const wf = Object.values(files).find((w) => w.name.toLowerCase() === 'epic flow')!;
		const m = graphModel(load(wf));
		expect(titles(m)).toMatchInlineSnapshot(`
			[
			  [
			    "Start",
			  ],
			  [
			    "Prepare",
			  ],
			  [
			    "Passes",
			  ],
			  [
			    "Summarize",
			  ],
			  [
			    "End",
			  ],
			]
		`);
		const body = m.nodes.find((n) => n.inner)?.inner;
		expect(body && titles(body)).toMatchInlineSnapshot(`
      [
        [
          "Start",
        ],
        [
          "Observe",
        ],
        [
          "Split",
          "Implement",
          "Review",
          "Fix",
          "Merge",
          "Ask to merge",
        ],
        [
          "End pass",
        ],
      ]
    `);
	});
});

// A small flow: Plan (Go / Stop / Failed, Other to End), then Build, then Ship; Go skips to Ship.
const step = (id: string, title: string, outcomes: Outcome[] = [], extra: Partial<StepNode> = {}): StepNode => ({ id, title, prompt: '', outcomes, ...extra });
const named = (id: string, label: string, then?: Outcome['then']): Outcome => ({
	...newOutcome(label),
	id,
	...(then ? { then } : {})
});
const row = (s: StepNode): Row => ({ id: `r-${s.id}`, steps: [s] });
const small = (): Flow => ({
	rows: [row(step('plan', 'Plan', [named('go', 'Go', { step: 'ship' }), named('stop', 'Stop'), named('failed', 'Failed')], { then: 'end' })), row(step('build', 'Build')), row(step('ship', 'Ship'))]
});

describe('graphModel options', () => {
	const edgesOf = (m: GraphScope) => m.edges.map((e) => `${e.key}>${e.to}${e.back ? ' back' : ''}${e.fail ? ' fail' : ''}`);

	it('widens a card by the room its trail needs (IMM-3553)', () => {
		const w = (m: GraphScope) => m.nodes.find((n) => n.id === 'build')!.w;
		expect(w(graphModel(small(), { trail: (id) => (id === 'build' ? 30 : 0) }))).toBe(w(graphModel(small())) + 30);
	});

	it('routes answers: target, Next, End, Fail', () => {
		const m = graphModel(small());
		expect(m.nodes.find((n) => n.id === 'plan')!.ports.map((p) => p.label)).toEqual(['Go', 'Stop', 'Failed', 'Other']);
		expect(edgesOf(m)).toEqual(['#start>plan', 'plan:go>ship', 'plan:stop>build', 'plan:failed>#fail fail', 'plan:any>#end', 'build:any>ship', 'ship:any>#end']);
		expect(m.edges.find((e) => e.port === 'plan:failed')).toMatchObject({
			to: '#fail',
			fail: true
		});
	});

	it('sends Failed to the step’s own route when it has no link, and an Other port follows it', () => {
		const f = small();
		f.rows[0].steps[0].outcomes[2].then = 'end';
		const m = graphModel(f);
		expect(m.edges.find((e) => e.port === 'plan:failed')).toMatchObject({
			to: '#end',
			fail: true
		});
		expect(m.edges.find((e) => e.port === 'plan:any')!.to).toBe('#end');
	});

	it('sends a Failed port with no route to Fail, and sizes cards', () => {
		const f = small();
		f.rows[0].steps[0].then = undefined;
		const m = graphModel(f, { heights: { build: 77 } });
		expect(m.edges.find((e) => e.port === 'plan:failed')).toMatchObject({
			to: '#fail',
			fail: true
		});
		expect(m.edges.find((e) => e.port === 'plan:stop')!.to).toBe('build');
		expect(m.nodes.find((n) => n.id === 'plan')!.h).toBe(32);
		expect(m.nodes.find((n) => n.id === 'ship')!.h).toBe(20);
		expect(m.nodes.find((n) => n.id === 'build')!.h).toBe(77);
		expect(m.nodes.find((n) => n.id === 'plan')!.w).toBeGreaterThanOrEqual(3 * 34);
	});

	it('keeps one edge per target of a fan-out, on one port', () => {
		const f = small();
		f.rows[0].steps[0].outcomes[0].then = { steps: ['build', 'ship'] };
		const m = graphModel(f);
		expect(m.edges.filter((e) => e.port === 'plan:go').map((e) => e.key)).toEqual(['plan:go>build', 'plan:go>ship']);
	});

	it('only keeps the listed steps and drops edges to the rest', () => {
		const m = graphModel(small(), { only: new Set(['plan', 'ship']) });
		expect(m.nodes.filter((n) => n.kind === 'step').map((n) => n.id)).toEqual(['plan', 'ship']);
		expect(m.edges.find((e) => e.port === 'plan:go')!.to).toBe('ship');
		expect(m.edges.every((e) => m.nodes.some((n) => n.id === e.to))).toBe(true);
		expect(m.edges.find((e) => e.port === 'plan:stop')).toBeUndefined();
		expect(m.edges.some((e) => e.to === 'build')).toBe(false);
	});

	it('answerOf reduces a step to the one port it took', () => {
		const m = graphModel(small(), {
			answerOf: (id) => (id === 'plan' ? 'Go' : null)
		});
		const plan = m.nodes.find((n) => n.id === 'plan')!;
		expect(plan.ports.map((p) => p.label)).toEqual(['Go']);
		expect(m.edges.filter((e) => e.from === 'plan').map((e) => e.to)).toEqual(['ship']);
		expect(m.nodes.find((n) => n.id === 'build')!.ports.map((p) => p.label)).toEqual(['']);
		expect(m.nodes.find((n) => n.id === 'plan')!.h).toBe(32);
	});
});

describe('step card width (IMM-3596)', () => {
	const fixed = TITLE_LINE.pad * 2 + TITLE_LINE.border + TITLE_LINE.icon + TITLE_LINE.gap;

	it('leaves room for every fixed part of the title line beside a short title', () => {
		const f = small();
		f.rows[0].steps[0].title = 'Fix';
		const w = graphModel(f).nodes.find((n) => n.id === f.rows[0].steps[0].id)!.w;
		expect(w).toBeGreaterThanOrEqual(Math.ceil(fixed + textWidth('Fix', 'title')));
	});

	it('sizes a card from the same helper the title line uses', () => {
		expect(titleLineWidth('Fix')).toBe(Math.ceil(fixed + textWidth('Fix', 'title')));
		expect(Number.isInteger(titleLineWidth('Fix'))).toBe(true);
		expect(titleLineWidth('Fix')).toBeGreaterThan(fixed);
	});
});

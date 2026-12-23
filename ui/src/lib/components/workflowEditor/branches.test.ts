import { describe, expect, it } from 'vitest';
import type { WorkflowRunStep } from '$lib/api/workflowRuns';
import { fromServer } from './serverFlow';
import { GRAPHS } from './graphFixtures';
import { rowsIn, scopeOfStep } from './flow';
import { assignLanes, branches, fallsThrough, parseRoute, routeKey, takenRoute, takenRoutes, thenKind, type Branch } from './branches';
import type { CardRun } from './runGraph';
import type { Flow, Outcome, StepNode, Then } from './flow';

const out = (id: string, label: string | null, then?: Then): Outcome => ({ id, label, fields: [], ...(then ? { then } : {}) });
const node = (id: string, outcomes: Outcome[] = [], then?: Then): StepNode => ({ id, title: id[0].toUpperCase() + id.slice(1), prompt: '', outcomes, ...(then ? { then } : {}) });

/** IMM-3238: Plan, Review (Approve on to Ship, Again back to Plan, Stop ends), Docs, Ship; Plan's own route jumps to Ship. */
const flow = (): Flow => ({
	rows: [
		{ id: 'row-1', steps: [node('plan', [], { step: 'ship' })] },
		{ id: 'row-2', steps: [node('review', [out('o-ok', 'Approve', { step: 'ship' }), out('o-again', 'Again', { loop: 'plan' }), out('o-stop', 'Stop', 'end'), out('o-next', 'Later')])] },
		{ id: 'row-3', steps: [node('docs')] },
		{ id: 'row-4', steps: [node('ship')] }
	]
});

describe('branches (IMM-3238)', () => {
	it('names each target kind', () => {
		expect([undefined, 'next', 'end', { step: 'a' }, { loop: 'a' }].map((t) => thenKind(t as Then | undefined))).toEqual(['next', 'next', 'end', 'forward', 'back']);
	});

	it('draws every route that is not next, labelled with its outcome, with its span and target row', () => {
		const list = branches(flow());
		expect(list.map((b) => [b.key, b.kind, b.label, b.target, b.targetRow, b.from, b.to])).toEqual([
			['plan:any', 'forward', '', 'ship', 'row-4', 0, 3],
			['review:o-ok', 'forward', 'Approve', 'ship', 'row-4', 1, 3],
			['review:o-again', 'back', 'Again', 'plan', 'row-1', 1, 0],
			// IMM-3251: End is the scope's End node, one past its last row.
			['review:o-stop', 'end', 'Stop', null, null, 1, 4]
		]);
	});

	it('gives connectors whose spans touch their own lanes, shortest nearest the cards, per side', () => {
		const lanes = Object.fromEntries(branches(flow()).map((b) => [b.key, b.lane]));
		// Approve (rows 1 to 3) is shorter than Plan's own (0 to 3), so it takes the inner lane. IMM-3251: Stop's End runs
		// down the left, outside Again's loop it touches at Review (see the next test).
		expect(lanes).toEqual({ 'plan:any': 1, 'review:o-ok': 0, 'review:o-again': 0, 'review:o-stop': 1 });
		const span = (key: string, from: number, to: number): Branch => ({ key, route: key, stepId: key, outcomeId: null, label: '', kind: 'forward', target: 'x', targetRow: 'x', targetStep: null, scope: null, from, to, side: 'right', lane: 0 });
		// Spans that do not touch share a lane; touching rows at the ends count as touching.
		expect(assignLanes([span('a', 0, 1), span('b', 2, 3), span('c', 1, 2)]).map((b) => b.lane)).toEqual([0, 0, 1]);
	});

	it('IMM-3251: runs a scope’s Ends down one shared lane, on the side whose lanes they cross fewer times', () => {
		const sides = (f: Flow) => Object.fromEntries(branches(f).map((b) => [b.key, `${b.side} ${b.lane}`]));
		// On the right, Stop's run out of Review would cross Plan's lane (rows 0 to 3, past Review); on the left it meets
		// only Again, which ends at Review. So the left.
		expect(sides(flow())).toEqual({ 'plan:any': 'right 1', 'review:o-ok': 'right 0', 'review:o-again': 'left 0', 'review:o-stop': 'left 1' });
		// No crossing either way: the right, outside the jump. Every End of the scope shares the lane.
		const f: Flow = {
			rows: [
				{ id: 'row-1', steps: [node('a', [out('a-no', 'No', 'end'), out('a-go', 'Go', { step: 'c' })])] },
				{ id: 'row-2', steps: [node('b')] },
				{ id: 'row-3', steps: [node('c', [], 'end')] }
			]
		};
		expect(sides(f)).toEqual({ 'a:a-no': 'right 1', 'a:a-go': 'right 0', 'c:any': 'right 1' });
		// A Stop out of B would cross Go's lane on the right (Go runs past B), so then they all take the left.
		f.rows[1].steps[0] = node('b', [], 'end');
		expect(sides(f)).toEqual({ 'a:a-no': 'left 0', 'a:a-go': 'right 0', 'b:any': 'left 0', 'c:any': 'left 0' });
	});

	it('IMM-3251: reads a route key back, a step id holding a colon (a call form’s) included', () => {
		expect(parseRoute(routeKey('plan', 'o-1'))).toEqual({ stepId: 'plan', outcomeId: 'o-1' });
		expect(parseRoute(routeKey('row-2:call', null))).toEqual({ stepId: 'row-2:call', outcomeId: null });
	});

	it('labels a step’s own route Other beside named outcomes; a parallel member’s answer is drawn, a Repeat’s until answer is not', () => {
		const f: Flow = {
			rows: [
				{ id: 'row-1', steps: [node('a', [out('o1', 'Yes')], 'end')] },
				{ id: 'row-2', steps: [node('b', [out('o2', 'Go', 'end')]), node('c')], mode: 'parallel' },
				{ id: 'row-3', steps: [node('d', [out('o3', 'Done', 'end')])], repeat: { untilOutcomeId: 'o3' } }
			]
		};
		expect(branches(f).map((b) => [b.key, b.label])).toEqual([['a:any', 'Other'], ['b:o2', 'Go']]);
	});

	it('keeps a body’s branches in its own scope', () => {
		const f: Flow = {
			rows: [
				{ id: 'row-1', steps: [node('list')] },
				{ id: 'row-2', steps: [], forEach: { stepId: 'list', fieldId: 'f', concurrency: 1, workflowId: null, inputMap: {}, name: 'Each', body: [{ id: 'row-3', steps: [node('x')] }, { id: 'row-4', steps: [node('y', [], { loop: 'x' })] }] } }
			]
		};
		expect(branches(f).map((b) => [b.key, b.kind, b.scope, b.targetRow, b.from, b.to])).toEqual([['y:any', 'back', 'row-2', 'row-3', 1, 0]]);
	});

	it('reads the route a run took from its latest execution’s answer', () => {
		const step = flow().rows[1].steps[0];
		const card = (answer: string) => ({ last: { answer } as WorkflowRunStep }) as CardRun;
		expect(takenRoute(step, undefined)).toBeUndefined();
		expect(takenRoute(step, card(''))).toBeUndefined();
		expect(takenRoute(step, card('again'))).toBe('o-again');
		// Any, or an answer no outcome has, took the step's own route.
		expect(takenRoute(step, card('Any'))).toBeNull();
		expect([...takenRoutes(flow(), { review: card('Stop'), plan: card('Any') })]).toEqual([routeKey('plan', null), routeKey('review', 'o-stop')]);
	});

	it('matches the run’s answer by its answer id when the execution has one, and by its label otherwise', () => {
		const step = flow().rows[1].steps[0];
		const card = (answer: string, answer_id?: string) => ({ last: { answer, ...(answer_id ? { answer_id } : {}) } as WorkflowRunStep }) as CardRun;
		const answerOf = (id: string) => ({ 'o-ok': 'a-ok', 'o-again': 'a-again' })[id];
		// Renamed since the run: the label no longer matches, the id still does.
		expect(takenRoute(step, card('Old name', 'a-again'), answerOf)).toBe('o-again');
		// The id wins over a label that names another outcome.
		expect(takenRoute(step, card('Approve', 'a-again'), answerOf)).toBe('o-again');
		// An id no outcome has, or no map of ids: the label decides.
		expect(takenRoute(step, card('Stop', 'a-gone'), answerOf)).toBe('o-stop');
		expect(takenRoute(step, card('Approve', 'a-again'))).toBe('o-ok');
		expect([...takenRoutes(flow(), { review: card('Old name', 'a-ok') }, answerOf)]).toEqual([routeKey('review', 'o-ok')]);
	});
});

describe('fallsThrough (IMM-3278)', () => {
	const st = (id: string, outcomes: { id: string; label: string | null; fields: never[]; then?: Then }[] = [], then?: Then) => ({ id, title: id, prompt: '', outcomes, ...(then ? { then } : {}) });
	it('follows a plain step: its own route without named outputs, any named output going Next with them', () => {
		expect(fallsThrough({ id: 'r', steps: [st('a')] })).toBe(true);
		expect(fallsThrough({ id: 'r', steps: [st('a', [], 'end')] })).toBe(false);
		expect(fallsThrough({ id: 'r', steps: [st('a', [], { step: 'x' })] })).toBe(false);
		expect(fallsThrough({ id: 'r', steps: [st('a', [{ id: 'o', label: 'Yes', fields: [], then: 'end' }, { id: 'p', label: 'No', fields: [] }])] })).toBe(true);
		// Any (the step's own route) is still Next, and the agent may answer Any: the line stays.
		expect(fallsThrough({ id: 'r', steps: [st('a', [{ id: 'o', label: 'Yes', fields: [], then: 'end' }, { id: 'p', label: 'No', fields: [], then: { loop: 'a' } }])] })).toBe(true);
		expect(fallsThrough({ id: 'r', steps: [st('a', [{ id: 'o', label: 'Yes', fields: [], then: 'end' }, { id: 'p', label: 'No', fields: [], then: { loop: 'a' } }], 'end')] })).toBe(false);
	});
	it('counts only a gate\'s answers, which have no Any', () => {
		const gate = (then: Then) => ({ ...st('g', [{ id: 'o', label: 'Approve', fields: [], then }, { id: 'p', label: 'Request changes', fields: [], then: 'end' as Then }]), kind: 'approval' as const });
		expect(fallsThrough({ id: 'r', steps: [gate('end')] })).toBe(false);
		expect(fallsThrough({ id: 'r', steps: [gate('next')] })).toBe(true);
	});
	it('always holds for containers and groups', () => {
		expect(fallsThrough({ id: 'r', steps: [st('a', [], 'end'), st('b', [], 'end')], mode: 'parallel' })).toBe(true);
		expect(fallsThrough({ id: 'r', steps: [st('a'), st('b', [{ id: 'o', label: 'Stop', fields: [], then: 'end' }])], mode: 'sequential' })).toBe(true);
		expect(fallsThrough({ id: 'r', steps: [], forEach: { stepId: 'a', fieldId: 'f', concurrency: 1, workflowId: null, inputMap: {}, name: 'E' } })).toBe(true);
	});
});

/** IMM-3566: the model for the fixtures that do not load yet (PENDING in roundTrip.test.ts), built by hand. */
const seq = (id: string, steps: StepNode[]): Flow['rows'][number] => ({ id, steps, mode: 'sequential' });

describe('branches: one connector per target (IMM-3566)', () => {
	it('draws an answer fan-out as one connector per target, each its own key, sharing the output and a lane', () => {
		// answerFanOut: a's X goes to b and c, its Y to d.
		const f: Flow = {
			rows: [
				{ id: 'ra', steps: [node('a', [out('X', 'X', { steps: ['b', 'c'] }), out('Y', 'Y', { step: 'd' })])] },
				{ id: 'rb', steps: [node('b')] },
				{ id: 'rc', steps: [node('c')] },
				{ id: 'rd', steps: [node('d')] }
			]
		};
		const list = branches(f);
		expect(list.map((b) => [b.key, b.route, b.kind, b.target, b.targetStep, b.side])).toEqual([
			['a:X>b', 'a:X', 'forward', 'b', null, 'right'],
			['a:X>c', 'a:X', 'forward', 'c', null, 'right'],
			['a:Y', 'a:Y', 'forward', 'd', null, 'right']
		]);
		// One output's connectors leave from one port and share a lane; Y's span touches it, so it takes another.
		expect(list.map((b) => b.lane)).toEqual([0, 0, 1]);
	});

	it('points a connector into a Repeat’s middle at that card, not the Repeat', () => {
		// answerIntoRepeatMiddle: a and b repeat until b says Stop; c's Back goes to b.
		const f: Flow = {
			rows: [
				{ id: 'rep', steps: [node('a'), node('b', [out('s', 'Stop')])], repeat: { untilOutcomeId: 's' } },
				{ id: 'rc', steps: [node('c', [out('bk', 'Back', { step: 'b' })])] }
			]
		};
		expect(branches(f).map((b) => [b.key, b.kind, b.target, b.targetRow, b.targetStep, b.from, b.to, b.side])).toEqual([['c:bk', 'back', 'b', 'rep', 'b', 1, 0, 'left']]);
	});

	it('draws a back link from a sequential group’s last step, and one to its entry at the row', () => {
		// backFromSeqLast: a, then a group of b and c whose last step goes back to a.
		const f: Flow = { rows: [{ id: 'ra', steps: [node('a')] }, seq('g', [node('b'), node('c', [], { step: 'a' })])] };
		expect(branches(f).map((b) => [b.key, b.kind, b.targetRow, b.targetStep, b.from, b.to])).toEqual([['c:any', 'back', 'ra', null, 1, 0]]);
		// Into the group's entry: the row; into its second card: that card.
		const g: Flow = { rows: [{ id: 'ra', steps: [node('a', [], { step: 'b' })] }, seq('g', [node('b'), node('c')])] };
		expect(branches(g).map((b) => [b.targetRow, b.targetStep])).toEqual([['g', null]]);
		g.rows[0].steps[0].then = { step: 'c' };
		expect(branches(g).map((b) => [b.targetRow, b.targetStep])).toEqual([['g', 'c']]);
	});

	it('draws the row’s own route of a for-each and a parallel group', () => {
		const fe = { stepId: 'src', fieldId: 'f', concurrency: 1, workflowId: null, inputMap: {}, name: 'Each', body: [{ id: 'rx', steps: [node('x')] }] };
		const f: Flow = {
			rows: [
				{ id: 'r0', steps: [node('src')] },
				{ id: 'each', steps: [], forEach: fe, then: { step: 'z' } },
				{ id: 'par', steps: [node('p1'), node('p2')], mode: 'parallel', then: { loop: 'src' } },
				{ id: 'rz', steps: [node('z')] }
			]
		};
		expect(branches(f).map((b) => [b.key, b.stepId, b.kind, b.target, b.from, b.to])).toEqual([
			['each:any', 'each', 'forward', 'z', 1, 3],
			['par:any', 'par', 'back', 'src', 2, 0]
		]);
	});

	it('draws nothing for a target outside the scope, and no connector for Next', () => {
		const f: Flow = { rows: [{ id: 'ra', steps: [node('a', [], { steps: ['gone', 'b'] })] }, { id: 'rb', steps: [node('b', [], 'next')] }] };
		expect(branches(f).map((b) => b.key)).toEqual(['a:any>b']);
	});

	// Each fixture that loads: a connector for every server link that is not to the next row, with its kind, target and side.
	for (const [name, g] of Object.entries(GRAPHS)) {
		const loaded = fromServer(g.steps, g.links);
		if (!loaded.editable) continue;
		it(`matches the server links of ${name}, its lanes never overlapping`, () => {
			const { flow } = loaded;
			const list = branches(flow);
			const model = new Map([...loaded.ids.steps].map(([m, srv]) => [srv, m]));
			const rowOf = (id: string) => {
				const scope = scopeOfStep(flow, id);
				const at = scope === undefined ? -1 : rowsIn(flow.rows, scope)!.findIndex((r) => r.steps.some((s) => s.id === id));
				return { scope, at };
			};
			for (const b of list) {
				if (b.kind === 'end') continue;
				expect(b.side).toBe(b.kind === 'back' ? 'left' : 'right');
				expect(b.kind).toBe(b.to > b.from ? 'forward' : 'back');
				expect(b.targetRow).not.toBeNull();
			}
			// A server link to a step in another row than the next has a connector with that target.
			for (const l of g.links) {
				const [f, t] = [model.get(l.from_step_id), l.to_step_id && model.get(l.to_step_id)];
				if (!f || !t) continue;
				const from = rowOf(f);
				const to = rowOf(t);
				if (from.at >= 0 && to.at >= 0 && from.scope === to.scope && to.at !== from.at && to.at !== from.at + 1) expect(list.some((b) => b.stepId === f && b.target === t)).toBe(true);
			}
			// Connectors on one side of a scope overlap in a lane only when they are one output's.
			for (const x of list) {
				for (const y of list) {
					if (x === y || x.scope !== y.scope || x.side !== y.side || x.lane !== y.lane || x.route === y.route || (x.kind === 'end' && y.kind === 'end')) continue;
					const [a, b] = [Math.min(x.from, x.to), Math.max(x.from, x.to)];
					const [c, d] = [Math.min(y.from, y.to), Math.max(y.from, y.to)];
					expect(b < c || d < a).toBe(true);
				}
			}
		});
	}
});

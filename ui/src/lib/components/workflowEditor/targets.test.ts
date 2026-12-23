import { describe, it, expect } from 'vitest';
import { deleteStep, fixTargets, mayRoute, moveStep, thenTarget, thenTargets, thenValue, type Flow, type Outcome, type Row, type StepNode, type Then } from './flow';
import { thenKind } from './branches';

// IMM-3562: the model holds several targets, a target on any step of the scope, and a route on every row kind.

const out = (id: string, then?: Then): Outcome => ({ id, label: id, fields: [], ...(then ? { then } : {}) });
const st = (id: string, extra: Partial<StepNode> = {}): StepNode => ({ id, title: id, prompt: '', outcomes: [out(`${id}-ok`), out(`${id}-no`)], ...extra });
const row = (id: string, ids: (string | StepNode)[], extra: Partial<Row> = {}): Row => ({ id, steps: ids.map((s) => (typeof s === 'string' ? st(s) : s)), ...extra });
const feRow = (id: string, body: Row[]): Row => ({ id, steps: [], forEach: { name: 'Each', concurrency: 1, body } as never });

describe('thenTargets and thenValue', () => {
	it('lists the steps an output leads to', () => {
		expect([undefined, 'next', 'end'].map((t) => thenTargets(t as Then))).toEqual([[], [], []]);
		expect(thenTargets({ step: 'a' })).toEqual(['a']);
		expect(thenTargets({ loop: 'a' })).toEqual(['a']);
		expect(thenTargets({ steps: ['a', 'b'] })).toEqual(['a', 'b']);
		expect(thenTarget({ steps: ['a', 'b'] })).toBeNull();
	});
	it('names a fan-out as a value and a kind', () => {
		expect(thenValue({ steps: ['a', 'b'] })).toBe('to:a,b');
		expect(thenValue({ step: 'a' })).toBe('to:a');
		expect(thenKind({ steps: ['a', 'b'] })).toBe('forward');
	});
});

describe('mayRoute', () => {
	const flow: Flow = {
		rows: [
			row('r1', ['plain']),
			row('r2', ['gate'].map((id) => st(id, { kind: 'approval' }))),
			row('r3', ['s1', 's2'], { mode: 'sequential' }),
			row('r4', ['p1', 'p2'], { mode: 'parallel' }),
			row('r5', [st('rep1'), st('rep2')], { repeat: { untilOutcomeId: 'rep2-ok' } }),
			feRow('r6', [row('b1', ['inner'])])
		]
	};
	it('lets every card step answer', () => {
		for (const id of ['plain', 'gate', 's1', 's2', 'p1', 'p2', 'rep1', 'rep2', 'inner']) expect(mayRoute(flow, id, `${id}-ok`), id).toBe(id === 'rep2' ? false : true);
		expect(mayRoute(flow, 'rep2', 'rep2-no')).toBe(true);
		expect(mayRoute(flow, 'plain', 'nope')).toBe(false);
		expect(mayRoute(flow, 'missing', null)).toBe(false);
	});
	it('gives Any to a plain step, a sequential last step, a for-each and a parallel group', () => {
		expect(mayRoute(flow, 'plain', null)).toBe(true);
		expect(mayRoute(flow, 'inner', null)).toBe(true);
		expect(mayRoute(flow, 'gate', null)).toBe(false);
		expect(mayRoute(flow, 's1', null)).toBe(false);
		expect(mayRoute(flow, 's2', null)).toBe(true);
		expect(mayRoute(flow, 'p1', null)).toBe(true);
		expect(mayRoute(flow, 'rep1', null)).toBe(false);
		expect(mayRoute(flow, 'rep2', null)).toBe(false);
		expect(mayRoute(flow, 'r6', null)).toBe(true);
		expect(mayRoute(flow, 'r6', 'x')).toBe(false);
	});
});

describe('fixTargets with several targets and any step', () => {
	const fan = (ids: string[]): Then => ({ steps: ids });
	const base = (then: Then, outcomeStep = 'a'): Flow => ({
		rows: [row('r1', [st(outcomeStep, { outcomes: [out('x', then)] })]), row('r2', ['b']), row('r3', ['c', 'd'], { mode: 'sequential' }), row('r4', ['e'])]
	});
	const thenOf = (f: Flow) => f.rows.flatMap((r) => r.steps).find((s) => s.id === 'a')!.outcomes[0].then;

	it('keeps a fan-out and a target inside a group, and sorts them by position', () => {
		const f = base(fan(['e', 'd', 'b']));
		const fixed = fixTargets(f);
		expect(thenOf(fixed)).toEqual(fan(['b', 'd', 'e']));
		expect(thenOf(fixTargets(base({ step: 'd' })))).toEqual({ step: 'd' });
		const same = base(fan(['b', 'd']));
		expect(fixTargets(same)).toBe(same);
	});
	it('shrinks a fan-out after a delete, to one target and then to next', () => {
		const f = base(fan(['b', 'd', 'e']));
		expect(thenOf(deleteStep(f, 'd'))).toEqual(fan(['b', 'e']));
		expect(thenOf(deleteStep(deleteStep(f, 'd'), 'e'))).toEqual({ step: 'b' });
		expect(thenOf(deleteStep(deleteStep(deleteStep(f, 'd'), 'e'), 'b'))).toBeUndefined();
	});
	it('keeps an inner target when another step goes, and drops a gone or out-of-scope one', () => {
		expect(thenOf(deleteStep(base({ step: 'd' }), 'c'))).toEqual({ step: 'd' });
		expect(thenOf(deleteStep(base({ step: 'd' }), 'd'))).toBeUndefined();
		expect(thenOf(fixTargets(base({ step: 'elsewhere' })))).toBeUndefined();
		expect(thenOf(fixTargets(base(fan(['b', 'b', 'b']))))).toEqual({ step: 'b' });
	});
	it('names forward and back again after a move', () => {
		const f = base({ step: 'e' });
		expect(thenOf(fixTargets(moveStep(f, 'e', { kind: 'row', before: 'r1' })))).toEqual({ loop: 'e' });
		const g = base(fan(['b', 'e']));
		expect(thenOf(fixTargets(moveStep(g, 'e', { kind: 'row', before: 'r1' })))).toEqual(fan(['e', 'b']));
		const h = base({ loop: 'a' });
		expect(thenOf(fixTargets(h))).toEqual({ loop: 'a' });
		const back: Flow = { rows: [row('r1', ['a']), row('r2', [st('b', { outcomes: [out('x', { loop: 'a' })] })])] };
		expect(fixTargets(moveStep(back, 'a', { kind: 'row', before: null })).rows[0].steps[0].outcomes[0].then).toEqual({ step: 'a' });
	});
	it('keeps a row route and drops it once the row is no group', () => {
		const f: Flow = { rows: [row('r1', ['p', 'q'], { mode: 'parallel', then: { step: 'z' } }), feRow('r2', [row('b', ['i'])]), row('r3', ['z'])] };
		f.rows[1].then = { step: 'z' };
		expect(fixTargets(f)).toBe(f);
		expect(fixTargets(deleteStep(f, 'z')).rows[0].then).toBeUndefined();
		const one = fixTargets(deleteStep(f, 'q'));
		expect(one.rows[0].then).toBeUndefined();
		expect(one.rows[1].then).toEqual({ step: 'z' });
	});
});

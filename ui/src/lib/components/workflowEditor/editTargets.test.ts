import { describe, expect, it } from 'vitest';
import { addTarget, addTargetProblem, MAX_TARGETS, moveRow, moveStep, removeTarget, setThen, steps, thenChoices, fixTargets, type Flow, type Outcome, type StepNode, type Then } from './flow';
import { pushHistory, redoHistory, undoHistory } from './history';

const out = (id: string, label: string | null, then?: Then): Outcome => ({ id, label, fields: [], ...(then ? { then } : {}) });
const node = (id: string, outcomes: Outcome[] = []): StepNode => ({ id, title: id, prompt: '', outcomes });
const fe = (body: Flow['rows']) => ({ stepId: 'a', fieldId: 'f', concurrency: 1, workflowId: null, inputMap: {}, name: 'Each', body });

/** IMM-3567: a; b (Yes, No); a sequential group c, d; a parallel group e, f; a for-each over a with x; z. */
const flow = (): Flow => ({
	rows: [
		{ id: 'r1', steps: [node('a')] },
		{ id: 'r2', steps: [node('b', [out('yes', 'Yes'), out('no', 'No')])] },
		{ id: 'r3', mode: 'sequential', steps: [node('c', [out('ok', 'Ok')]), node('d')] },
		{ id: 'r4', mode: 'parallel', steps: [node('e', [out('eo', 'Eo')]), node('f')] },
		{ id: 'r5', steps: [], forEach: fe([{ id: 'r6', steps: [node('x')] }]) },
		{ id: 'r7', steps: [node('z')] }
	]
});
const step = (f: Flow, id: string) => steps(f).find((s) => s.id === id)!;

describe('targets of any output (IMM-3567)', () => {
	it('offers every step and for-each of the scope, members of groups and parallel groups included', () => {
		expect(thenChoices(flow(), 'b').map((c) => c.value)).toEqual(['next', 'end', 'to:a', 'to:b', 'to:c', 'to:d', 'to:e', 'to:f', 'to:r5', 'to:z']);
		// A member answers to its own scope only; the body's own End is the item's.
		expect(thenChoices(flow(), 'x').map((c) => c.value)).toEqual(['next', 'end', 'to:x']);
		// Forward and back are told by position, inside a row as well.
		expect(thenChoices(flow(), 'c').find((c) => c.value === 'to:d')?.then).toEqual({ step: 'd' });
		expect(thenChoices(flow(), 'd').find((c) => c.value === 'to:c')?.then).toEqual({ loop: 'c' });
	});

	it('retargets to a group, parallel and for-each member, and a fan-out, kept in position order', () => {
		let f = setThen(flow(), 'b', 'yes', { step: 'd' });
		expect(step(f, 'b').outcomes[0].then).toEqual({ step: 'd' });
		f = setThen(f, 'b', 'yes', { steps: ['z', 'f', 'a'] });
		expect(step(f, 'b').outcomes[0].then).toEqual({ steps: ['a', 'f', 'z'] });
		// Refused: a target outside the scope, one repeated, one more than the server takes, a fan-out of one.
		expect(setThen(f, 'b', 'yes', { step: 'x' })).toBe(f);
		expect(setThen(f, 'b', 'yes', { steps: ['a', 'a'] })).toBe(f);
		expect(setThen(f, 'b', 'yes', { steps: ['a'] })).toBe(f);
		// The answers of a parallel member and a group's last Any route; a parallel member's own Any is the join's.
		expect(setThen(flow(), 'e', 'eo', { loop: 'a' }).rows[3].steps[0].outcomes[0].then).toEqual({ loop: 'a' });
		expect(setThen(flow(), 'd', null, { step: 'z' }).rows[2].steps[1].then).toEqual({ step: 'z' });
		expect(setThen(flow(), 'c', null, { step: 'z' })).toEqual(flow());
	});

	it('routes a for-each and a parallel group as rows', () => {
		let f = setThen(flow(), 'r5', null, { step: 'z' });
		expect(f.rows[4].then).toEqual({ step: 'z' });
		f = setThen(f, 'e', null, { loop: 'b' });
		expect(f.rows[3].then).toEqual({ loop: 'b' });
		expect(step(f, 'e').then).toBeUndefined();
		expect(thenChoices(f, 'r5').map((c) => c.value)).toContain('to:z');
		expect(setThen(f, 'r5', null, 'next').rows[4].then).toBeUndefined();
	});

	it('adds and removes targets, one to ten, the last leaving next', () => {
		// An output going Next keeps what Next enters (c, the group's first step) as its first target.
		let f = addTarget(flow(), 'b', 'yes', 'z');
		expect(step(f, 'b').outcomes[0].then).toEqual({ steps: ['c', 'z'] });
		f = addTarget(f, 'b', 'yes', 'a');
		expect(step(f, 'b').outcomes[0].then).toEqual({ steps: ['a', 'c', 'z'] });
		expect(addTarget(f, 'b', 'yes', 'c')).toBe(f);
		expect(addTarget(f, 'b', 'yes', 'a')).toBe(f);
		f = removeTarget(f, 'b', 'yes', 'c');
		expect(step(f, 'b').outcomes[0].then).toEqual({ steps: ['a', 'z'] });
		f = removeTarget(removeTarget(f, 'b', 'yes', 'a'), 'b', 'yes', 'z');
		expect(step(f, 'b').outcomes[0].then).toBeUndefined();
		expect(removeTarget(f, 'b', 'yes', 'z')).toBe(f);
		// The row's own route too (a for-each's Next is Z).
		expect(addTarget(flow(), 'r5', null, 'a').rows[4].then).toEqual({ steps: ['a', 'z'] });
	});

	it('refuses an 11th target and End beside targets, saying why', () => {
		const rows: Flow['rows'] = [{ id: 'r0', steps: [node('s', [out('o', 'O')])] }, ...Array.from({ length: 11 }, (_, i) => ({ id: `r${i + 1}`, steps: [node(`t${i}`)] }))];
		let f: Flow = { rows };
		for (let i = 0; i < MAX_TARGETS; i++) f = addTarget(f, 's', 'o', `t${i}`);
		expect(thenChoicesCount(f)).toBe(MAX_TARGETS);
		expect(addTarget(f, 's', 'o', 't10')).toBe(f);
		expect(addTargetProblem(f, 's', 'o', 't10')).toContain('at most 10');
		const ended = setThen(flow(), 'b', 'yes', 'end');
		expect(addTargetProblem(ended, 'b', 'yes', 'z')).toContain('End stands alone');
	});

	it('keeps every link a move leaves standing, and undoes and redoes each edit', () => {
		const f = setThen(flow(), 'b', 'yes', { steps: ['d', 'f'] });
		const moved = moveStep(f, 'z', { kind: 'row', before: 'r1' });
		expect(step(moved, 'b').outcomes[0].then).toEqual({ steps: ['d', 'f'] });
		// A step moved from a group to a row of its own, then a row: links to it follow it by id, named again by position.
		const to = moveStep(f, 'd', { kind: 'row', before: 'r1' });
		expect(step(to, 'b').outcomes[0].then).toEqual({ steps: ['d', 'f'] });
		expect(moveRow(f, 'r4', { kind: 'row', before: 'r1' })).not.toBe(f);
		expect(fixTargets(f)).toBe(f);
		for (const edit of [setThen(flow(), 'b', 'yes', { step: 'd' }), addTarget(flow(), 'b', 'yes', 'd'), removeTarget(f, 'b', 'yes', 'f')]) {
			const base = edit === f ? flow() : flow();
			const h = pushHistory({ past: [], future: [] }, base);
			const undone = undoHistory(h, edit)!;
			expect(undone.state).toBe(base);
			expect(redoHistory(undone.history, undone.state)!.state).toBe(edit);
		}
	});
});

const thenChoicesCount = (f: Flow): number => {
	const t = step(f, 's').outcomes[0].then;
	return typeof t === 'object' && 'steps' in t ? t.steps.length : 1;
};

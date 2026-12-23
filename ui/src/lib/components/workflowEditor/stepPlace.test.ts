import { describe, it, expect } from 'vitest';
import { callKey, fieldsChange, loopTargets, stepPlace, type Flow, type OutputFieldDraft, type StepNode } from './flow';

/** IMM-3587: what the editor page hands the step panel about a step, and a card's values edit as the step's change. */
const node = (id: string, extra: Partial<StepNode> = {}): StepNode => ({ id, title: id, prompt: '', outcomes: [], ...extra });
const field = (id: string, label = id): OutputFieldDraft => ({ id, label, type: 'text' }) as OutputFieldDraft;

describe('stepPlace (IMM-3587)', () => {
	const flow: Flow = {
		rows: [
			{ id: 'r-a', steps: [node('a')] },
			{ id: 'r-rep', steps: [node('b'), node('c', { outcomes: [{ id: 'done', label: 'Done', fields: [] }] })], repeat: { untilOutcomeId: 'done' } },
			{ id: 'r-fe', steps: [], forEach: { stepId: 'a', fieldId: 'f', concurrency: 1, name: 'Each', workflowId: null, inputMap: {}, body: [{ id: 'r-in', steps: [node('r-fe:call'), node('in')] }] } as never },
			{ id: 'r-z', steps: [node('z', { then: { loop: 'a' } as never })] }
		]
	};

	it('says where a top-level step sits: its row, not in a body, no Repeat route', () => {
		const p = stepPlace(flow, 'a')!;
		expect(p.row.id).toBe('r-a');
		expect({ inBody: p.inBody, callForm: p.callForm, repeatRoute: p.repeatRoute }).toEqual({ inBody: false, callForm: false, repeatRoute: undefined });
		// Looped back to by z: it may run again, so its Settings show how many times.
		expect(p.runsSetting).toBe(true);
		expect(stepPlace(flow, 'z')!.runsSetting).toBe(false);
	});

	it('gives a Repeat’s last step the Repeat’s route, and no runs setting inside a Repeat', () => {
		expect(stepPlace(flow, 'c')!.repeatRoute).toEqual({ first: 'b', name: 'b', until: 'done' });
		expect(stepPlace(flow, 'b')!.repeatRoute).toBeUndefined();
		expect(stepPlace(flow, 'b')!.runsSetting).toBe(false);
	});

	it('marks a body step, and the body’s call step', () => {
		expect(stepPlace(flow, 'in')).toMatchObject({ inBody: true, callForm: false });
		expect(callKey('r-fe')).toBe('r-fe:call');
		expect(stepPlace(flow, 'r-fe:call')).toMatchObject({ inBody: true, callForm: true });
		expect(stepPlace(flow, 'gone')).toBeUndefined();
	});

	it('lists the steps a link loops back to', () => {
		expect([...loopTargets(flow)]).toEqual(['a']);
	});
});

describe('fieldsChange (IMM-3587)', () => {
	const step = node('s', { outcomes: [{ id: 'o1', label: 'Done', fields: [field('x'), field('y')] }, { id: 'o2', label: 'Rejected', fields: [field('why')] }] });

	it('keeps each field with its answer, in the list’s new order, and a removed one goes', () => {
		expect(fieldsChange(step, [field('y', 'Y!'), field('x'), field('why')])).toEqual({
			outcomes: [
				{ id: 'o1', label: 'Done', fields: [field('y', 'Y!'), field('x')] },
				{ id: 'o2', label: 'Rejected', fields: [field('why')] }
			]
		});
		expect(fieldsChange(step, [field('x'), field('why')]).outcomes!.map((o) => o.fields.map((f) => f.id))).toEqual([['x'], ['why']]);
	});

	it('puts a new field with the field before it (the first holder when it comes first)', () => {
		expect(fieldsChange(step, [field('x'), field('new'), field('y'), field('why'), field('last')]).outcomes!.map((o) => o.fields.map((f) => f.id))).toEqual([['x', 'new', 'y'], ['why', 'last']]);
		expect(fieldsChange(step, [field('first'), field('x'), field('y'), field('why')]).outcomes!.map((o) => o.fields.map((f) => f.id))).toEqual([['first', 'x', 'y'], ['why']]);
	});

	it('keeps a gate’s own fields apart from its answers', () => {
		const gate = node('g', { kind: 'approval', gateFields: [field('note')], outcomes: [{ id: 'ok', label: 'Approve', fields: [] }] } as Partial<StepNode>);
		expect(fieldsChange(gate, [field('note', 'Note'), field('more')])).toEqual({ gateFields: [field('note', 'Note'), field('more')], outcomes: [{ id: 'ok', label: 'Approve', fields: [] }] });
	});
});

import { describe, it, expect } from 'vitest';
import type { OutputField } from '$lib/api/outputFields';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import type { Flow, ForEach, Row } from './flow';
import { flatten, outlineOf } from './outline';
import { applyPlan, fromServer, planSave, type Op, type Saved } from './serverFlow';
import { bodyAnswers, calleeAnswers, stopChoices, stopLabel, uniqueAnswers } from './stopAnswer';

// IMM-3525: a for-each's stop answer in the editor: its choices, its load and save, and the Outline's label.

function step(id: string, position: number, extra: Partial<WorkflowStep> = {}): WorkflowStep {
	return { id, name: id.toUpperCase(), prompt: `do ${id}`, position, kind: 'prompt', answers: [], output_fields: [], parent_step_id: null, ...extra } as WorkflowStep;
}
const link = (id: string, from: string, to: string | null, answer: string | null = null) => ({ id, from_step_id: from, to_step_id: to, answer_id: answer }) as WorkflowStepLink;
const items: OutputField = { name: 'items', label: 'Items', type: 'text_list', description: '' };
const answer = (id: string, label: string) => ({ id, label, condition: '' });

/** A, a for-each over A's list (stopping on stop) whose body is Observe (Continue or Done), then Z. */
const flowWith = (stop: string) => ({
	steps: [
		step('a', 0, { output_fields: [items] }),
		step('fe', 1, { name: 'Passes', kind: 'for_each', prompt: '', list_path: 'steps.a.output.items', concurrency: 1, call_workflow_id: null, input_map: {}, stop_answer: stop }),
		step('b', 2, { name: 'Observe', parent_step_id: 'fe', answers: [answer('00000000-0000-4000-8000-000000000001', 'Continue'), answer('00000000-0000-4000-8000-000000000002', 'Done')] }),
		step('z', 3)
	],
	links: [link('l1', 'a', 'fe'), link('l2', 'fe', 'z')]
});

describe('stop answer choices (IMM-3525)', () => {
	it('keeps each label once ignoring case, in order, without blanks or Any', () => {
		expect(uniqueAnswers(['Done', ' done ', '', null, 'Any', 'Continue', undefined])).toEqual(['Done', 'Continue']);
	});

	it('offers the outcomes of the steps directly in the body, not of a nested body', () => {
		const inner: ForEach = { stepId: 's', fieldId: 'f', concurrency: 1, workflowId: null, inputMap: {}, name: 'Inner', body: [{ id: 'r3', steps: [{ id: 'i', title: 'I', prompt: '', outcomes: [{ id: 'o3', label: 'Deep', fields: [] }] }] }] };
		const fe: ForEach = {
			stepId: 's',
			fieldId: 'f',
			concurrency: 1,
			workflowId: null,
			inputMap: {},
			name: 'Each',
			body: [
				{ id: 'r1', steps: [{ id: 'x', title: 'X', prompt: '', outcomes: [{ id: 'o1', label: 'Done', fields: [] }, { id: 'o0', label: null, fields: [] }] }] },
				{ id: 'r2', steps: [], forEach: inner },
				{ id: 'r4', steps: [{ id: 'y', title: 'Y', prompt: '', outcomes: [{ id: 'o2', label: 'Blocked', fields: [] }] }] }
			]
		};
		expect(bodyAnswers(fe)).toEqual(['Done', 'Blocked']);
	});

	it('offers a callee’s top-level answers, and keeps a saved answer that is not among the choices', () => {
		const steps = [
			{ parent_step_id: null, answers: [{ label: 'Done' }, { label: 'More' }] },
			{ parent_step_id: 'x', answers: [{ label: 'Nested' }] },
			{ parent_step_id: null, answers: null }
		];
		expect(calleeAnswers(steps)).toEqual(['Done', 'More']);
		expect(stopChoices(['Done'], 'done')).toEqual(['Done']);
		expect(stopChoices(['Done'], 'Gone')).toEqual(['Done', 'Gone']);
		expect(stopChoices(['Done'], undefined)).toEqual(['Done']);
	});
});

describe('loading and saving a stop answer (IMM-3525)', () => {
	it('loads it onto the for-each and saves back unchanged', () => {
		const { steps, links } = flowWith('Done');
		const { flow, ids } = fromServer(steps, links);
		expect(flow.rows[1].forEach?.stopAnswer).toBe('Done');
		expect(planSave(flow, { steps, links }, ids)).toEqual({ ops: [] });
		// None loads as none.
		const plain = flowWith('');
		expect(fromServer(plain.steps, plain.links).flow.rows[1].forEach?.stopAnswer).toBeUndefined();
	});

	it('patches a change and a clear, and round-trips on the fake server', async () => {
		const server = workflowStepsServer(flowWith('').steps, flowWith('').links);
		let saved = server.state() as Saved;
		let { flow, ids } = fromServer(saved.steps, saved.links);
		const set = (f: Flow, stopAnswer: string): Flow => ({ rows: f.rows.map((r, i) => (i === 1 ? { ...r, forEach: { ...r.forEach!, stopAnswer } } : r)) });
		let plan = planSave(set(flow, 'Done'), saved, ids);
		expect(plan).toEqual({ ops: [{ op: 'patch', stepId: 'row-2', body: { stop_answer: 'Done' }, fieldNames: [] }] });
		await applyPlan((plan as { ops: Op[] }).ops, saved, ids, server.steps, server.links);
		expect(server.state().steps.find((s) => s.id === 'fe')?.stop_answer).toBe('Done');
		saved = server.state() as Saved;
		({ flow, ids } = fromServer(saved.steps, saved.links));
		expect(flow.rows[1].forEach?.stopAnswer).toBe('Done');
		expect(planSave(flow, saved, ids)).toEqual({ ops: [] });
		plan = planSave(set(flow, ''), saved, ids);
		expect(plan).toEqual({ ops: [{ op: 'patch', stepId: 'row-2', body: { stop_answer: '' }, fieldNames: [] }] });
		await applyPlan((plan as { ops: Op[] }).ops, saved, ids, server.steps, server.links);
		expect(server.state().steps.find((s) => s.id === 'fe')?.stop_answer).toBe('');
	});

	it('sends it when the for-each is new', () => {
		const steps = [step('a', 0, { output_fields: [items] })];
		const { flow, ids } = fromServer(steps, []);
		const fe: ForEach = { stepId: flow.rows[0].steps[0].id, fieldId: flow.rows[0].steps[0].outcomes[0].fields[0].id, concurrency: 1, workflowId: null, inputMap: {}, name: 'Passes', stopAnswer: ' Done ', body: [{ id: 'row-9', steps: [{ id: 'b', title: 'B', prompt: 'do b', outcomes: [] }] }] };
		const next: Flow = { rows: [...flow.rows, { id: 'row-8', steps: [], forEach: fe } as Row] };
		const plan = planSave(next, { steps, links: [] }, ids);
		if ('problem' in plan) throw new Error(plan.problem);
		const create = plan.ops.find((o) => o.op === 'create' && o.stepId === 'row-8') as { body: Record<string, unknown> } | undefined;
		expect(create?.body).toMatchObject({ kind: 'for_each', stop_answer: 'Done' });
	});
});

describe('the Outline (IMM-3525)', () => {
	it('says what a for-each stops on', () => {
		const { steps, links } = flowWith('Done');
		const { flow } = fromServer(steps, links);
		expect(stopLabel(flow.rows[1].forEach!)).toBe('stops on Done');
		const labels = flatten(outlineOf(flow, [])).map((i) => i.label);
		expect(labels).toContain('For each: Observe, stops on Done');
		const plain = fromServer(flowWith('').steps, flowWith('').links).flow;
		expect(flatten(outlineOf(plain, [])).map((i) => i.label)).toContain('For each: Observe');
	});
});

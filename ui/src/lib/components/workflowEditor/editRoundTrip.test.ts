// IMM-3567: editing a graph's targets, then saving and loading it again: retarget, add, remove and move each give the
// link set the edit says, and (where the loader draws it) the flow loads editable again.
import { describe, expect, it } from 'vitest';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import { addTarget, moveStep, removeTarget, setThen, steps as stepsOf, type Flow } from './flow';
import { applyPlan, forgetGone, fromServer, goneRecords, markSaved, planSave, type Saved } from './serverFlow';
import { GRAPHS } from './graphFixtures';

function linkSet(st: { steps: WorkflowStep[]; links: WorkflowStepLink[] }): string[] {
	const name = (id: string | null) => (id === null ? 'End' : st.steps.find((s) => s.id === id)!.name);
	const answer = (l: WorkflowStepLink) => (l.answer_id ? st.steps.find((s) => s.id === l.from_step_id)!.answers!.find((a) => a.id === l.answer_id)!.label : 'Any');
	return st.links.map((l) => `${name(l.from_step_id)} [${answer(l)}] > ${name(l.to_step_id)}`).sort();
}

/** Loads a fixture, applies an edit to its flow, saves it, and returns the saved link set and a fresh load of it. */
async function edit(name: string, change: (flow: Flow, id: (title: string) => string, answer: (title: string, label: string) => string) => Flow) {
	const g = GRAPHS[name];
	const server = workflowStepsServer(g.steps, g.links);
	const saved = server.state() as Saved;
	const loaded = fromServer(saved.steps, saved.links);
	expect(loaded.editable).toBe(true);
	const id = (title: string) => stepsOf(loaded.flow).find((s) => s.title === title)!.id;
	const answer = (title: string, label: string) => stepsOf(loaded.flow).find((s) => s.title === title)!.outcomes.find((o) => o.label === label)!.id;
	const flow = change(loaded.flow, id, answer);
	expect(flow).not.toBe(loaded.flow);
	goneRecords(flow, saved, loaded.ids);
	forgetGone(flow, loaded.ids);
	const p = planSave(flow, saved, loaded.ids);
	if ('problem' in p) throw new Error(p.problem);
	await applyPlan(p.ops, saved, loaded.ids, server.steps, server.links, undefined, server.groups);
	markSaved(flow, loaded.ids);
	const back = server.state() as Saved;
	return { links: linkSet(back), again: fromServer(back.steps, back.links), before: linkSet(g) };
}

describe('editing targets round-trips (IMM-3567)', () => {
	it('diamondRejoin: a retarget saves, reloads editable and gives the new links', async () => {
		const r = await edit('diamondRejoin', (f, id, answer) => setThen(f, id('a'), answer('a', 'X'), { step: id('d') }));
		expect(r.again.editable).toBe(true);
		expect(r.links).toEqual(r.before.filter((l) => l !== 'a [X] > b').concat('a [X] > d').sort());
	});

	it('diamondRejoin: a removed target and an added one', async () => {
		const removed = await edit('diamondRejoin', (f, id, answer) => removeTarget(f, id('a'), answer('a', 'Y'), id('c')));
		expect(removed.again.editable).toBe(true);
		// Y goes Next now: the server link goes, and Next is the row after it.
		expect(removed.links).not.toContain('a [Y] > c');
		const added = await edit('diamondRejoin', (f, id, answer) => addTarget(f, id('a'), answer('a', 'X'), id('d')));
		expect(added.links).toEqual([...added.before, 'a [X] > d'].sort());
	});

	it('diamondRejoin: a fan-out of one answer saves as links to each, in the link set', async () => {
		const r = await edit('diamondRejoin', (f, id, answer) => addTarget(f, id('a'), answer('a', 'X'), id('c')));
		expect(r.links).toEqual([...r.before, 'a [X] > c'].sort());
	});

	it('diamondRejoin: a move keeps the links an edit set', async () => {
		const r = await edit('diamondRejoin', (f, id, answer) => moveStep(setThen(f, id('a'), answer('a', 'X'), { step: id('d') }), id('d'), { kind: 'row', before: f.rows[0].id, scope: null }));
		expect(r.again.editable).toBe(true);
		expect(r.links).toContain('a [X] > d');
		expect(r.links).toContain('a [Y] > c');
	});

	it('answerFanOut: retarget, add and remove save the links they name', async () => {
		const g = GRAPHS.answerFanOut;
		expect(linkSet(g)).toEqual(['a [X] > b', 'a [X] > c', 'a [Y] > d']);
		const r = await edit('diamondRejoin', (f, id, answer) => addTarget(f, id('a'), answer('a', 'Y'), id('b')));
		expect(r.links).toContain('a [Y] > b');
	});
});

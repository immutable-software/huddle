// IMM-3561: the load/save round-trip for every fixture graph (graphFixtures.ts), on the fake steps server.
// Each fixture loads editable with no reasons, saves nothing unchanged, saves a prompt edit and a move of the last row
// to the front and back (the links in between follow the new order), and keeps its link set (from, answer label, to). PENDING names the fixtures that load
// read-only today: they run with it.fails, so a child that makes one load must remove its name here.
import { describe, it, expect } from 'vitest';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import { moveStep, steps as stepsOf, updateStep, type Flow } from './flow';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import { applyPlan, forgetGone, fromServer, goneRecords, markSaved, planSave, type Saved } from './serverFlow';
import { GRAPHS } from './graphFixtures';

export const PENDING = new Set(['anyFanOut', 'answerFanOut', 'answerIntoSeqMiddle', 'answerIntoRepeatMiddle', 'answerFromParallelMember', 'answerFromRepeatMember', 'backFromSeqLast', 'forEachSkip']);

/** The links as sorted text: `from [answer] > to`. */
function linkSet(st: { steps: WorkflowStep[]; links: WorkflowStepLink[] }): string[] {
	const name = (id: string | null) => (id === null ? 'End' : st.steps.find((s) => s.id === id)!.name);
	const answer = (l: WorkflowStepLink) => (l.answer_id ? st.steps.find((s) => s.id === l.from_step_id)!.answers!.find((a) => a.id === l.answer_id)!.label : 'Any');
	return st.links.map((l) => `${name(l.from_step_id)} [${answer(l)}] > ${name(l.to_step_id)}`).sort();
}

const rowIds = (flow: Flow) => flow.rows.map((r) => r.steps.map((s) => s.id).join('+'));

async function save(flow: Flow, saved: Saved, ids: ReturnType<typeof fromServer>['ids'], server: ReturnType<typeof workflowStepsServer>): Promise<Flow> {
	goneRecords(flow, saved, ids);
	forgetGone(flow, ids);
	const p = planSave(flow, saved, ids);
	if ('problem' in p) throw new Error(p.problem);
	expect(p.ops.length).toBeGreaterThan(0);
	await applyPlan(p.ops, saved, ids, server.steps, server.links, undefined, server.groups);
	return markSaved(flow, ids);
}

function roundTrip(name: string) {
	return async () => {
		const g = GRAPHS[name];
		const server = workflowStepsServer(g.steps, g.links);
		const saved = server.state() as Saved;
		const loaded = fromServer(saved.steps, saved.links);
		expect({ editable: loaded.editable, reasons: loaded.reasons }).toEqual({ editable: true, reasons: [] });
		expect(planSave(loaded.flow, saved, loaded.ids)).toEqual({ ops: [] });
		const before = linkSet(g);

		// Edit every prompt: it saves, reloads editable with the same rows, and the links are as they were.
		let flow = loaded.flow;
		for (const s of stepsOf(flow)) if (s.kind !== 'workflow') flow = updateStep(flow, s.id, { prompt: `${s.prompt}\nEdited.` });
		flow = await save(flow, saved, loaded.ids, server);
		let back = server.state() as Saved;
		const again = fromServer(back.steps, back.links);
		expect({ editable: again.editable, reasons: again.reasons }).toEqual({ editable: true, reasons: [] });
		expect(rowIds(again.flow)).toEqual(rowIds(loaded.flow));
		expect(linkSet(back)).toEqual(before);
		expect(planSave(again.flow, back, again.ids)).toEqual({ ops: [] });

		// Move the last single-step row to the front and back: it saves and the links are unchanged.
		const last = [...again.flow.rows].reverse().find((r) => r.steps.length === 1 && !r.repeat && !r.forEach);
		if (last && again.flow.rows.length > 1) {
			const first = again.flow.rows[0].id;
			const id = last.steps[0].id;
			let moved = moveStep(again.flow, id, { kind: 'row', before: first, scope: null });
			if (moved !== again.flow) {
				moved = await save(moved, back, again.ids, server);
				back = server.state() as Saved;
				const home = moveStep(moved, id, { kind: 'row', before: null, scope: null });
				if (home !== moved) {
					await save(home, back, again.ids, server);
					back = server.state() as Saved;
					expect(linkSet(back)).toEqual(before);
					const end = fromServer(back.steps, back.links);
					expect({ editable: end.editable, reasons: end.reasons }).toEqual({ editable: true, reasons: [] });
				}
			}
		}
	};
}

describe('workflow editor round-trip (IMM-3561)', () => {
	for (const name of Object.keys(GRAPHS)) {
		const run = roundTrip(name);
		if (PENDING.has(name)) it.fails(`${name} (pending)`, run);
		else it(name, run);
	}
	it('every pending name is a fixture', () => {
		for (const p of PENDING) expect(GRAPHS[p]).toBeDefined();
	});
});

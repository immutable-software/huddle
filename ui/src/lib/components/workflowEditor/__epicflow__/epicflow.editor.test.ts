// The editor check for the Epic flow v2 (IMM-3561): run it with
//   cd ui && pnpm exec vitest run src/lib/components/workflowEditor/__epicflow__
// The *.steps.json are each workflow's steps and links as the server's routes return them after the real import
// (written by epicflow_validate_test.go). For each workflow it runs the editor's own load (fromServer) and save
// (planSave, applyPlan on the fake steps server): it loads editable with no read-only reason, an unchanged load saves
// nothing, and an edit saves, reloads editable with the same rows, and leaves every link as it was.
import { describe, it, expect } from 'vitest';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import { steps as stepsOf, updateStep, bodyOf, type Row } from '../flow';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import { applyPlan, forgetGone, fromServer, goneRecords, markSaved, planSave, type Saved } from '../serverFlow';

const files = import.meta.glob('./*.steps.json', { eager: true, import: 'default' }) as Record<string, { name: string; steps: WorkflowStep[]; links: WorkflowStepLink[] }>;
// The Go test's in-memory store returns max_runs 0 for an unset cap; Postgres stores the default, 3 (IMM-3526).
for (const wf of Object.values(files)) for (const s of wf.steps) if (!s.max_runs) s.max_runs = 3;

/** Rows as titles: a step its title, a group or Repeat its titles (a Repeat marked), a for-each its name and body. */
type Shape = string | string[] | { [name: string]: Shape[] };
function shape(rows: Row[]): Shape[] {
	return rows.map((r) => (r.forEach ? { [r.forEach.name]: shape(bodyOf(r.forEach)) } : r.repeat ? ['Repeat', ...r.steps.map((s) => s.title)] : r.steps.length === 1 ? r.steps[0].title : r.steps.map((s) => s.title)));
}

const linkNames = (st: { steps: WorkflowStep[]; links: WorkflowStepLink[] }) => {
	const name = (id: string | null) => (id === null ? 'End' : st.steps.find((s) => s.id === id)!.name);
	const answer = (l: WorkflowStepLink) => (l.answer_id ? ` [${st.steps.find((s) => s.id === l.from_step_id)!.answers!.find((a) => a.id === l.answer_id)!.label}]` : ' [Any]');
	return st.links.map((l) => `${name(l.from_step_id)}${answer(l)} > ${name(l.to_step_id)}`).sort();
};

describe('Epic flow v2 in the new editor', () => {
	expect(Object.keys(files).length).toBe(7);
	for (const [file, wf] of Object.entries(files)) {
		it(`${wf.name} loads editable and saves back unchanged (${file})`, async () => {
			const callees = [...new Set(wf.steps.map((s) => s.call_workflow_id).filter((x): x is string => !!x))];
			const server = workflowStepsServer(wf.steps, wf.links, [], { workflows: callees });
			const saved = server.state() as Saved;
			const loaded = fromServer(saved.steps, saved.links);
			expect({ editable: loaded.editable, reasons: loaded.reasons }).toEqual({ editable: true, reasons: [] });
			console.log(wf.name, JSON.stringify(shape(loaded.flow.rows)));
			// An unchanged load writes nothing.
			expect(planSave(loaded.flow, saved, loaded.ids)).toEqual({ ops: [] });
			// An edit: every step's prompt (or gate message) gets a line; the save and a reload keep rows and links.
			let flow = loaded.flow;
			for (const s of stepsOf(flow)) if (s.kind !== 'workflow') flow = updateStep(flow, s.id, { prompt: `${s.prompt}\nEdited.` });
			goneRecords(flow, saved, loaded.ids);
			forgetGone(flow, loaded.ids);
			const p = planSave(flow, saved, loaded.ids);
			if ('problem' in p) throw new Error(p.problem);
			expect(p.ops.length).toBeGreaterThan(0);
			await applyPlan(p.ops, saved, loaded.ids, server.steps, server.links, undefined, server.groups);
			flow = markSaved(flow, loaded.ids);
			expect(planSave(flow, saved, loaded.ids)).toEqual({ ops: [] });
			const back = server.state() as Saved;
			const again = fromServer(back.steps, back.links);
			expect({ editable: again.editable, reasons: again.reasons }).toEqual({ editable: true, reasons: [] });
			expect(shape(again.flow.rows)).toEqual(shape(loaded.flow.rows));
			expect(linkNames(back)).toEqual(linkNames(wf));
			expect(back.steps.filter((s) => s.kind !== 'sub_workflow' && s.kind !== 'for_each').every((s) => (s.prompt ?? '').endsWith('Edited.'))).toBe(true);
			expect(planSave(again.flow, back, again.ids)).toEqual({ ops: [] });
		});
	}
});

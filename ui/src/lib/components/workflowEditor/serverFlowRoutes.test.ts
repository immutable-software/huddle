import { describe, it, expect } from 'vitest';
import type { WorkflowStep } from '$lib/api/workflowSteps';
import type { WorkflowStepLink } from '$lib/api/workflowLinks';
import type { WorkflowGroup } from '$lib/api/workflowGroups';
import type { Flow, Row, Then } from './flow';
import { workflowStepsServer } from '$lib/testing/workflowStepsServer';
import { applyPlan, fromServer, markSaved, planSave, type Op, type Saved } from './serverFlow';
import { L, S, type Graph } from './graphFixtures';

// IMM-3563: planSave writes a link for every route the model holds (fan-out, any step of the scope as a target, answers
// of parallel and Repeat members, a row's own `then`). Flows are loaded from a plain graph and given `then` by hand,
// as the loader and the editor do not set them yet; applyPlan on the fake server must leave exactly the expected links.

const GA = 'bbbbbbbb-0000-4000-8000-00000000000a';
const grp = { id: GA, label: 'Group 1', color: 'gray' } as unknown as WorkflowGroup;
const grouped = { group_id: GA };
const join = (id: string, position: number) => S(id, position, [], { kind: 'join', prompt: '' });

/** The links as sorted text: `from [answer] > to`. */
function linkSet(st: { steps: WorkflowStep[]; links: WorkflowStepLink[] }): string[] {
	const name = (id: string | null) => (id === null ? 'End' : st.steps.find((s) => s.id === id)!.name);
	const answer = (l: WorkflowStepLink) => (l.answer_id ? st.steps.find((s) => s.id === l.from_step_id)!.answers!.find((a) => a.id === l.answer_id)!.label : 'Any');
	return st.links.map((l) => `${name(l.from_step_id)} [${answer(l)}] > ${name(l.to_step_id)}`).sort();
}

type Open = { server: ReturnType<typeof workflowStepsServer>; flow: Flow; saved: Saved; ids: ReturnType<typeof fromServer>['ids'] };
function open(g: Graph, groups: WorkflowGroup[] = []): Open {
	const server = workflowStepsServer(g.steps, g.links, groups);
	const saved = server.state() as Saved;
	const { flow, ids, editable, reasons } = fromServer(saved.steps, saved.links);
	expect({ editable, reasons }).toEqual({ editable: true, reasons: [] });
	return { server, flow, saved, ids };
}

const mapRows = (rows: Row[], f: (r: Row) => Row): Row[] => rows.map((r) => f({ ...r, ...(r.forEach?.body ? { forEach: { ...r.forEach, body: mapRows(r.forEach.body, f) } } : {}) }));
/** Sets a step's output route: `outcome` a label (null: its Any). */
function route(flow: Flow, step: string, outcome: string | null, then: Then): Flow {
	return {
		rows: mapRows(flow.rows, (r) => ({
			...r,
			steps: r.steps.map((s) =>
				s.id !== step ? s : outcome === null ? { ...s, then } : { ...s, outcomes: s.outcomes.map((o) => (o.label === outcome ? { ...o, then } : o)) }
			)
		}))
	};
}
const rowThen = (flow: Flow, first: string, then: Then): Flow => ({ rows: flow.rows.map((r) => (r.steps[0]?.id === first || r.id === first ? { ...r, then } : r)) });

const planOf = (o: Open, flow: Flow): Op[] => {
	const p = planSave(flow, o.saved, o.ids);
	if ('problem' in p) throw new Error(p.problem);
	return p.ops;
};
async function save(o: Open, flow: Flow): Promise<Op[]> {
	const ops = planOf(o, flow);
	await applyPlan(ops, o.saved, o.ids, o.server.steps, o.server.links, undefined, o.server.groups);
	o.flow = markSaved(flow, o.ids);
	expect(planOf(o, o.flow)).toEqual([]);
	return ops;
}

const chain = (answers: string[] = []) => ({ steps: [S('a', 0, answers), S('b', 1), S('c', 2), S('d', 3), S('e', 4)], links: [L('a', 'b'), L('b', 'c'), L('c', 'd'), L('d', 'e')] });

describe('planSave: routes (IMM-3563)', () => {
	it('writes one link per target of a fan-out on a step Any', async () => {
		const o = open(chain());
		await save(o, route(o.flow, 'a', null, { steps: ['c', 'd'] }));
		expect(linkSet(o.server.state())).toEqual(['a [Any] > c', 'a [Any] > d', 'b [Any] > c', 'c [Any] > d', 'd [Any] > e']);
	});

	it('changes a fan-out from [b, c] to [c, d] by one unlink and one link', async () => {
		const o = open(chain());
		await save(o, route(o.flow, 'a', null, { steps: ['b', 'c'] }));
		const ops = await save(o, route(o.flow, 'a', null, { steps: ['c', 'd'] }));
		expect(ops.map((x) => x.op).sort()).toEqual(['link', 'unlink']);
		expect(linkSet(o.server.state()).filter((l) => l.startsWith('a '))).toEqual(['a [Any] > c', 'a [Any] > d']);
	});

	it('writes an answer fan-out, and changes it by the difference', async () => {
		const o = open(chain(['X', 'Y']));
		await save(o, route(o.flow, 'a', 'X', { steps: ['b', 'c'] }));
		expect(linkSet(o.server.state()).filter((l) => l.startsWith('a '))).toEqual(['a [Any] > b', 'a [X] > b', 'a [X] > c']);
		const ops = await save(o, route(o.flow, 'a', 'X', { steps: ['c', 'd'] }));
		expect(ops.map((x) => x.op).sort()).toEqual(['link', 'unlink']);
		expect(linkSet(o.server.state()).filter((l) => l.startsWith('a '))).toEqual(['a [Any] > b', 'a [X] > c', 'a [X] > d']);
	});

	it('refuses an output of 11 targets, with no ops', () => {
		const steps = [S('a', 0), ...Array.from({ length: 11 }, (_, i) => S(`t${i}`, i + 1))];
		const o = open({ steps, links: steps.slice(0, -1).map((s, i) => L(s.id, steps[i + 1].id)) });
		const p = planSave(route(o.flow, 'a', null, { steps: steps.slice(1).map((s) => s.id) }), o.saved, o.ids);
		expect(p).toEqual({ problem: expect.stringContaining('more than 10') });
		expect(p).not.toHaveProperty('ops');
	});

	it('links straight to a sequential group member, and from the group last step own then', async () => {
		const o = open({ steps: [S('a', 0, ['X']), S('b', 1, [], grouped), S('c', 2, [], grouped), S('d', 3)], links: [L('a', 'b'), L('b', 'c'), L('c', 'd')] }, [grp]);
		let flow = route(o.flow, 'a', 'X', { step: 'c' });
		flow = route(flow, 'c', null, { loop: 'a' });
		await save(o, flow);
		expect(linkSet(o.server.state())).toEqual(['a [Any] > b', 'a [X] > c', 'b [Any] > c', 'c [Any] > a']);
	});

	it('writes the answers of a parallel member, and a parallel group own then on its join', async () => {
		const g = { steps: [S('s', 0), S('p1', 1, ['Bad'], grouped), S('p2', 2, [], grouped), join('j', 3), S('e', 4), S('f', 5)], links: [L('s', 'p1'), L('s', 'p2'), L('p1', 'j'), L('p2', 'j'), L('j', 'e'), L('e', 'f')] };
		const o = open(g, [grp]);
		let flow = route(o.flow, 'p1', 'Bad', { step: 'e' });
		flow = rowThen(flow, 'p1', { step: 'f' });
		await save(o, flow);
		expect(linkSet(o.server.state())).toEqual(['e [Any] > f', 'j [Any] > f', 'p1 [Any] > j', 'p1 [Bad] > e', 'p2 [Any] > j', 's [Any] > p1', 's [Any] > p2']);
	});

	it('writes the other answers of a Repeat member, not its until', async () => {
		const g = { steps: [S('a', 0), S('b', 1, ['Stop']), S('c', 2)], links: [L('a', 'b'), L('b', 'a'), L('b', 'c', 'Stop')] };
		const o = open(g, [grp]);
		// The editor adds the answer; the loader does not yet draw one the server holds (IMM-3564).
		const skip = { id: 'skip', label: 'Skip', fields: [] };
		const flow = { rows: o.flow.rows.map((r) => ({ ...r, steps: r.steps.map((x) => (x.id === 'a' ? { ...x, outcomes: [skip, ...x.outcomes] } : x)) })) };
		await save(o, route(flow, 'a', 'Skip', { step: 'c' }));
		expect(linkSet(o.server.state())).toEqual(['a [Any] > b', 'a [Skip] > c', 'b [Any] > a', 'b [Stop] > c']);
	});

	it('writes the own then of a for-each', async () => {
		const src = S('src', 0, [], { output_fields: [{ name: 'items', label: 'Items', type: 'text', list: true, description: '' } as never] });
		const g = { steps: [src, S('f', 1, [], { kind: 'for_each', prompt: '', list_path: 'steps.src.output.items', concurrency: 1 }), S('b', 2), S('c', 3)], links: [L('src', 'f'), L('f', 'b'), L('b', 'c')] };
		const o = open(g);
		const fe = o.flow.rows.find((r) => r.forEach)!;
		await save(o, rowThen(o.flow, fe.id, { step: 'c' }));
		expect(linkSet(o.server.state())).toEqual(['b [Any] > c', 'f [Any] > c', 'src [Any] > f']);
	});
});

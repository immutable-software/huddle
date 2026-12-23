import { deriveItems } from '$lib/workflowRunState';
import { bodyOf, steps as flowSteps, type Flow, type Row } from './flow';
import { itemKey, type ItemRuns, type RunRead } from './runGraph';

/**
 * IMM-3556: the steps a run took, in the order they ran, for the run page's previous, next and current buttons.
 * A stop is one step of one run (the top run, or a for-each item's child run), with the passes (for-each items) it is
 * inside, outer first, so choosing it can switch the pass shown. A for-each is not a stop; its items' steps follow it in
 * item order, each pass's steps in `seq` order. A step that ran more than once (a Repeat) is one stop, at its first run.
 */
export interface RunStop {
	/** The editor's step id. */
	id: string;
	/** The run its executions are of. */
	runID: string | undefined;
	/** The for-each items it is in, outer first: the selection key (itemKey) and the item's index. */
	passes: { key: string; index: number }[];
}

export interface RunStops {
	stops: RunStop[];
	/** The child runs the order needs and has not read yet: each for-each item's, at every depth reached. */
	need: string[];
}

function forEachRows(rows: Row[], out: Map<string, { rowId: string; body: boolean }[]>, serverOf: (id: string) => string | undefined) {
	for (const row of rows) {
		if (!row.forEach) continue;
		const server = serverOf(row.id);
		const body = bodyOf(row.forEach);
		if (server) out.set(server, [...(out.get(server) ?? []), { rowId: row.id, body: body.length > 0 }]);
		forEachRows(body, out, serverOf);
	}
}

export function runStops(flow: Flow, serverOf: (id: string) => string | undefined, run: RunRead, children: ItemRuns['children'] = {}): RunStops {
	const editorOf = new Map<string, string>();
	for (const s of flowSteps(flow)) {
		const server = serverOf(s.id);
		if (server) editorOf.set(server, s.id);
	}
	const loops = new Map<string, { rowId: string; body: boolean }[]>();
	forEachRows(flow.rows, loops, serverOf);

	const stops: RunStop[] = [];
	const need: string[] = [];
	const seen = new Set<string>();
	const walk = (r: RunRead, passes: RunStop['passes']) => {
		const ran = [...(r.steps ?? [])].sort((a, b) => a.seq - b.seq);
		for (const e of ran) {
			const loop = loops.get(e.step_id)?.[0];
			if (loop) {
				if (!loop.body) continue;
				for (const it of deriveItems(e, r.children ?? []).list) {
					if (!it.runID) continue;
					const child = children?.[it.runID];
					if (!child) {
						need.push(it.runID);
						continue;
					}
					walk({ ...child, id: child.id ?? it.runID }, [...passes, { key: itemKey(r.id, loop.rowId), index: it.index }]);
				}
				continue;
			}
			const id = editorOf.get(e.step_id);
			if (!id) continue;
			const once = `${r.id ?? ''}:${id}`;
			if (seen.has(once)) continue;
			seen.add(once);
			stops.push({ id, runID: r.id, passes });
		}
	};
	walk(run, []);
	return { stops, need };
}

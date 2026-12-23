import { graphModel, type GraphScope } from './graphModel';
import { routeKey, takenRoute } from './branches';
import { bodyOf, steps as flowSteps, type Flow, type Row } from './flow';
import type { RunGraph } from './runGraph';

/**
 * IMM-3609: a run's state drawn on the minimal graph (IMM-3553, IMM-3600): the seams MinimalGraph takes (`cardClass`,
 * `lineClass`, `termLit`, `portTaken`, `trailWidth`, `lineLabel`, `frameClass`), worked out from the flow drawn, the run's
 * graph (runGraph) and the card whose details are open. Shared by the run view (WorkflowRunGraph) and the editor's run
 * mode, so both draw a run the same way. Every input is a getter: call it while the component is being set up.
 */
export function runOverlay(o: {
	flow: () => Flow;
	shown: () => RunGraph | null;
	/** A server answer id for an editor outcome id (the run's snapshot is the saved workflow). */
	answerId: (outcomeId: string) => string | undefined;
	/** The card whose details are open: its step and the run it is of. */
	opened: () => { id: string; run?: string } | null;
	/** Whether a card has a link to its child run (it takes room in the trail). */
	hasRunHref: () => boolean;
}) {
	/** A step has started: it ran, or (a call form's Workflow card) its pass did. */
	const started = (c: { last?: unknown; called?: boolean } | undefined) => c?.last !== undefined || c?.called === true;
	const scopes = (m: GraphScope): GraphScope[] => [m, ...m.nodes.flatMap((n) => (n.inner ? scopes(n.inner) : []))];

	/** Every step's route the run took (a step that finished without naming an answer took its own route). */
	const taken = $derived.by(() => {
		const out = new Set<string>();
		const shown = o.shown();
		if (!shown) return out;
		for (const st of flowSteps(o.flow())) {
			const card = shown.cards[st.id];
			const t = takenRoute(st, card, o.answerId);
			if (t !== undefined) out.add(routeKey(st.id, t));
			else if (card?.state === 'finished') out.add(routeKey(st.id, null));
		}
		return out;
	});
	const edges = $derived(o.shown() ? scopes(graphModel(o.flow())).flatMap((sc) => sc.edges) : []);
	/** The edges the run took: their route was taken, a failed step's way to Fail, or a Start into a step that ran. */
	const takenEdges = $derived(
		edges.filter((e) => {
			const cards = o.shown()?.cards;
			return taken.has(e.key.split('>')[0]) || (e.fail && cards?.[e.from]?.state === 'failed') || (e.from.endsWith('#start') && started(cards?.[e.to]));
		})
	);
	const takenKeys = $derived(new Set(takenEdges.map((e) => e.key)));
	const reached = $derived(new Set(takenEdges.map((e) => e.to)));

	/** A Repeat's note on its loop line: the round it is in, of the most it may go (the line is the row's last step's). */
	const repeatNote = $derived.by(() => {
		const out = new Map<string, string>();
		const shown = o.shown();
		if (!shown) return out;
		const walk = (rows: Row[]) => {
			for (const r of rows) {
				if (r.forEach) walk(bodyOf(r.forEach));
				const st = r.repeat ? shown.rows[r.id] : undefined;
				const last = r.steps[r.steps.length - 1];
				if (st?.kind === 'repeat' && last && st.rounds > 0) out.set(last.id, `round ${st.rounds} of ${st.max}`);
			}
		};
		walk(o.flow().rows);
		return out;
	});

	const isOpened = (id: string) => {
		const open = o.opened();
		return open !== null && open.id === id && o.shown()?.cards[id]?.runID === open.run;
	};
	return {
		lineClass: (key: string) => (takenKeys.has(key) ? 'taken' : 'idle'),
		/** The room a card's trail takes: the state icon, the open-run link, a running step's time, a repeated step's count. */
		trailWidth: (id: string) => {
			const c = o.shown()?.cards[id];
			return c ? 22 + (c.view.child && o.hasRunHref() ? 16 : 0) + (c.state === 'running' || c.loading ? 40 : 0) + (c.rounds > 1 ? 22 : 0) : 0;
		},
		portTaken: (key: string) => taken.has(key),
		/** A loop line's key is the route key of the step it leaves, then maybe the target. */
		lineLabel: (key: string) => {
			for (const [id, note] of repeatNote) if (key.startsWith(`${id}:`) || key.startsWith(`${id}>`)) return note;
			return undefined;
		},
		/** Start is lit once anything ran; End and Fail once a taken route leads to them. */
		termLit: (id: string) => (id.endsWith('#start') ? Object.values(o.shown()?.cards ?? {}).some(started) : reached.has(id)),
		cardClass: (id: string) => {
			const c = o.shown()?.cards[id];
			return c ? `run-${c.state}${isOpened(id) ? ' opened' : ''}` : undefined;
		},
		frameClass: (rowId: string) => {
			const st = o.shown()?.rows[rowId];
			return st?.kind === 'foreach' && st.card ? `run-${st.card.state}` : undefined;
		},
		isOpened,
		started
	};
}

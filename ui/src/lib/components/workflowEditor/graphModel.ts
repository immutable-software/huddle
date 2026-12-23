import {
	bodyOf,
	cardKindOf,
	fieldsOf,
	hasNamedOutcome,
	isGate,
	isParallel,
	mayRoute,
	nextEntries,
	rowEntry,
	thenTargets,
	UNTITLED,
	type CardKind,
	type Flow,
	type Outcome,
	type Row,
	type Scope,
	type StepNode,
	type Then
} from './flow';
import { routeKey } from './branches';
import { bandsOf, type SectionDraft } from './sections';
import { textWidth } from './textWidth';

/**
 * IMM-3581: the minimal graph's model, built from the editor's Flow. Pure: per scope (the top level, each for-each body)
 * its nodes, each step's answer ports, one edge per target of every port, and each node's rank (row). No DOM and no
 * positions: placement (IMM-3582) and the renderer build on it. Route logic comes from flow.ts and branches.ts
 * (mayRoute, nextEntries, thenTargets, routeKey and the `Branch.key` form), not re-derived.
 */

/** Card constants from IMM-3552, in px. */
export const CARD = {
	pad: 3,
	glyph: 14,
	gap: 4,
	h: 20,
	hPorts: 32,
	outputs: 16,
	port: 34,
	portPad: 10,
	header: 24,
	terminalH: 18,
	terminalPad: 18
} as const;

/**
 * IMM-3596: the fixed parts of a minimal step card's title line, in px. The model sizes the card from these and
 * MinimalStepCard draws the line with them, so they cannot drift. `border` is the card's 2.5px left and 1px right edge.
 * No run state slot yet: no caller passes a trail (IMM-3557), and reserving one widens every card (see the PR).
 */
export const TITLE_LINE = {
	pad: 3,
	border: 3.5,
	icon: 12,
	gap: 3
} as const;

/** IMM-3596: a step card's width for its title, whole px (rounded up so the title never clips by a fraction). */
export function titleLineWidth(title: string): number {
	const fixed = TITLE_LINE.pad * 2 + TITLE_LINE.border + TITLE_LINE.icon + TITLE_LINE.gap;
	return Math.ceil(fixed + textWidth(title, 'title'));
}

export type NodeKind = 'start' | 'step' | 'foreach' | 'end' | 'fail';

export interface GraphPort {
	/** The route's key (routeKey): `<step id>:<outcome id>`, or `<step id>:any` for the Any / Other / only port. */
	key: string;
	/** The answer's name; empty for a step with no answers. */
	label: string;
	/** A port named Failed: drawn red, and goes to Fail when it has no link. */
	fail: boolean;
	/** The outcome it is (null: the step's own route). */
	outcomeId: string | null;
	/** Its width on the card's bottom edge. */
	width: number;
}

export interface GraphNode {
	/** A step's id, a for-each's row id, or `<scope>#start`, `<scope>#end`, `<scope>#fail` (scope '' at the top). */
	id: string;
	kind: NodeKind;
	cardKind?: CardKind;
	/** The title, or a terminal's label (End pass and Fail run inside a for-each body). */
	title: string;
	/** A for-each's second header line. */
	sub?: string;
	/** The step's section colour when it is at the top level and in a section. */
	color?: string;
	ports: GraphPort[];
	/** Its row: longest path from Start ignoring back edges; End and Fail one past the last step's. */
	rank: number;
	w: number;
	/** A for-each's is its header only: placement adds its inner scope. */
	h: number;
	/** A for-each's own scope. */
	inner?: GraphScope;
	/** IMM-3603: a for-each folded to its header: `inner` is empty and the frame is the header alone. */
	folded?: boolean;
}

export interface GraphEdge {
	/** The route's key, plus `>` and the target when the route fans out to several (Branch.key). */
	key: string;
	from: string;
	/** The port it leaves (GraphPort.key). */
	port: string;
	to: string;
	/** Into a node on the DFS stack from Start: a Repeat or a loop. */
	back: boolean;
	/** Goes to Fail, or leaves a Failed port. */
	fail: boolean;
}

export interface GraphScope {
	scope: Scope;
	nodes: GraphNode[];
	edges: GraphEdge[];
	/** Node ids by rank, in node order. */
	ranks: string[][];
}

export interface GraphOptions {
	/** Executed only (IMM-3556): keep only these steps (a for-each by its row id, or when a step of its body is kept). Edges to dropped steps are not drawn. */
	only?: Set<string>;
	/** Reduce a step to the one port it took: the answer it gave, or null for none (one unlabelled port). */
	answerOf?: (stepId: string) => string | null | undefined;
	/** Measured heights by node id, replacing the computed ones (an opened OUTPUTS list). */
	heights?: Record<string, number>;
	/** The workflow's sections, for the top level's colours. */
	sections?: SectionDraft[];
	/** Extra width in px a step's card needs after its title (the run view's state icon, IMM-3553); none by default. */
	trail?: (stepId: string) => number;
	/** IMM-3603: for-each row ids folded to their header: their body is left out of the graph. */
	folded?: ReadonlySet<string>;
}

const END = '#end';
const FAIL = '#fail';
const isFailed = (label: string) => label.trim().toLowerCase() === 'failed';
/** A route that leaves the default: `next` and unset are the default. */
const own = (t: Then | undefined): Then | undefined => (t === 'next' ? undefined : t);

function portOf(step: StepNode, o: Outcome | null, label: string): GraphPort {
	return {
		key: routeKey(step.id, o?.id ?? null),
		label,
		fail: isFailed(label),
		outcomeId: o?.id ?? null,
		width: label ? Math.max(CARD.port, textWidth(label, 'port') + CARD.portPad) : CARD.port
	};
}

/** A step's ports: its named outcomes (gate answers too), then Other when it has an own route beside them; else one unlabelled. */
function portsOf(flow: Flow, step: StepNode, taken: string | null | undefined): GraphPort[] {
	const named = step.outcomes.filter((o) => o.label !== null);
	const nameOf = (o: Outcome) => (o.label ?? '').trim() || 'Unnamed';
	if (taken !== undefined) {
		// Reduced to the one port it took: the outcome by name, else the own route (labelled with the answer).
		const hit = taken === null ? undefined : named.find((o) => nameOf(o).toLowerCase() === taken.trim().toLowerCase());
		return [hit ? portOf(step, hit, nameOf(hit)) : portOf(step, null, hit === undefined && taken ? taken : '')];
	}
	const ports = named.map((o) => portOf(step, o, nameOf(o)));
	if (named.length > 0 && hasNamedOutcome(step) && !isGate(step) && own(step.then) !== undefined && mayRoute(flow, step.id, null)) ports.push(portOf(step, null, 'Other'));
	return ports.length > 0 ? ports : [portOf(step, null, '')];
}

function colourOf(flow: Flow, sections: SectionDraft[] | undefined): (rowIndex: number) => string | undefined {
	const bands = bandsOf(flow, sections ?? []);
	return (i) => bands.filter((b) => b.index <= i).at(-1)?.section.color;
}

interface Owner {
	node: GraphNode;
	row: Row;
	step?: StepNode;
}

function build(flow: Flow, rows: Row[], scope: Scope, o: GraphOptions): GraphScope {
	const key = scope ?? '';
	const colour = scope === null ? colourOf(flow, o.sections) : () => undefined;
	const owners: Owner[] = [];
	const known = new Set<string>();
	const kept = new Set<string>();
	const keep = (id: string, ok: boolean) => (known.add(id), ok && kept.add(id));
	const make = (node: Omit<GraphNode, 'rank' | 'h'> & { h: number }): GraphNode => ({ ...node, rank: 0, h: o.heights?.[node.id] ?? node.h });
	rows.forEach((row, ri) => {
		if (row.forEach) {
			const full = build(flow, bodyOf(row.forEach), row.id, o);
			const live = !o.only || o.only.has(row.id) || full.nodes.some((n) => n.kind === 'step' || n.kind === 'foreach');
			const folded = o.folded?.has(row.id) === true;
			const inner: GraphScope = folded ? { scope: row.id, nodes: [], edges: [], ranks: [] } : full;
			keep(row.id, live);
			if (!live) return;
			const sub = `for each item, ${row.forEach.concurrency} at a time`;
			const w = CARD.pad * 2 + CARD.glyph + CARD.gap + Math.max(textWidth(row.forEach.name, 'title'), textWidth(sub, 'port'));
			owners.push({
				node: make({
					id: row.id,
					kind: 'foreach',
					cardKind: 'prompt',
					title: row.forEach.name,
					sub,
					color: colour(ri),
					ports: [
						{
							key: routeKey(row.id, null),
							label: '',
							fail: false,
							outcomeId: null,
							width: CARD.port
						}
					],
					w,
					h: CARD.header,
					inner,
					...(folded ? { folded: true } : {})
				}),
				row
			});
			return;
		}
		for (const step of row.steps) {
			keep(step.id, !o.only || o.only.has(step.id));
			if (o.only && !o.only.has(step.id)) continue;
			const ports = portsOf(flow, step, o.answerOf?.(step.id));
			const title = step.title || UNTITLED;
			const labelled = ports.some((p) => p.label);
			const values = fieldsOf(step).length > 0;
			const w = Math.max(titleLineWidth(title) + (o.trail?.(step.id) ?? 0), ports.reduce((a, p) => a + p.width, 0) + CARD.pad * 2);
			owners.push({
				node: make({
					id: step.id,
					kind: 'step',
					cardKind: cardKindOf(step),
					title,
					color: colour(ri),
					ports,
					w,
					h: (labelled ? CARD.hPorts : CARD.h) + (values ? CARD.outputs : 0)
				}),
				row,
				step
			});
		}
	});

	const terminal = (id: string, kind: 'start' | 'end' | 'fail', title: string): GraphNode =>
		make({
			id: `${key}${id}`,
			kind,
			title,
			ports:
				kind === 'start'
					? [
							{
								key: `${key}#start`,
								label: '',
								fail: false,
								outcomeId: null,
								width: CARD.port
							}
						]
					: [],
			w: textWidth(title, 'terminal') + CARD.terminalPad,
			h: CARD.terminalH
		});
	const start = terminal('#start', 'start', 'Start');
	const ends: Partial<Record<'end' | 'fail', GraphNode>> = {};
	const nodeFor = (to: string) =>
		to === END ? (ends.end ||= terminal(END, 'end', scope === null ? 'End' : 'End pass')) : to === FAIL ? (ends.fail ||= terminal(FAIL, 'fail', scope === null ? 'Fail' : 'Fail run')) : undefined;
	const edges: GraphEdge[] = [];
	const link = (from: GraphNode, port: GraphPort, tos: string[]) => {
		const ids = [...new Set(tos)];
		for (const to of ids) {
			nodeFor(to);
			edges.push({
				key: ids.length > 1 ? `${port.key}>${to}` : port.key,
				from: from.id,
				port: port.key,
				to: to === END || to === FAIL ? `${key}${to}` : to,
				back: false,
				fail: port.fail || to === FAIL
			});
		}
	};

	/** The ids a list of targets keeps: those in the scope and kept; `dropped` when `only` removed one. */
	const filter = (ids: string[]) => ({
		ids: ids.filter((id) => kept.has(id)),
		dropped: ids.some((id) => known.has(id) && !kept.has(id))
	});
	const entries = (r: Row) => (r.forEach ? [r.id] : isParallel(r) ? r.steps.map((s) => s.id) : r.steps.length > 0 ? [rowEntry(r) ?? r.steps[0].id] : []);

	// Start goes to the first row with a kept entry, else End.
	const first = rows.map((r) => filter(entries(r)).ids).find((ids) => ids.length > 0);
	link(start, start.ports[0], first ?? [END]);

	for (const { node, row, step } of owners) {
		for (const port of node.ports) {
			const outcome = step?.outcomes.find((x) => x.id === port.outcomeId && x.label !== null) ?? null;
			// Its own target (an answer's unset target is Next, as the editor saves it: toOf in serverFlow, not the
			// engine's fall back to the Any link); the Other port and a step with no answers take the step's own route.
			let then = own(outcome ? outcome.then : step && !isGate(step) ? step.then : undefined);
			if (then === undefined && (!step || isParallel(row))) then = own(row.then);
			if (then === 'end') {
				link(node, port, [END]);
				continue;
			}
			if (then === undefined && port.fail) {
				link(node, port, [FAIL]);
				continue;
			}
			let want = then === undefined ? [] : thenTargets(then);
			if (then === undefined) {
				// A Repeat's last step goes back to its first unless the answer is the until one.
				const last = step && row.repeat && row.steps[row.steps.length - 1].id === step.id;
				want = last && outcome?.id !== row.repeat!.untilOutcomeId ? [row.steps[0].id] : nextEntries(flow, step && !isParallel(row) ? step.id : row.id);
			}
			const { ids, dropped } = filter(want);
			if (ids.length > 0) link(node, port, ids);
			else if (!dropped) {
				// A target that has gone falls back to Next, then End.
				const next = then === undefined ? [] : filter(nextEntries(flow, step && !isParallel(row) ? step.id : row.id)).ids;
				link(node, port, next.length > 0 ? next : [END]);
			}
		}
	}

	const nodes = [start, ...owners.map((x) => x.node)];
	const steps = nodes.slice(1);
	// Back edges: into a node on the DFS stack from Start, then from any node it did not reach.
	const out = new Map<string, GraphEdge[]>();
	for (const e of edges) out.set(e.from, [...(out.get(e.from) ?? []), e]);
	const state = new Map<string, 1 | 2>();
	const dfs = (id: string) => {
		state.set(id, 1);
		for (const e of out.get(id) ?? []) {
			if (state.get(e.to) === 1) e.back = true;
			else if (!state.has(e.to)) dfs(e.to);
		}
		state.set(id, 2);
	};
	for (const n of nodes) if (!state.has(n.id)) dfs(n.id);
	// Ranks: longest path from Start ignoring back edges (a step nothing reaches sits at 1).
	const rank = new Map<string, number>(nodes.map((n) => [n.id, n === start ? 0 : 1]));
	const ofSteps = new Set(steps.map((n) => n.id));
	for (let changed = true; changed;) {
		changed = false;
		for (const e of edges) {
			if (e.back || !ofSteps.has(e.to) || rank.get(e.to)! > rank.get(e.from)!) continue;
			rank.set(e.to, rank.get(e.from)! + 1);
			changed = true;
		}
	}
	const last = Math.max(0, ...steps.map((n) => rank.get(n.id)!)) + 1;
	for (const t of [ends.end, ends.fail]) if (t) (nodes.push(t), rank.set(t.id, last));
	const ranks: string[][] = [];
	for (const n of nodes) {
		n.rank = rank.get(n.id)!;
		(ranks[n.rank] ||= []).push(n.id);
	}
	return { scope, nodes, edges, ranks: ranks.map((r) => r ?? []) };
}

/** IMM-3581: the minimal graph of a flow: the top-level scope, each for-each node holding its body's scope as `inner`. */
export function graphModel(flow: Flow, options: GraphOptions = {}): GraphScope {
	return build(flow, flow.rows, null, options);
}

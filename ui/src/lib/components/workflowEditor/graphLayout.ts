import { CARD, type GraphEdge, type GraphNode, type GraphScope, type NodeKind } from './graphModel';
import { arrowHead, orthoPath, type Pt } from './orthoPath';

/**
 * IMM-3582: placement and orthogonal line routing for the minimal graph (IMM-3552), side by side (the responsive
 * stagger is fitLayout, IMM-3583). Pure, no DOM: a scope model (graphModel.ts) in, boxes, frames and line paths out, in one
 * coordinate space (a for-each's inner scope is laid out recursively and sits inside its frame).
 *
 * x: Start over its steps; each later node under the mean x of the ports feeding it (the previous rank's when it has
 * any), pushed apart to keep GAP_X between cards. A port that feeds its own step in the next rank is as wide as that
 * step, so its line drops straight. y: GAP_Y between ranks plus a lane (LANE) per extra line in the gap. Lines into one
 * target share a lane (a bus), a gap's lanes are ordered by target x. A line skipping ranks runs down the nearer side
 * channel; a back edge goes up the side its port is on (`loop`); a line to Fail is `fail`.
 */

export const GAP_X = 16;
export const GAP_Y = 24;
export const LANE = 7;
/** A for-each frame: header height and padding. */
export const FRAME = { header: 24, pad: 12 } as const;
/** Distance of a side channel from the cards it passes, and between channels. */
const CHANNEL = 14;
const CHANNEL_STEP = 8;
const LANE_TOP = 8;
/** Space between a staggered row's two levels. */
const STAGGER_DY = 8;

export interface LayoutPort {
	key: string;
	x: number;
	label: string;
	fail: boolean;
	/** Staggered: the answer name sits on the upper of two lines (IMM-3583). */
	hi?: boolean;
}

export interface LayoutBox {
	id: string;
	kind: NodeKind;
	x: number;
	y: number;
	w: number;
	h: number;
	/** Ports sit on the bottom edge (y + h). */
	ports: LayoutPort[];
	/** The model node, for the renderer (title, kind glyph, colour). */
	node: GraphNode;
}

export interface LayoutFrame {
	/** The for-each node's id. Its box has the same x, y, w, h. */
	id: string;
	x: number;
	y: number;
	w: number;
	h: number;
	/** Height of the header band. */
	header: number;
}

export interface LayoutLine {
	key: string;
	from: string;
	to: string;
	/** Rounded orthogonal path; ends at the top edge of the target. */
	d: string;
	/** Arrow head at the target. */
	head: string;
	/** The corner points before rounding. */
	pts: Pt[];
	/** A back edge (Repeat or loop): accent colour. */
	loop: boolean;
	/** To Fail, or from a Failed port: red dashes. */
	fail: boolean;
}

export interface GraphLayout {
	width: number;
	height: number;
	boxes: LayoutBox[];
	frames: LayoutFrame[];
	lines: LayoutLine[];
}

type Kind = 'fwd' | 'skip' | 'back';

interface Item {
	node: GraphNode;
	rank: number;
	x: number;
	y: number;
	w: number;
	h: number;
	/** Port widths, and the x of each port's centre relative to the item. */
	pw: number[];
	px: number[];
	inner?: GraphLayout;
	/** Stagger level (IMM-3583): 1 sits below the row's level-0 cards. */
	lvl?: number;
	/** Staggered port centres, relative to the item. */
	pc?: number[];
	lab2?: boolean;
}

/** IMM-3583: which fan-outs to put on two levels, and where the candidates are collected. */
interface StaggerOpts {
	split?: Set<string>;
	/** Filled by layoutScope: each step that fans out to 4 or more distinct steps in the next rank, with its side by side width. */
	cands?: { id: string; w: number }[];
}

interface Route {
	edge: GraphEdge;
	from: Item;
	to: Item;
	pi: number;
	kind: Kind;
	x1: number;
	x2: number;
	/** Lane keys in the gap below the from rank and above the target. */
	k1?: string;
	k2?: string;
	l1: number;
	l2: number;
	cx: number;
	pts: Pt[];
}

const clone = (b: LayoutBox, dx: number, dy: number): LayoutBox => ({ ...b, x: b.x + dx, y: b.y + dy, ports: b.ports.map((p) => ({ ...p, x: p.x + dx })) });

function shifted(l: GraphLayout, dx: number, dy: number): Pick<GraphLayout, 'boxes' | 'frames' | 'lines'> {
	const pt = (p: Pt) => ({ x: p.x + dx, y: p.y + dy });
	return {
		boxes: l.boxes.map((b) => clone(b, dx, dy)),
		frames: l.frames.map((f) => ({ ...f, x: f.x + dx, y: f.y + dy })),
		lines: l.lines.map((ln) => {
			const pts = ln.pts.map(pt);
			return { ...ln, pts, d: orthoPath(pts), head: arrowHead(pts[pts.length - 1], 'down') };
		})
	};
}

const mean = (xs: number[]) => xs.reduce((a, b) => a + b, 0) / xs.length;

function layoutScope(scope: GraphScope, opts: StaggerOpts): GraphLayout {
	const items = new Map<string, Item>();
	for (const node of scope.nodes) {
		const inner = node.inner ? layoutScope(node.inner, opts) : undefined;
		const pw = node.ports.map((p) => p.width);
		const item: Item = { node, rank: node.rank, x: 0, y: 0, w: node.w, h: node.h, pw, px: [], inner };
		if (inner) {
			item.w = Math.max(node.w, inner.width + FRAME.pad * 2);
			item.h = node.folded ? FRAME.header : FRAME.header + FRAME.pad * 2 + inner.height;
			item.pw = [item.w];
		}
		items.set(node.id, item);
	}
	const list = [...items.values()];
	const edges = scope.edges.filter((e) => items.has(e.from) && items.has(e.to));
	const portIndex = (it: Item, key: string) => Math.max(0, it.node.ports.findIndex((p) => p.key === key));

	// Straight drops: a port feeding its own step in the next rank is as wide as that step (plus the gap).
	for (const it of list) {
		if (it.pw.length < 2 || it.inner) continue;
		const own = edges.filter((e) => e.from === it.node.id && !e.back && items.get(e.to)!.rank === it.rank + 1 && items.get(e.to)!.node.kind !== 'fail');
		const straight = it.pw.map((_, i) => {
			const mine = edges.filter((e) => e.from === it.node.id && portIndex(it, e.port) === i);
			if (mine.length !== 1) return undefined;
			const e = own.find((x) => x === mine[0]);
			if (!e || own.filter((x) => x.to === e.to).length !== 1) return undefined;
			return items.get(e.to)!;
		});
		if (straight.filter(Boolean).length < 2) continue;
		straight.forEach((t, i) => t && (it.pw[i] = Math.max(it.pw[i], t.w + GAP_X)));
		it.w = Math.max(it.w, it.pw.reduce((a, b) => a + b, 0) + CARD.pad * 2);
	}
	// Stagger: a step fanning out to 4+ distinct steps in the next rank can put them on two levels, alternating, and
	// its answer names on two lines (5+ ports); its ports then sit only as far apart as the cards and names need.
	for (const it of list) {
		if (it.inner || it.pw.length < 4) continue;
		const tgt = it.node.ports.map((_, i) => {
			const mine = edges.filter((e) => e.from === it.node.id && portIndex(it, e.port) === i);
			if (mine.length !== 1 || mine[0].back) return undefined;
			const t = items.get(mine[0].to)!;
			if (t.rank !== it.rank + 1 || t.node.kind === 'fail') return undefined;
			return edges.filter((e) => e.from === it.node.id && e.to === t.node.id).length === 1 ? t : undefined;
		});
		if (tgt.filter(Boolean).length < 4) continue;
		opts.cands?.push({ id: it.node.id, w: it.w });
		if (!opts.split?.has(it.node.id)) continue;
		let k = 0;
		tgt.forEach((t) => t && (t.lvl = k++ % 2));
		const lw = it.node.ports.map((p) => (p.label ? p.width - CARD.portPad : 0));
		const two = it.node.ports.length >= 5;
		const pc: number[] = [];
		it.node.ports.forEach((_, i) => {
			let x = CARD.pad + lw[i] / 2 + 3;
			for (let j = 0; j < i; j++) {
				let r = 0;
				const d = i - j;
				if (two) r = d === 1 ? 14 : d === 2 ? (lw[i] + lw[j]) / 2 + 6 : 0;
				else if (d === 1) r = (lw[i] + lw[j]) / 2 + 6;
				const a = tgt[j];
				const b = tgt[i];
				if (a && b) r = Math.max(r, a.lvl === b.lvl ? (a.w + b.w) / 2 + GAP_X : Math.max(a.w, b.w) / 2 + 6);
				else if (a || b) r = Math.max(r, (a || b)!.w / 2 + 14);
				x = Math.max(x, pc[j] + r);
			}
			pc.push(x);
		});
		const right = pc[pc.length - 1] + lw[lw.length - 1] / 2 + 3 + CARD.pad;
		it.w = Math.max(it.node.w, right);
		const sh = (it.w - right) / 2;
		it.pc = pc.map((x) => x + sh);
		it.lab2 = two;
		if (two) it.h += 14;
	}
	for (const it of list) {
		if (it.pc) {
			it.px = it.pc;
			continue;
		}
		let x = (it.w - it.pw.reduce((a, b) => a + b, 0)) / 2;
		it.px = it.pw.map((w) => ((x += w), x - w / 2));
	}
	const portX = (it: Item, pi: number) => it.x + (it.px[pi] ?? it.w / 2);

	// x. Ranks left to right; rank 0 (Start) last, over its targets.
	const ranks = scope.ranks.map((r) => r.map((id) => items.get(id)!).filter(Boolean));
	for (let r = 1; r < ranks.length; r++) {
		const row = ranks[r];
		const want = new Map<Item, number>();
		for (const it of row) {
			const feeds = edges.filter((e) => e.to === it.node.id && !e.back && items.get(e.from)!.rank < r);
			const near = feeds.filter((e) => items.get(e.from)!.rank === r - 1);
			const use = near.length > 0 ? near : feeds;
			want.set(it, r === 1 || use.length === 0 ? 0 : mean(use.map((e) => portX(items.get(e.from)!, portIndex(items.get(e.from)!, e.port)))));
		}
		if (r > 1) row.sort((a, b) => want.get(a)! - want.get(b)!);
		let x = r === 1 ? 0 : -Infinity;
		// Staggered cards only keep clear of their own level; the level-0 and level-1 ports are spaced to clear each other.
		const lastOf: Record<string, number> = {};
		for (const it of row) {
			const L = it.lvl === undefined ? 'n' : String(it.lvl);
			it.x = r === 1 ? x : Math.max(want.get(it)! - it.w / 2, lastOf[L] ?? -Infinity, L === 'n' ? x : -Infinity);
			lastOf[L] = it.x + it.w + GAP_X;
			x = Math.max(x, it.x + it.w + GAP_X);
		}
		if (r > 1 && row.length > 0) {
			const shift = mean(row.map((it) => want.get(it)! - (it.x + it.w / 2)));
			for (const it of row) it.x += shift;
		}
		// Start sits over rank 1.
		if (r === 1) {
			for (const it of ranks[0] ?? []) it.x = mean(row.map((o) => o.x + o.w / 2)) - it.w / 2;
		}
	}
	if (ranks.length === 1) for (const it of ranks[0]) it.x = 0;

	// Routes.
	const routes: Route[] = edges.map((edge) => {
		const from = items.get(edge.from)!;
		const to = items.get(edge.to)!;
		const pi = portIndex(from, edge.port);
		const kind: Kind = edge.back || to.rank <= from.rank ? 'back' : to.rank - from.rank > 1 ? 'skip' : 'fwd';
		const x1 = portX(from, pi);
		const x2 = to.x + to.w / 2;
		return { edge, from, to, pi, kind, x1, x2, l1: -1, l2: -1, cx: 0, pts: [] };
	});

	// Lanes per gap (the gap below rank g): a bus per target, own lanes for skips and loops.
	const gaps: string[][] = ranks.map(() => []);
	const addLane = (g: number, key: string) => gaps[g] && !gaps[g].includes(key) && gaps[g].push(key);
	const sortX = new Map<string, number>();
	for (const r of routes) {
		const bus = `t${r.to.node.id}`;
		sortX.set(bus, r.x2);
		const rf = r.from.rank;
		const rt = r.to.rank;
		if (r.kind === 'fwd') {
			if (Math.abs(r.x1 - r.x2) < 1) continue;
			r.k1 = bus;
			addLane(rf, bus);
		} else {
			r.k1 = `o${r.edge.key}`;
			sortX.set(r.k1, r.x2);
			r.k2 = bus;
			addLane(rf, r.k1);
			addLane(rt - 1, bus);
		}
	}
	gaps.forEach((l) => l.sort((a, b) => (sortX.get(a) ?? 0) - (sortX.get(b) ?? 0)));
	for (const r of routes) {
		if (r.k1) r.l1 = gaps[r.from.rank].indexOf(r.k1);
		if (r.k2) r.l2 = gaps[r.to.rank - 1].indexOf(r.k2);
	}

	// y: rows centred on their tallest card, GAP_Y plus the lanes between.
	let y = 0;
	const gapTop: number[] = [];
	ranks.forEach((row, r) => {
		const up = row.filter((it) => it.lvl !== 1);
		const dn = row.filter((it) => it.lvl === 1);
		const hu = Math.max(0, ...up.map((it) => it.h));
		const h = dn.length ? hu + STAGGER_DY + Math.max(...dn.map((it) => it.h)) : hu;
		for (const it of up) it.y = y + (hu - it.h) / 2;
		for (const it of dn) it.y = y + hu + STAGGER_DY;
		y += h;
		gapTop[r] = y;
		y += GAP_Y + Math.max(0, gaps[r].length - 1) * LANE;
	});
	const height = (gapTop[ranks.length - 1] ?? 0);
	const laneY = (g: number, i: number) => gapTop[g] + LANE_TOP + i * LANE;

	// Side channels for skips and loops: outside the cards of the ranks they pass.
	let minX = Math.min(0, ...list.map((it) => it.x));
	let maxX = Math.max(0, ...list.map((it) => it.x + it.w));
	const taken: { side: 'L' | 'R'; lo: number; hi: number; cx: number }[] = [];
	for (const r of routes.filter((q) => q.kind !== 'fwd')) {
		const lo = r.kind === 'skip' ? r.from.rank + 1 : r.to.rank;
		const hi = r.kind === 'skip' ? r.to.rank - 1 : r.from.rank;
		const span = list.filter((it) => it.rank >= lo && it.rank <= hi);
		const left = Math.min(...span.map((it) => it.x));
		const right = Math.max(...span.map((it) => it.x + it.w));
		const side = r.kind === 'back' ? (r.x1 < r.from.x + r.from.w / 2 ? 'L' : 'R') : r.x1 - left < right - r.x1 ? 'L' : 'R';
		let cx = side === 'L' ? left - CHANNEL : right + CHANNEL;
		const dir = side === 'L' ? -1 : 1;
		while (taken.some((t) => t.side === side && t.lo <= hi && lo <= t.hi && Math.abs(t.cx - cx) < CHANNEL_STEP)) cx += dir * CHANNEL_STEP;
		taken.push({ side, lo, hi, cx });
		r.cx = cx;
		minX = Math.min(minX, cx - 3);
		maxX = Math.max(maxX, cx + 3);
	}

	// Points.
	for (const r of routes) {
		const fy = r.from.y + r.from.h;
		const ty = r.to.y;
		const rf = r.from.rank;
		const rt = r.to.rank;
		if (r.kind === 'fwd') {
			r.pts = r.l1 < 0 ? [{ x: r.x1, y: fy }, { x: r.x1, y: ty }] : [{ x: r.x1, y: fy }, { x: r.x1, y: laneY(rf, r.l1) }, { x: r.x2, y: laneY(rf, r.l1) }, { x: r.x2, y: ty }];
		} else {
			const a = laneY(rf, r.l1);
			const b = laneY(rt - 1, r.l2);
			r.pts = [{ x: r.x1, y: fy }, { x: r.x1, y: a }, { x: r.cx, y: a }, { x: r.cx, y: b }, { x: r.x2, y: b }, { x: r.x2, y: ty }];
		}
	}

	// Assemble in local coordinates, left edge at 0.
	const boxes: LayoutBox[] = [];
	const frames: LayoutFrame[] = [];
	const lines: LayoutLine[] = [];
	const dx = -minX;
	for (const it of list) {
		const x = it.x + dx;
		boxes.push({
			id: it.node.id,
			kind: it.node.kind,
			x,
			y: it.y,
			w: it.w,
			h: it.h,
			ports: it.node.ports.map((p, i) => ({ key: p.key, x: x + it.px[i], label: p.label, fail: p.fail, ...(it.lab2 && i % 2 === 0 ? { hi: true } : {}) })),
			node: it.node
		});
		if (it.inner) {
			frames.push({ id: it.node.id, x, y: it.y, w: it.w, h: it.h, header: FRAME.header });
			const s = shifted(it.inner, x + (it.w - it.inner.width) / 2, it.y + FRAME.header + FRAME.pad);
			boxes.push(...s.boxes);
			frames.push(...s.frames);
			lines.push(...s.lines);
		}
	}
	for (const r of routes) {
		const pts = r.pts.map((p) => ({ x: p.x + dx, y: p.y }));
		lines.push({
			key: r.edge.key,
			from: r.edge.from,
			to: r.edge.to,
			d: orthoPath(pts),
			head: arrowHead(pts[pts.length - 1], 'down'),
			pts,
			loop: r.edge.back,
			fail: r.edge.fail
		});
	}
	return { width: maxX - minX, height, boxes, frames, lines };
}

/** IMM-3582: positions, frames and line paths of a graph scope, with every for-each's inner scope laid out inside its frame. */
export function layoutGraph(scope: GraphScope): GraphLayout {
	return layoutScope(scope, {});
}

/**
 * IMM-3583: the layout for a pane `paneWidth` px wide. Side by side first; while it is wider than the pane, the widest
 * remaining fan-out (a step whose 4+ ports each feed a distinct step in the next rank) is split onto two levels, then
 * the next, until it fits or none is left. `split` lists the stepped steps' ids. Pure; the renderer calls it on resize.
 */
export function fitLayout(model: GraphScope, paneWidth: number): GraphLayout & { split: string[] } {
	const cands: { id: string; w: number }[] = [];
	let layout = layoutScope(model, { cands });
	const order = cands.map((c, i) => ({ ...c, i })).sort((a, b) => b.w - a.w || a.i - b.i);
	const split = new Set<string>();
	for (const c of order) {
		if (layout.width <= paneWidth) break;
		split.add(c.id);
		layout = layoutScope(model, { split });
	}
	return { ...layout, split: [...split] };
}

const EPS = 0.01;
const inside = (a: { x: number; y: number; w: number; h: number }, b: { x: number; y: number; w: number; h: number }) => a.x >= b.x - EPS && a.y >= b.y - EPS && a.x + a.w <= b.x + b.w + EPS && a.y + a.h <= b.y + b.h + EPS;

/** Test helper: pairs of cards that overlap. A for-each frame may hold its own cards; it must not overlap any other. */
export function overlaps(layout: GraphLayout): [string, string][] {
	const out: [string, string][] = [];
	const bs = layout.boxes;
	for (let i = 0; i < bs.length; i++) {
		for (let j = i + 1; j < bs.length; j++) {
			const a = bs[i];
			const b = bs[j];
			const hit = a.x < b.x + b.w - EPS && b.x < a.x + a.w - EPS && a.y < b.y + b.h - EPS && b.y < a.y + a.h - EPS;
			if (!hit) continue;
			if ((a.kind === 'foreach' && inside(b, a)) || (b.kind === 'foreach' && inside(a, b))) continue;
			out.push([a.id, b.id]);
		}
	}
	return out;
}

/** Test helper: [line key, box id] for each line segment that runs through a card other than the line's ends (a for-each frame counts when neither end is inside it). */
export function crossings(layout: GraphLayout): [string, string][] {
	const out: [string, string][] = [];
	const byId = new Map(layout.boxes.map((b) => [b.id, b]));
	for (const ln of layout.lines) {
		const ends = [byId.get(ln.from), byId.get(ln.to)];
		for (const b of layout.boxes) {
			if (b.id === ln.from || b.id === ln.to) continue;
			if (b.kind === 'foreach' && ends.some((e) => e && inside(e, b))) continue;
			for (let i = 1; i < ln.pts.length; i++) {
				const p = ln.pts[i - 1];
				const q = ln.pts[i];
				const x0 = Math.min(p.x, q.x);
				const x1 = Math.max(p.x, q.x);
				const y0 = Math.min(p.y, q.y);
				const y1 = Math.max(p.y, q.y);
				if (x1 > b.x + EPS && x0 < b.x + b.w - EPS && y1 > b.y + EPS && y0 < b.y + b.h - EPS) {
					out.push([ln.key, b.id]);
					break;
				}
			}
		}
	}
	return out;
}

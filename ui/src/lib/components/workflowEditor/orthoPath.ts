/** IMM-3579: rounded orthogonal SVG paths and arrow heads for the minimal workflow graph (IMM-3552). Pure, no DOM. */

export interface Pt {
	x: number;
	y: number;
}

/** Rounds to one decimal and drops the trailing `.0` (and `-0`). */
const fmt = (n: number): string => String(Math.round(n * 10) / 10 + 0);

const same = (a: Pt, b: Pt): boolean => a.x === b.x && a.y === b.y;

/** True when `b` lies on the straight line from `a` to `c` (points are axis-aligned). */
const collinear = (a: Pt, b: Pt, c: Pt): boolean => (a.x === b.x && b.x === c.x) || (a.y === b.y && b.y === c.y);

/** Drops consecutive duplicate points and middle points collinear with their neighbours. */
function clean(points: Pt[]): Pt[] {
	const out: Pt[] = [];
	for (const p of points) {
		if (out.length && same(out[out.length - 1], p)) continue;
		while (out.length >= 2 && collinear(out[out.length - 2], out[out.length - 1], p)) out.pop();
		if (out.length && same(out[out.length - 1], p)) continue;
		out.push(p);
	}
	return out;
}

/**
 * An SVG path through the points, with each interior corner rounded by
 * `r = min(radius, half the shorter adjoining segment)`. Returns '' under two points.
 */
export function orthoPath(points: Pt[], radius = 6): string {
	const pts = clean(points);
	if (pts.length < 2) return '';
	let d = `M${fmt(pts[0].x)} ${fmt(pts[0].y)}`;
	for (let i = 1; i < pts.length - 1; i++) {
		const p = pts[i - 1];
		const c = pts[i];
		const n = pts[i + 1];
		const inLen = Math.abs(c.x - p.x) + Math.abs(c.y - p.y);
		const outLen = Math.abs(n.x - c.x) + Math.abs(n.y - c.y);
		const r = Math.min(radius, inLen / 2, outLen / 2);
		const bx = c.x + Math.sign(p.x - c.x) * r;
		const by = c.y + Math.sign(p.y - c.y) * r;
		const ax = c.x + Math.sign(n.x - c.x) * r;
		const ay = c.y + Math.sign(n.y - c.y) * r;
		d += `L${fmt(bx)} ${fmt(by)}Q${fmt(c.x)} ${fmt(c.y)} ${fmt(ax)} ${fmt(ay)}`;
	}
	const last = pts[pts.length - 1];
	return d + `L${fmt(last.x)} ${fmt(last.y)}`;
}

/** A closed triangle whose point sits at `tip` and which points in `dir`. Base is `size` behind the tip, `size` wide. */
export function arrowHead(tip: Pt, dir: 'down' | 'up' | 'left' | 'right', size = 4): string {
	const h = size / 2;
	// Step from the tip back to the base centre, and across the base.
	const back: Pt = { down: { x: 0, y: -size }, up: { x: 0, y: size }, left: { x: size, y: 0 }, right: { x: -size, y: 0 } }[dir];
	const across: Pt = dir === 'down' || dir === 'up' ? { x: h, y: 0 } : { x: 0, y: h };
	const a = { x: tip.x + back.x - across.x, y: tip.y + back.y - across.y };
	const b = { x: tip.x + back.x + across.x, y: tip.y + back.y + across.y };
	return `M${fmt(a.x)} ${fmt(a.y)}L${fmt(tip.x)} ${fmt(tip.y)}L${fmt(b.x)} ${fmt(b.y)}Z`;
}

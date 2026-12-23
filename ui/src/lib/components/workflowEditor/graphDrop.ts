import { allRows, bodyOf, moveProblem, rowsIn, scopeOfRow, type DropTarget, type Flow, type Row, type Scope } from './flow';
import { bandAt, type Band } from './sections';
import { clampLabelBottom, type Box, type Snapshot } from './dropZones';
import type { GraphLayout } from './graphLayout';

/**
 * IMM-3590: drag-to-reorder on the minimal graph. The drop targets are the row list's (dropZones.ts targetAt, moveStep,
 * moveRow), so a drop means what it does there; this file only turns the graph's layout into the snapshot targetAt reads,
 * and a target into the line or bar that shows it. Pure, in the layout's coordinates.
 */

/** The height a section's label takes in the gap above its first row, and where a drop counts as below it. */
export const LABEL_H = 18;
const LABEL_MID = 10;

/** A flow row with where it is drawn: the union of its cards' boxes, or a for-each's frame. */
export interface RowSpan {
	row: Row;
	scope: Scope;
	/** How many for-each bodies hold it (0 at the top level). */
	depth: number;
	box: Box;
}

const boxOf = (x: number, y: number, w: number, h: number): Box => ({ left: x, top: y, right: x + w, bottom: y + h });

/** Every row of the flow in document order (a for-each before its body's rows) that the layout drew. */
export function rowSpans(flow: Flow, layout: GraphLayout): RowSpan[] {
	const cards = new Map(layout.boxes.filter((b) => b.kind === 'step').map((b) => [b.id, boxOf(b.x, b.y, b.w, b.h)]));
	const frames = new Map(layout.frames.map((f) => [f.id, boxOf(f.x, f.y, f.w, f.h)]));
	const out: RowSpan[] = [];
	const walk = (rows: Row[], scope: Scope, depth: number) => {
		for (const row of rows) {
			let box: Box | undefined;
			if (row.forEach) box = frames.get(row.id);
			else
				for (const s of row.steps) {
					const b = cards.get(s.id);
					if (b) box = box ? { left: Math.min(box.left, b.left), top: Math.min(box.top, b.top), right: Math.max(box.right, b.right), bottom: Math.max(box.bottom, b.bottom) } : b;
				}
			if (box) out.push({ row, scope, depth, box });
			if (row.forEach) walk(bodyOf(row.forEach), row.id, depth + 1);
		}
	};
	walk(flow.rows, null, 0);
	return out;
}

/** A section's band on the graph: its top (its label sits in the gap above the first row) and bottom. */
export interface BandBox {
	band: Band;
	top: number;
	bottom: number;
}

/** The bands as drawn: each from the gap above its first row to the next one's, the last to the graph's end. */
export function bandBoxes(spans: RowSpan[], bands: Band[], height: number): BandBox[] {
	const top = spans.filter((s) => s.scope === null);
	const tops = bands.map((b) => {
		const at = top.find((s) => s.row.id === b.rowId);
		return at ? Math.max(0, at.box.top - LABEL_H - 2) : null;
	});
	const out: BandBox[] = [];
	bands.forEach((band, i) => {
		const start = tops[i];
		if (start === null) return;
		const next = tops.slice(i + 1).find((t): t is number => t !== null);
		out.push({ band, top: start, bottom: next ?? height });
	});
	return out;
}

/**
 * What targetAt reads for a drag that starts now (the row list's `snapshot`, from the layout instead of the DOM): every
 * card but the dragged one, the rows by vertical centre with their scope, a for-each's body boxes, and for a top-level row a
 * section starts at, the section and where its label ends. A dragged row (or the row holding only the dragged step) is no
 * target itself, but where it starts a section both sides of its label stay reachable.
 */
export function dropSnapshot(flow: Flow, layout: GraphLayout, bands: Band[], drag: { kind: 'step' | 'row'; id: string }): Snapshot {
	const spans = rowSpans(flow, layout);
	const ownRow = drag.kind === 'row' ? allRows(flow.rows).find((r) => r.id === drag.id) : undefined;
	const own = new Set(ownRow ? allRows([ownRow]).map((r) => r.id) : []);
	const outside = (s: RowSpan) => !own.has(s.row.id);
	const cards = layout.boxes
		.filter((b) => b.kind === 'step' && b.id !== drag.id)
		.filter((b) => !ownRow || !allRows([ownRow]).some((r) => r.steps.some((s) => s.id === b.id)))
		.map((b) => ({ stepId: b.id, box: boxOf(b.x, b.y, b.w, b.h) }));
	const top = spans.filter((s) => s.scope === null);
	const startOf = (s: RowSpan): Partial<Snapshot['rows'][number]> => {
		const at = s.scope === null ? bands.find((b) => b.rowId === s.row.id) : undefined;
		if (!at) return {};
		const i = top.indexOf(s);
		const prev = top[i - 1];
		const centre = (s.box.top + s.box.bottom) / 2;
		const above = at.index > 0 ? bandAt(bands, at.index - 1)?.section.key : undefined;
		const prevCentre = prev ? (prev.box.top + prev.box.bottom) / 2 : undefined;
		return { section: at.section.key, labelBottom: clampLabelBottom(s.box.top - LABEL_MID, s.box.top, centre, prevCentre), ...(above !== undefined ? { above } : {}) };
	};
	const rows: Snapshot['rows'] = [];
	spans.forEach((s, i) => {
		const centre = (s.box.top + s.box.bottom) / 2;
		const holdsOther = s.row.forEach !== undefined || s.row.steps.some((x) => x.id !== drag.id);
		if (outside(s) && holdsOther) rows.push({ rowId: s.row.id, centre, ...(s.scope !== null ? { scope: s.scope } : {}), ...startOf(s) });
		else if (s.scope === null) {
			const at = startOf(s);
			if (at.section === undefined) return;
			const inside = new Set(allRows([s.row]).map((r) => r.id));
			const next = spans.slice(i + 1).find((n) => n.scope === null && !inside.has(n.row.id));
			rows.push({ rowId: next?.row.id ?? null, centre, ...at });
		}
	});
	const bodies = spans
		.filter((s) => s.row.forEach && outside(s))
		.map((s) => ({ scope: s.row.id, box: s.box, depth: s.depth + 1 }));
	return { cards, rows, bodies, width: layout.width };
}

/** The bar or line that shows a target: a vertical bar beside a card, or a horizontal line between rows. */
export interface DropMark {
	x: number;
	y: number;
	w: number;
	h: number;
	/** The section a row drop lands in, when it names one. */
	section?: string;
}

const THICK = 2;

/** Where to draw a target: beside a card, or across the scope between the row before it and the row it goes before. */
export function dropMark(flow: Flow, layout: GraphLayout, target: DropTarget, dragged: { kind: 'step' | 'row'; id: string }): DropMark | null {
	if (target.kind === 'beside') {
		const c = layout.boxes.find((b) => b.id === target.stepId && b.kind === 'step');
		if (!c) return null;
		return { x: target.side === 'before' ? c.x - 4 : c.x + c.w + 2, y: c.y, w: THICK, h: c.h };
	}
	const scope = target.scope ?? null;
	const spans = rowSpans(flow, layout).filter((s) => s.scope === scope && s.row.id !== dragged.id && !(dragged.kind === 'step' && s.row.steps.length === 1 && s.row.steps[0].id === dragged.id));
	const frame = scope === null ? null : layout.frames.find((f) => f.id === scope);
	if (scope !== null && !frame) return null;
	const left = frame ? frame.x + 6 : 0;
	const width = frame ? frame.w - 12 : layout.width;
	const next = target.before === null ? undefined : spans.find((s) => s.row.id === target.before);
	if (target.before !== null && !next) return null;
	const at = next ? spans.indexOf(next) : spans.length;
	const prev = spans[at - 1];
	const mark = (y: number): DropMark => ({ x: left, y: y - THICK / 2, w: width, h: THICK, ...(target.section !== undefined ? { section: target.section } : {}) });
	if (next && prev) return mark((prev.box.bottom + next.box.top) / 2);
	if (next) return mark(next.box.top - 8);
	if (prev) return mark(prev.box.bottom + 8);
	return mark(frame ? frame.y + frame.header + 8 : 8);
}

/**
 * The keyboard way to move: one place up or down. A step in a group leaves it, above or below the group; a step or a
 * container on its own passes the row before or after it. Null at the ends. `row` moves the step's whole row.
 */
export function nudgeTarget(flow: Flow, id: string, kind: 'step' | 'row', dir: 'up' | 'down'): DropTarget | null {
	const rowId = kind === 'row' ? id : allRows(flow.rows).find((r) => r.steps.some((s) => s.id === id))?.id;
	if (rowId === undefined) return null;
	const scope = scopeOfRow(flow, rowId);
	if (scope === undefined) return null;
	const rows = rowsIn(flow.rows, scope);
	const at = rows?.findIndex((r) => r.id === rowId) ?? -1;
	if (!rows || at < 0) return null;
	const grouped = kind === 'step' && rows[at].steps.length > 1;
	const target = (before: string | null): DropTarget => ({ kind: 'row', before, ...(scope !== null ? { scope } : {}) });
	if (dir === 'up') return grouped ? target(rowId) : at > 0 ? target(rows[at - 1].id) : null;
	return grouped ? target(rows[at + 1]?.id ?? null) : at < rows.length - 1 ? target(rows[at + 2]?.id ?? null) : null;
}

/** The nudge, unless the flow refuses the move. */
export function nudgeProblem(flow: Flow, id: string, kind: 'step' | 'row', target: DropTarget): string | null {
	return moveProblem(flow, kind === 'row' ? { rowId: id } : { stepId: id }, target);
}

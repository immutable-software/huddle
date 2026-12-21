import { bodyOf, isGate, isWorkflowStep, modeOf, UNTITLED, type Flow, type Row, type StepNode } from './flow';
import { shownBands } from './sections';
import { stopLabel } from './stopAnswer';

/**
 * IMM-3257: the navigator's Outline: an index of the workflow's sections and, under each, its groups and its for-each
 * and Repeat containers, nested as in the graph. Plain single-step rows are left out: the index is of the structure.
 */

export type OutlineKind = 'section' | 'group' | 'foreach' | 'repeat' | 'workflow' | 'approval';

/**
 * IMM-3522: a called workflow's name by id: undefined while the list is not loaded, null for one that is not in it
 * (deleted, or not this organization's). Shown as `(none)` once known.
 */
export type CalleeName = (id: string) => string | null | undefined;

export interface OutlineItem {
	/** Unique in the outline: `section:<key>` or `row:<row id>`; the default section is `section:`. */
	id: string;
	kind: OutlineKind;
	label: string;
	/** Steps inside it, at any depth. */
	count: number;
	/** A section's palette name, drawn as the `--tone-<name>` token. */
	color?: string;
	/** The graph element it points at: a row's id, or a section's key. */
	rowId?: string;
	/** IMM-3522: a Workflow or approval step's id: the card it points at (a step inside a group has no row of its own). */
	stepId?: string;
	sectionKey?: string;
	children: OutlineItem[];
}

const SHOWN_STEPS = 2;

const title = (r: Row, i: number) => r.steps[i]?.title.trim() || UNTITLED;

/** "Plan, Build" for the first steps of a row, with an ellipsis when there are more. */
function firstSteps(steps: Row['steps']): string {
	const names = steps.slice(0, SHOWN_STEPS).map((s) => s.title.trim() || UNTITLED);
	return names.join(', ') + (steps.length > SHOWN_STEPS ? ', …' : '');
}

/** The steps a row holds, at any depth (a for-each's are in its body). */
export function stepCount(row: Row): number {
	return row.steps.length + (row.forEach ? bodyOf(row.forEach).reduce((n, r) => n + stepCount(r), 0) : 0);
}

/** The first step a row holds, in flow order, by title. */
function firstTitle(row: Row): string | null {
	if (row.steps.length > 0) return title(row, 0);
	for (const r of row.forEach ? bodyOf(row.forEach) : []) {
		const t = firstTitle(r);
		if (t) return t;
	}
	return null;
}

/** IMM-3522: a Workflow step is listed as "Run workflow: <callee>", an approval gate by its name. */
function stepItem(step: StepNode, rowId: string, calleeName: CalleeName): OutlineItem | null {
	const base = { id: `step:${step.id}`, rowId, stepId: step.id, count: 1, children: [] };
	if (isWorkflowStep(step)) {
		const name = step.callWorkflowId ? calleeName(step.callWorkflowId) : null;
		return { ...base, kind: 'workflow', label: `Run workflow: ${name === undefined ? '…' : name?.trim() || '(none)'}` };
	}
	if (isGate(step)) return { ...base, kind: 'approval', label: step.title.trim() || UNTITLED };
	return null;
}

const stepItems = (row: Row, calleeName: CalleeName): OutlineItem[] => row.steps.flatMap((s) => stepItem(s, row.id, calleeName) ?? []);

/** The outline items of a row; a plain step has none. Containers nest their body's items and their Workflow and approval steps. */
function itemsOfRow(row: Row, calleeName: CalleeName): OutlineItem[] {
	const base = { id: `row:${row.id}`, rowId: row.id, count: stepCount(row) };
	if (row.forEach) {
		const fe = row.forEach;
		// IMM-3522: a call-form for-each (no body) is named by its callee; one with a body by its first step.
		const callee = fe.workflowId ? calleeName(fe.workflowId) : null;
		const named = fe.workflowId ? (callee === undefined ? '…' : callee?.trim() || '(none)') : firstTitle(row) || fe.name.trim();
		// IMM-3525: one that stops early says on what.
		const stop = stopLabel(fe);
		const label = (named ? `For each: ${named}` : 'For each') + (stop ? `, ${stop}` : '');
		return [{ ...base, kind: 'foreach', label, children: itemsOf(bodyOf(fe), calleeName) }];
	}
	if (row.repeat) return [{ ...base, kind: 'repeat', label: `Repeat: ${firstSteps(row.steps)}`, children: stepItems(row, calleeName) }];
	if (row.steps.length >= 2) return [{ ...base, kind: 'group', label: `${modeOf(row) === 'parallel' ? 'Parallel' : 'Sequential'}: ${firstSteps(row.steps)}`, children: stepItems(row, calleeName) }];
	return stepItems(row, calleeName);
}

function itemsOf(rows: Row[], calleeName: CalleeName): OutlineItem[] {
	return rows.flatMap((r) => itemsOfRow(r, calleeName));
}

/**
 * The outline: with no sections, the containers at the top; with sections, a heading per section (the rows above the first
 * are the initial section, as in the graph), each holding its containers.
 */
export function outlineOf(flow: Flow, sections: { key: string; name: string; color: string; first: string }[], calleeName: CalleeName = () => undefined): OutlineItem[] {
	const bands = shownBands(flow, sections);
	if (bands.length === 0) return itemsOf(flow.rows, calleeName);
	const out: OutlineItem[] = [];
	const section = (rows: Row[], head: Pick<OutlineItem, 'id' | 'label' | 'rowId'> & Partial<OutlineItem>) =>
		out.push({ kind: 'section', count: rows.reduce((n, r) => n + stepCount(r), 0), children: itemsOf(rows, calleeName), ...head });
	bands.forEach((b, i) => {
		const end = bands[i + 1]?.index ?? flow.rows.length;
		section(flow.rows.slice(b.index, end), { id: `section:${b.section.key}`, label: b.section.name.trim() || 'Untitled section', color: b.section.color, sectionKey: b.section.key, rowId: b.rowId });
	});
	return out;
}

/** The items in tree order (a parent, then its children), as the scroll-spy and the keyboard walk them. */
export function flatten(items: OutlineItem[], open: (item: OutlineItem) => boolean = () => true): OutlineItem[] {
	const out: OutlineItem[] = [];
	const walk = (list: OutlineItem[]) => {
		for (const it of list) {
			out.push(it);
			if (open(it)) walk(it.children);
		}
	};
	walk(items);
	return out;
}

import { addTargetProblem, allRows, isParallel, rowsIn, scopeOfOwner, scopeOfRow, scopeOfStep, thenChoices, thenOfOutput, thenTargets, type Flow, type Scope, type Then } from './flow';

/**
 * IMM-3251: where an output dragged from its node (or picked by a tap, on a touch screen) may go. Pure: FlowGraph
 * finds what is under the pointer (a step's card, a for-each, a scope's End node) and asks here what that sets.
 *
 * A target is one of the output's choices (flow.ts thenChoices): any step or for-each of the step's scope (IMM-3567: a card
 * inside a group, a Repeat or a parallel group too), later ones as jumps and earlier ones (its own row's too) as loops
 * back, or the scope's End. Dropping on the step the output would go to anyway (its default next) resets it to Next.
 * Another scope is refused with a short reason. With `add` (Shift-drop, or "Add target" on touch) the target is added to
 * the output's own instead of replacing them: up to 10, and never with End.
 */
export type ConnectTarget = { step: string } | { row: string } | { end: Scope };

export type ConnectResult = { then: Then } | { problem: string };

export const PARALLEL_HINT = 'Not allowed: a parallel group’s steps start together.';
export const OTHER_SCOPE_HINT = 'Not allowed: another scope. An output stays in its own flow or body.';
export const END_ALONE_HINT = 'Not allowed: End stands alone. Drop on a step.';
export const NO_TARGET_HINT = 'Not allowed here.';

/** IMM-3251: the key FlowGraph marks a target with: a step's or a for-each's id, or `end:` and the scope's (top: empty). */
export const connectKey = (t: ConnectTarget): string => ('step' in t ? t.step : 'row' in t ? t.row : `end:${t.end ?? ''}`);

/**
 * IMM-3251: the keys of what a step's `next` enters: the next step of its sequential group, else the next row's entry
 * (its step, a group's or a Repeat's first step, every step of a parallel group, or a for-each). None after the last row:
 * End is set as End.
 */
export function nextKeys(flow: Flow, stepId: string): Set<string> {
	const scope = scopeOfOwner(flow, stepId);
	const rows = scope === undefined ? undefined : rowsIn(flow.rows, scope);
	if (!rows) return new Set();
	const at = rows.findIndex((r) => r.id === stepId || r.steps.some((s) => s.id === stepId));
	const row = rows[at];
	const i = row.steps.findIndex((s) => s.id === stepId);
	if (!row.forEach && !isParallel(row) && i < row.steps.length - 1) return new Set([row.steps[i + 1].id]);
	const next = rows[at + 1];
	if (!next) return new Set();
	if (next.forEach) return new Set([next.id]);
	if (isParallel(next)) return new Set(next.steps.map((s) => s.id));
	return next.steps.length > 0 ? new Set([next.steps[0].id]) : new Set();
}

/**
 * IMM-3251: what dropping a step's output on a target sets, or why it may not (see the doc above). `stepId` is the
 * output's owner (a step, or a for-each's or a parallel group's row); `add` the output being added to: its answer (null:
 * its Any).
 */
export function connectThen(flow: Flow, stepId: string, target: ConnectTarget, add?: { outcomeId: string | null }): ConnectResult {
	const scope = scopeOfOwner(flow, stepId);
	const choices = thenChoices(flow, stepId);
	if (scope === undefined || choices.length === 0) return { problem: NO_TARGET_HINT };
	if ('end' in target) {
		if (target.end !== scope) return { problem: OTHER_SCOPE_HINT };
		return add ? { problem: END_ALONE_HINT } : { then: 'end' };
	}
	// A group's or a Repeat's frame (not one of its cards) is the group: its first step, or a parallel group's steps.
	if ('row' in target) {
		const framed = allRows(flow.rows).find((r) => r.id === target.row);
		if (framed && !framed.forEach) {
			if (scopeOfRow(flow, framed.id) !== scope) return { problem: OTHER_SCOPE_HINT };
			if (isParallel(framed)) return !add && framed.steps.some((s) => nextKeys(flow, stepId).has(s.id)) ? { then: 'next' } : { problem: PARALLEL_HINT };
			return framed.steps.length > 0 ? connectThen(flow, stepId, { step: framed.steps[0].id }, add) : { problem: NO_TARGET_HINT };
		}
	}
	const id = 'step' in target ? target.step : target.row;
	const there = 'step' in target ? scopeOfStep(flow, id) : scopeOfRow(flow, id);
	if (there === undefined) return { problem: NO_TARGET_HINT };
	if (there !== scope) return { problem: OTHER_SCOPE_HINT };
	const row = allRows(flow.rows).find((r) => ('row' in target ? r.id === id : r.steps.some((s) => s.id === id)));
	if (!row) return { problem: NO_TARGET_HINT };
	if (add) {
		const problem = addTargetProblem(flow, stepId, add.outcomeId, id);
		if (problem) return { problem };
		const ids = [...thenTargets(thenOfOutput(flow, stepId, add.outcomeId)), id];
		return { then: ids.length === 1 ? { step: id } : { steps: ids } };
	}
	// What the output goes to anyway is Next, except a member of a parallel group: that is one branch of it, not the group.
	if (nextKeys(flow, stepId).has(id) && !isParallel(row)) return { then: 'next' };
	const choice = choices.find((c) => thenTargets(c.then)[0] === id);
	return choice ? { then: choice.then } : { problem: NO_TARGET_HINT };
}

/** IMM-3251: a target in words, for the announcement after a reconnect: "goes to Ship", "ends the run". */
export function goesTo(flow: Flow, stepId: string, then: Then): string {
	if (then === 'next') return 'goes to the next step';
	if (then === 'end') return scopeOfOwner(flow, stepId) === null ? 'ends the run' : 'finishes the item';
	const choices = thenChoices(flow, stepId);
	const names = thenTargets(then).map((id) => choices.find((c) => thenTargets(c.then)[0] === id)?.name ?? '');
	return typeof then === 'object' && 'loop' in then ? `goes back to ${names[0]}` : `goes to ${names.join(', ')}`;
}

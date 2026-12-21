import { bodyOf, type ForEach } from './flow';

/**
 * IMM-3525: a for-each's stop answer. When an item ends on it (compared ignoring case, as the server does) no further
 * item starts and the for-each finishes normally. An item's final answer is its last finished step's answer, so the
 * choices are the named outcomes of the steps directly in the body (a nested for-each's body ends inside its own
 * item), or in the call form the answers the called workflow's steps declare.
 */

/** The labels, each once ignoring case, in order, blanks and Any left out (Any is never a stop answer). */
export function uniqueAnswers(labels: (string | null | undefined)[]): string[] {
	const seen = new Set<string>();
	const out: string[] = [];
	for (const raw of labels) {
		const l = raw?.trim() ?? '';
		const key = l.toLowerCase();
		if (!l || key === 'any' || seen.has(key)) continue;
		seen.add(key);
		out.push(l);
	}
	return out;
}

/** The named outcomes of the steps directly in a for-each's body. */
export function bodyAnswers(fe: ForEach): string[] {
	return uniqueAnswers(bodyOf(fe).flatMap((r) => r.steps.flatMap((s) => s.outcomes.map((o) => o.label))));
}

/** The answers a called workflow's top-level steps declare, from its steps as the API lists them. */
export function calleeAnswers(steps: { parent_step_id?: string | null; answers?: { label: string }[] | null }[]): string[] {
	return uniqueAnswers(steps.filter((s) => !s.parent_step_id).flatMap((s) => (s.answers ?? []).map((a) => a.label)));
}

/** The picker's choices: the known answers, and the current one when it is not among them, so it is never lost. */
export function stopChoices(known: string[], current: string | undefined): string[] {
	const cur = current?.trim() ?? '';
	if (!cur || known.some((k) => k.toLowerCase() === cur.toLowerCase())) return known;
	return [...known, cur];
}

/** "stops on Done", or '' without a stop answer. */
export function stopLabel(fe: ForEach): string {
	const a = fe.stopAnswer?.trim();
	return a ? `stops on ${a}` : '';
}

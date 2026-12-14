import type { components } from '$lib/api/openapi';

/** The linked issue of a session as the pips read it (IMM-3371, IMM-3373): the key, a link when known, the state when known. */
export type PipIssue = { key: string; url?: string; state?: components['schemas']['SessionIssueState'] | null };

/** How long a done issue keeps its pip after `state.since` (the owner's decision on IMM-3362). */
export const DONE_PIP_MS = 5 * 60 * 1000;

/**
 * Whether the issue pip is hidden: a done issue 5 minutes after its `state.since`. It reads a clock that a timer moves to
 * the moment the pip expires, so the pip goes away with no new data. A done issue with no `since` cannot be timed and stays.
 */
export function doneExpiry(issue: () => PipIssue | null | undefined) {
	let now = $state(Date.now());
	const since = $derived.by(() => {
		const s = issue()?.state;
		return s?.stage === 'done' && s.since ? Date.parse(s.since) : NaN;
	});
	$effect(() => {
		if (!Number.isFinite(since)) return;
		now = Date.now();
		const left = since + DONE_PIP_MS - Date.now();
		if (left <= 0) return;
		const t = setTimeout(() => (now = Date.now()), left + 50);
		return () => clearTimeout(t);
	});
	return {
		get hidden() {
			return Number.isFinite(since) && now - since >= DONE_PIP_MS;
		}
	};
}

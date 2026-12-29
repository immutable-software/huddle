import { createApiClient, getSession, listSessionEventsBefore } from '$lib/api';
import { hasSession, keepSession } from './sessionCache';
import { HISTORY_STRETCH_CAP, HISTORY_WINDOW_SECONDS, newConv } from './sessionState';

/**
 * Prefetch (IMM-3681): a session row the pointer rests on, or a finger touches, loads into the session cache (IMM-3646)
 * before the click, so the open renders from that copy and reads only what is new. The load is the controller's first
 * open without the live feed: the row, then the newest stretch at the cursor `last_seq`, kept with keepSession. A
 * prefetch is best-effort: a failure keeps nothing, and the open reads again.
 *
 * Bounds: one prefetch at a time, none for a session the cache keeps or the open one, none for a mouse hover shorter
 * than HOVER_PREFETCH_MS, and an abort (the pointer left the row, or the row was opened) drops the answer so the open
 * read wins. Never starts a live stream.
 */

/** How long a mouse hover must rest on a row before it fetches; a pointer passing over reads nothing. */
export const HOVER_PREFETCH_MS = 150;

export type PrefetchTarget = { organization: string; projectID: string; id: string };

// The one prefetch in flight.
let current: { id: string; abort: AbortController } | null = null;
// The row the pointer rests on, waiting out HOVER_PREFETCH_MS.
let hoverTimer: ReturnType<typeof setTimeout> | null = null;

/**
 * Load a session into the cache. Does nothing when another prefetch is in flight, the session is the open one, or the
 * cache keeps it already. Resolves when the attempt ends; an aborted or failed attempt keeps nothing.
 */
export async function prefetchSession(t: PrefetchTarget, selectedID = ''): Promise<void> {
	if (current || t.id === selectedID || hasSession(t.id)) return;
	const abort = new AbortController();
	const mine = { id: t.id, abort };
	current = mine;
	const { signal } = abort;
	try {
		const client = createApiClient({ organization: t.organization });
		const d = await getSession(client, t.projectID, t.id, { signal });
		const c = newConv(d.session);
		c.messages = d.messages;
		c.view = d.view;
		const last = d.session.last_seq;
		// A server without last_seq has no newest stretch to read: the open pages the whole history, so nothing is kept.
		if (last === undefined) return;
		if (last > 0) {
			const page = await listSessionEventsBefore(client, t.projectID, t.id, last + 1, HISTORY_WINDOW_SECONDS, HISTORY_STRETCH_CAP, { signal });
			c.events.push(...page.events);
			c.hasOlder = page.has_older === true;
			c.windowStart = page.events[0]?.seq ?? 0;
		}
		c.afterSeq = last;
		c.historyLoaded = true;
		c.loaded = true;
		// An answer that lands after the row was left or opened is dropped: the open read owns that session now.
		if (signal.aborted || hasSession(t.id)) return;
		keepSession(t.projectID, c);
	} catch {
		// Best-effort: the open reads the session again.
	} finally {
		if (current === mine) current = null;
	}
}

/** The pointer rests on a row: fetch after HOVER_PREFETCH_MS, unless it leaves or another row takes its place first. */
export function hoverEnter(t: PrefetchTarget, selectedID = '') {
	clearHover();
	hoverTimer = setTimeout(() => {
		hoverTimer = null;
		void prefetchSession(t, selectedID);
	}, HOVER_PREFETCH_MS);
}

/** The pointer left a row: its pending fetch is not started, and one in flight is dropped. */
export function hoverLeave(id: string) {
	clearHover();
	cancelPrefetch(id);
}

/** Drop the prefetch of this session in flight (the row was opened: the open read wins). */
export function cancelPrefetch(id: string) {
	if (current?.id !== id) return;
	current.abort.abort();
	current = null;
}

function clearHover() {
	if (hoverTimer !== null) clearTimeout(hoverTimer);
	hoverTimer = null;
}

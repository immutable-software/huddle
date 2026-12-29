import { createApiClient, getSession, listSessionEventsBefore } from '$lib/api';
import { hasSession, isPinnedSession, keepPrefetched } from './sessionCache';
import { HISTORY_STRETCH_CAP, HISTORY_WINDOW_SECONDS, newConv } from './sessionState';

/**
 * Prefetch (IMM-3681): a session row the pointer rests on, or a finger touches, loads into the session cache (IMM-3646)
 * before the click, so the open renders from that copy and reads only what is new. The load is the controller's first
 * open without the live feed: the row, then the newest stretch at the cursor `last_seq`, kept with keepSession. A
 * prefetch is best-effort: a failure keeps nothing, and the open reads again.
 *
 * Prefetched copies sit in their own small pool (IMM-3691, sessionCache's PREFETCHED_SESSIONS): skimming the list can
 * never evict a session the person opened or pinned. Opening one promotes it to the main cache.
 *
 * Bounds: one prefetch at a time, none for a session the cache keeps, the open one or a pinned one, none for a mouse
 * hover shorter than HOVER_PREFETCH_MS, none for a touch that moves within TOUCH_MOVE_PX before TOUCH_PREFETCH_MS, and
 * an abort (the pointer left the row, the finger scrolled, or the row was opened) drops the answer so the open read
 * wins. Never starts a live stream.
 */

/** How long a mouse hover must rest on a row before it fetches; a pointer passing over reads nothing. */
export const HOVER_PREFETCH_MS = 150;
/** How long a finger must rest on a row, without moving, before it fetches (IMM-3691): a scroll starts with movement. */
export const TOUCH_PREFETCH_MS = 120;
/** How far a touch may move before it counts as a scroll and cancels its prefetch. */
export const TOUCH_MOVE_PX = 6;

export type PrefetchTarget = { organization: string; projectID: string; id: string };

// The one prefetch in flight.
let current: { id: string; abort: AbortController } | null = null;
// The row the pointer rests on, waiting out HOVER_PREFETCH_MS.
let hoverTimer: ReturnType<typeof setTimeout> | null = null;
// The touch on a row, waiting out TOUCH_PREFETCH_MS: where it began, and the timer that starts its prefetch.
let touchStarted: { id: string; x: number; y: number } | null = null;
let touchTimer: ReturnType<typeof setTimeout> | null = null;

/**
 * Load a session into the cache. Does nothing when another prefetch is in flight, the session is the open one, or the
 * cache keeps it already. Resolves when the attempt ends; an aborted or failed attempt keeps nothing.
 */
export async function prefetchSession(t: PrefetchTarget, selectedID = ''): Promise<void> {
	if (current || t.id === selectedID || hasSession(t.id) || isPinnedSession(t.id)) return;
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
		// A session pinned since the list was read is not held by the prefetch pool (IMM-3691).
		if (d.session.pinned === true) return;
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
		keepPrefetched(t.projectID, c);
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

/**
 * A finger came down on a row: fetch after TOUCH_PREFETCH_MS, unless it moves past TOUCH_MOVE_PX (a scroll), lifts
 * (a tap: the click opens the row), or another touch takes its place first.
 */
export function touchStart(t: PrefetchTarget, x: number, y: number, selectedID = '') {
	clearTouch();
	touchStarted = { id: t.id, x, y };
	touchTimer = setTimeout(() => {
		touchTimer = null;
		void prefetchSession(t, selectedID);
	}, TOUCH_PREFETCH_MS);
}

/** The finger moved: past TOUCH_MOVE_PX it is a scroll, so the pending prefetch and one in flight are dropped. */
export function touchMove(x: number, y: number) {
	if (!touchStarted) return;
	if (Math.hypot(x - touchStarted.x, y - touchStarted.y) <= TOUCH_MOVE_PX) return;
	const { id } = touchStarted;
	clearTouch();
	cancelPrefetch(id);
}

/** The finger lifted or the touch was cancelled: a pending prefetch is not started. One in flight is kept (a tap opens). */
export function touchEnd() {
	clearTouch();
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

function clearTouch() {
	if (touchTimer !== null) clearTimeout(touchTimer);
	touchTimer = null;
	touchStarted = null;
}

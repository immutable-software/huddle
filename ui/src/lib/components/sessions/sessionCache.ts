// Types only: the test setup clears this cache, and a runtime import here would load $lib/api before a test mocks it.
import type { Conv } from './sessionState';

/**
 * The browser's cache of recently opened sessions (IMM-3646), so a switch shows the copy it holds at once and reads
 * only what is new since (the row, then the events after its cursor) instead of the whole newest stretch again.
 *
 * One cache per tab, shared by every SessionController: the dashboard mounts a new controller per selection. A
 * controller takes a session out while it has it open (so two controllers never write one copy) and puts it back
 * when it closes it. Only a copy that read cleanly is kept: one the server said is gone, refused, or archived is
 * dropped. Cached sessions get no live feed of their own: each open stream is one connection, and a browser holds
 * few per host, so a cached copy is caught up from its cursor when it is opened again.
 */

/** The most recently opened sessions kept, besides the pinned ones. */
export const RECENT_SESSIONS = 8;
/** The most pinned sessions kept as well, so a long pin list cannot hold memory without bound. */
export const PINNED_SESSIONS = 20;
/**
 * The most events kept per session (LIVE_EVENTS_CAP, the bound an open session holds; a test pins them equal); the rest
 * are dropped oldest first, and scrolling up reads them again.
 */
export const CACHED_EVENTS_CAP = 1000;

type Entry = { projectID: string; conv: Conv };

// Insertion order is recency: the most recently kept is last.
const entries = new Map<string, Entry>();
// The sessions the caller pinned, as the sessions list reports them (the state stream does not carry `pinned`).
let pinnedIDs = new Set<string>();

function isPinned(e: Entry): boolean {
	return pinnedIDs.has(e.conv.id) || e.conv.session.pinned === true;
}

/** Drop the least recently kept until RECENT_SESSIONS unpinned and PINNED_SESSIONS pinned remain. */
function evict() {
	let recent = 0;
	let pins = 0;
	for (const e of entries.values()) {
		if (isPinned(e)) pins++;
		else recent++;
	}
	for (const [id, e] of entries) {
		if (recent <= RECENT_SESSIONS && pins <= PINNED_SESSIONS) return;
		if (isPinned(e)) {
			if (pins > PINNED_SESSIONS) {
				entries.delete(id);
				pins--;
			}
		} else if (recent > RECENT_SESSIONS) {
			entries.delete(id);
			recent--;
		}
	}
}

/** Whether a copy may be kept: read cleanly, not gone, not archived. */
export function keepable(c: Conv): boolean {
	return c.loaded && c.historyLoaded && !c.gone && c.error === null && c.session.archived !== true;
}

/**
 * Keep a session the reader is leaving; a copy that may not be kept is dropped instead. The events are cut to
 * CACHED_EVENTS_CAP (the bound held while open, without its slack); a cut moves the window as trimHeld does, and
 * forgets an up-the-thread scroll, which would point at what was cut.
 */
export function keepSession(projectID: string, c: Conv) {
	entries.delete(c.id);
	c.syncing = false;
	if (!keepable(c)) return;
	c.loadingOlder = false;
	c.olderError = null;
	c.eventCap = CACHED_EVENTS_CAP;
	const over = c.events.length - CACHED_EVENTS_CAP;
	if (over > 0) {
		c.events.splice(0, over);
		c.hasOlder = true;
		c.windowStart = Math.max(c.windowStart, c.events[0].seq);
		delete c.scrollTop;
	}
	entries.set(c.id, { projectID, conv: c });
	evict();
}

/** Take a kept session out to open it: the copy, or null when none is kept for that project. */
export function takeSession(projectID: string, id: string): Conv | null {
	const e = entries.get(id);
	if (!e || e.projectID !== projectID) return null;
	entries.delete(id);
	return e.conv;
}

/** Whether a copy of the session is kept (IMM-3681: a prefetch is not read for one). */
export function hasSession(id: string): boolean {
	return entries.has(id);
}

/** Forget a session: the server said it is gone, or refused it. */
export function dropSession(id: string) {
	entries.delete(id);
}

/** The caller's pinned sessions (from the sessions list), kept besides the recent ones. */
export function setPinnedSessions(ids: Iterable<string>) {
	pinnedIDs = new Set(ids);
	evict();
}

/** The ids kept, least recent first (tests and diagnostics). */
export function cachedSessionIDs(): string[] {
	return [...entries.keys()];
}

/** Forget everything (tests). */
export function clearSessionCache() {
	entries.clear();
	pinnedIDs = new Set();
}

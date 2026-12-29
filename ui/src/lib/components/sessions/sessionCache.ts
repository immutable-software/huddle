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
/**
 * The most prefetched sessions kept (IMM-3691): a separate, small pool. A prefetch fills only this pool, so skimming the
 * list can never evict a session the person opened or pinned from the main cache above.
 */
export const PREFETCHED_SESSIONS = 3;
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
// Prefetched copies (IMM-3691), kept apart from `entries` so a prefetch never evicts from it. Opening one takes it out
// of here, and closing it keeps it in `entries`: that is the promotion to the main cache.
const prefetched = new Map<string, Entry>();
// The sessions the caller pinned, as the sessions list reports them (the state stream does not carry `pinned`).
let pinnedIDs = new Set<string>();

function isPinned(e: Entry): boolean {
	return isPinnedConv(e.conv);
}

function isPinnedConv(c: Conv): boolean {
	return pinnedIDs.has(c.id) || c.session.pinned === true;
}

/** Whether the caller pinned this session (or the copy says so): a pinned session is not prefetched. */
export function isPinnedSession(id: string): boolean {
	return pinnedIDs.has(id);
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

/** Cut a copy to CACHED_EVENTS_CAP events, moving its window and forgetting a scroll into what was cut. */
function cutToCap(c: Conv) {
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
}

/**
 * Keep a session the reader is leaving; a copy that may not be kept is dropped instead. The events are cut to
 * CACHED_EVENTS_CAP (the bound held while open, without its slack); a cut moves the window as trimHeld does, and
 * forgets an up-the-thread scroll, which would point at what was cut.
 */
export function keepSession(projectID: string, c: Conv) {
	entries.delete(c.id);
	prefetched.delete(c.id);
	c.syncing = false;
	if (!keepable(c)) return;
	cutToCap(c);
	entries.set(c.id, { projectID, conv: c });
	evict();
}

/**
 * Keep a prefetched copy (IMM-3691) in the prefetch pool: at most PREFETCHED_SESSIONS, least recent dropped first. It
 * never touches the main cache, and a pinned session is never held here (see isPinnedSession). A copy the main cache
 * already holds is not added: that copy is the newer one.
 */
export function keepPrefetched(projectID: string, c: Conv) {
	prefetched.delete(c.id);
	c.syncing = false;
	if (!keepable(c) || entries.has(c.id) || isPinnedConv(c)) return;
	cutToCap(c);
	prefetched.set(c.id, { projectID, conv: c });
	evictPrefetched();
}

/** Drop the least recent unpinned prefetched copies until PREFETCHED_SESSIONS remain. Pinned copies are never dropped here. */
function evictPrefetched() {
	let unpinned = 0;
	for (const e of prefetched.values()) if (!isPinned(e)) unpinned++;
	for (const [id, e] of prefetched) {
		if (unpinned <= PREFETCHED_SESSIONS) return;
		if (isPinned(e)) continue;
		prefetched.delete(id);
		unpinned--;
	}
}

/**
 * Take a kept session out to open it: the copy, or null when none is kept for that project. A prefetched copy is
 * promoted: it leaves the prefetch pool here and returns to the main cache when the session closes.
 */
export function takeSession(projectID: string, id: string): Conv | null {
	const e = entries.get(id) ?? prefetched.get(id);
	if (!e || e.projectID !== projectID) return null;
	entries.delete(id);
	prefetched.delete(id);
	return e.conv;
}

/** Whether a copy of the session is kept, main or prefetched (IMM-3681: a prefetch is not read for one). */
export function hasSession(id: string): boolean {
	return entries.has(id) || prefetched.has(id);
}

/** Forget a session: the server said it is gone, or refused it. */
export function dropSession(id: string) {
	entries.delete(id);
	prefetched.delete(id);
}

/** The caller's pinned sessions (from the sessions list), kept besides the recent ones. */
export function setPinnedSessions(ids: Iterable<string>) {
	pinnedIDs = new Set(ids);
	evict();
	evictPrefetched();
}

/** The ids kept in the main cache, least recent first (tests and diagnostics). */
export function cachedSessionIDs(): string[] {
	return [...entries.keys()];
}

/** The ids in the prefetch pool, least recent first (tests and diagnostics). */
export function prefetchedSessionIDs(): string[] {
	return [...prefetched.keys()];
}

/** Forget everything (tests). */
export function clearSessionCache() {
	entries.clear();
	prefetched.clear();
	pinnedIDs = new Set();
}

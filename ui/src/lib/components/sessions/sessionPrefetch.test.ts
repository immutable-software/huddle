import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, getSession, listSessionEvents, listSessionEventsBefore, listSessionPage, type LabEvent, type Session } from '$lib/api';
import { SessionController } from './sessionController.svelte';
import { cachedSessionIDs, clearSessionCache, hasSession, keepSession, PREFETCHED_SESSIONS, prefetchedSessionIDs, RECENT_SESSIONS, setPinnedSessions } from './sessionCache';
import { cancelPrefetch, HOVER_PREFETCH_MS, hoverEnter, hoverLeave, prefetchSession, TOUCH_MOVE_PX, TOUCH_PREFETCH_MS, touchEnd, touchMove, touchStart, type PrefetchTarget } from './sessionPrefetch';
import { newConv } from './sessionState';

vi.mock('$lib/api', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api')>();
	return {
		...original,
		listSessionPage: vi.fn(),
		getSession: vi.fn(),
		listSessionEvents: vi.fn(),
		listSessionEventsBefore: vi.fn(),
		listRequests: vi.fn(async () => ({ requests: [] }))
	};
});

const getMock = getSession as ReturnType<typeof vi.fn>;
const afterMock = listSessionEvents as ReturnType<typeof vi.fn>;
const beforeMock = listSessionEventsBefore as ReturnType<typeof vi.fn>;
const listMock = listSessionPage as ReturnType<typeof vi.fn>;

function row(id: string, lastSeq: number, extra: Partial<Session> = {}): Session {
	return { id, title: id, status: 'idle', provider_name: 'P', model: 'm', updated_at: '2026-01-01T00:00:00Z', last_seq: lastSeq, ...extra } as unknown as Session;
}
function evs(from: number, to: number): LabEvent[] {
	return Array.from({ length: to - from + 1 }, (_, i) => ({ seq: from + i, kind: 'text', text: `e${from + i}` }) as unknown as LabEvent);
}

// The server: each session has events 1..last; the reads answer from that.
let server: Record<string, { last: number } | 'gone'> = {};
function answer() {
	getMock.mockImplementation(async (_c, _p, id: string) => {
		const s = server[id];
		if (s === undefined || s === 'gone') throw new ApiError(404, `GET ${id}`);
		return { session: row(id, s.last), messages: [], view: null };
	});
	beforeMock.mockImplementation(async (_c, _p, id: string, beforeSeq: number) => {
		const s = server[id];
		if (s === undefined || s === 'gone') throw new ApiError(404, `GET ${id}/before`);
		return { events: evs(Math.max(1, beforeSeq - 50), beforeSeq - 1), has_older: beforeSeq - 50 > 1 };
	});
	afterMock.mockImplementation(async (_c, _p, id: string, after: number) => {
		const s = server[id];
		if (s === undefined || s === 'gone') throw new ApiError(404, `GET ${id}/events`);
		const events = after < s.last ? evs(after + 1, s.last) : [];
		return { events, next_after_seq: Math.max(after, s.last), has_more: false };
	});
}

/** The reads made so far, by kind. */
function reads() {
	return { session: getMock.mock.calls.length, history: beforeMock.mock.calls.length, events: afterMock.mock.calls.length };
}

const target = (id: string): PrefetchTarget => ({ organization: 'org', projectID: 'p', id });

beforeEach(() => {
	vi.useFakeTimers();
	for (const m of [getMock, afterMock, beforeMock, listMock]) m.mockReset();
	listMock.mockResolvedValue({ sessions: [] });
	server = { a: { last: 40 }, b: { last: 10 } };
	answer();
	clearSessionCache();
});
afterEach(() => {
	vi.useRealTimers();
	clearSessionCache();
});

describe('hover prefetch (IMM-3681)', () => {
	it('a hover that rests past the delay fills the cache with the newest stretch, one row and one history read', async () => {
		hoverEnter(target('a'));
		expect(reads()).toEqual({ session: 0, history: 0, events: 0 });
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS);
		await vi.advanceTimersByTimeAsync(0);
		expect(reads()).toEqual({ session: 1, history: 1, events: 0 });
		expect(hasSession('a')).toBe(true);
		expect(prefetchedSessionIDs()).toEqual(['a']);
		expect(cachedSessionIDs()).toEqual([]);
	});

	it('a quick pass over a row reads nothing and keeps nothing', async () => {
		hoverEnter(target('a'));
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS - 50);
		hoverLeave('a');
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS * 4);
		expect(reads()).toEqual({ session: 0, history: 0, events: 0 });
		expect(hasSession('a')).toBe(false);
	});

	it('moving from one row to the next starts no fetch for the row passed over', async () => {
		hoverEnter(target('a'));
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS - 10);
		hoverEnter(target('b'));
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS);
		expect(getMock.mock.calls.map((c) => c[2])).toEqual(['b']);
	});

	it('a session the cache already keeps is not read again', async () => {
		const c = newConv(row('a', 40));
		c.loaded = true;
		c.historyLoaded = true;
		c.afterSeq = 40;
		keepSession('p', c);
		hoverEnter(target('a'));
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS * 2);
		expect(reads()).toEqual({ session: 0, history: 0, events: 0 });
	});

	it('the open session is not prefetched', async () => {
		hoverEnter(target('a'), 'a');
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS * 2);
		expect(reads()).toEqual({ session: 0, history: 0, events: 0 });
	});

	it('a click after prefetch renders from the copy: the open makes only the delta read', async () => {
		hoverEnter(target('a'));
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS);
		await vi.advanceTimersByTimeAsync(0);
		const before = reads();
		server.a = { last: 43 };

		const c = new SessionController('p');
		const shown = c.sync('a');
		// On screen before any answer: the prefetched events.
		expect(c.session?.events.length).toBe(40);
		await shown;
		await vi.advanceTimersByTimeAsync(0);
		const after = reads();
		expect({
			session: after.session - before.session,
			history: after.history - before.history,
			events: after.events - before.events
		}).toEqual({ session: 1, history: 0, events: 1 });
		expect(afterMock.mock.calls.at(-1)?.[3]).toBe(40);
		expect(c.session?.events.map((e) => e.seq).slice(-3)).toEqual([41, 42, 43]);
		c.destroy();
	});

	it('an open of the session in flight drops its prefetch, so the open read owns it', async () => {
		let release!: () => void;
		getMock.mockImplementationOnce(
			() => new Promise((r) => (release = () => r({ session: row('a', 40), messages: [], view: null })))
		);
		const p = prefetchSession(target('a'));
		cancelPrefetch('a');
		release();
		await p;
		expect(hasSession('a')).toBe(false);
	});

	it('leaving the row while its read is in flight keeps nothing', async () => {
		let release!: () => void;
		getMock.mockImplementationOnce(
			() => new Promise((r) => (release = () => r({ session: row('a', 40), messages: [], view: null })))
		);
		hoverEnter(target('a'));
		await vi.advanceTimersByTimeAsync(HOVER_PREFETCH_MS);
		hoverLeave('a');
		release();
		await vi.advanceTimersByTimeAsync(0);
		expect(hasSession('a')).toBe(false);
	});

	it('one prefetch at a time: a second is not read while the first is in flight', async () => {
		let release!: () => void;
		getMock.mockImplementationOnce(
			() => new Promise((r) => (release = () => r({ session: row('a', 40), messages: [], view: null })))
		);
		const first = prefetchSession(target('a'));
		await prefetchSession(target('b'));
		expect(getMock.mock.calls.map((c) => c[2])).toEqual(['a']);
		release();
		await first;
		expect(hasSession('a')).toBe(true);
	});

});

/** A conv the main cache keeps, as a closed session leaves it. */
function kept(id: string) {
	const c = newConv(row(id, 1));
	c.loaded = true;
	c.historyLoaded = true;
	c.events = evs(1, 1);
	c.afterSeq = 1;
	return c;
}

describe('touch prefetch (IMM-3691)', () => {
	it('a finger that rests for TOUCH_PREFETCH_MS fetches the row once', async () => {
		touchStart(target('b'), 100, 100);
		await vi.advanceTimersByTimeAsync(TOUCH_PREFETCH_MS - 1);
		expect(reads()).toEqual({ session: 0, history: 0, events: 0 });
		await vi.advanceTimersByTimeAsync(1);
		await vi.advanceTimersByTimeAsync(0);
		expect(reads()).toEqual({ session: 1, history: 1, events: 0 });
		expect(prefetchedSessionIDs()).toEqual(['b']);
	});

	it('a tap that lifts before the delay reads nothing: the click opens the row', async () => {
		touchStart(target('b'), 100, 100);
		await vi.advanceTimersByTimeAsync(TOUCH_PREFETCH_MS / 2);
		touchEnd();
		await vi.advanceTimersByTimeAsync(TOUCH_PREFETCH_MS * 4);
		expect(reads()).toEqual({ session: 0, history: 0, events: 0 });
	});

	it('a touch that moves past TOUCH_MOVE_PX before the delay (a scroll) reads nothing', async () => {
		touchStart(target('b'), 100, 100);
		await vi.advanceTimersByTimeAsync(20);
		touchMove(100, 100 + TOUCH_MOVE_PX + 1);
		await vi.advanceTimersByTimeAsync(TOUCH_PREFETCH_MS * 4);
		expect(reads()).toEqual({ session: 0, history: 0, events: 0 });
		expect(hasSession('b')).toBe(false);
	});

	it('a jitter within TOUCH_MOVE_PX does not cancel the delayed fetch', async () => {
		touchStart(target('b'), 100, 100);
		await vi.advanceTimersByTimeAsync(20);
		touchMove(100 + 2, 100 - 2);
		await vi.advanceTimersByTimeAsync(TOUCH_PREFETCH_MS);
		await vi.advanceTimersByTimeAsync(0);
		expect(hasSession('b')).toBe(true);
	});

	it('a scroll that starts while the prefetch is in flight drops it, keeping nothing', async () => {
		let release!: () => void;
		getMock.mockImplementationOnce(
			() => new Promise((r) => (release = () => r({ session: row('b', 10), messages: [], view: null })))
		);
		touchStart(target('b'), 100, 100);
		await vi.advanceTimersByTimeAsync(TOUCH_PREFETCH_MS);
		expect(reads().session).toBe(1);
		touchMove(100, 100 + TOUCH_MOVE_PX * 3);
		release();
		await vi.advanceTimersByTimeAsync(0);
		expect(hasSession('b')).toBe(false);
	});
});

describe('the prefetch pool (IMM-3691)', () => {
	it('a prefetch never evicts a session the main cache keeps', async () => {
		for (let i = 0; i < RECENT_SESSIONS; i++) keepSession('p', kept(`k${i}`));
		const before = cachedSessionIDs();
		for (let i = 0; i < PREFETCHED_SESSIONS + 4; i++) {
			server[`x${i}`] = { last: 3 };
			answer();
			await prefetchSession(target(`x${i}`));
		}
		expect(cachedSessionIDs()).toEqual(before);
		expect(prefetchedSessionIDs()).toEqual(['x4', 'x5', 'x6']);
	});

	it('a pinned session is not prefetched', async () => {
		setPinnedSessions(['a']);
		await prefetchSession(target('a'));
		expect(reads()).toEqual({ session: 0, history: 0, events: 0 });
		expect(hasSession('a')).toBe(false);
	});

	it('opening a prefetched session promotes it: it leaves the pool and returns to the main cache when closed', async () => {
		await prefetchSession(target('a'));
		expect(prefetchedSessionIDs()).toEqual(['a']);
		const c = new SessionController('p');
		await c.sync('a');
		expect(prefetchedSessionIDs()).toEqual([]);
		c.destroy();
		expect(prefetchedSessionIDs()).toEqual([]);
		expect(cachedSessionIDs()).toEqual(['a']);
	});

	it('a session that is gone is not kept', async () => {
		server.a = 'gone';
		await prefetchSession(target('a'));
		expect(hasSession('a')).toBe(false);
	});
});

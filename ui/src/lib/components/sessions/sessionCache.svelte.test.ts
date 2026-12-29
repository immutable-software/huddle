import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, getSession, listSessionEvents, listSessionEventsBefore, listSessionPage, type LabEvent, type Session } from '$lib/api';
import { IDLE_WATCH_MS, SessionController } from './sessionController.svelte';
import { CACHED_EVENTS_CAP, keepPrefetched, PREFETCHED_SESSIONS, prefetchedSessionIDs, RECENT_SESSIONS, cachedSessionIDs, hasSession, keepSession, setPinnedSessions, takeSession } from './sessionCache';
import { HISTORY_STRETCH_CAP, LIVE_EVENTS_CAP, newConv } from './sessionState';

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
function ev(seq: number): LabEvent {
	return { seq, kind: 'text', text: `e${seq}` } as unknown as LabEvent;
}
function evs(from: number, to: number): LabEvent[] {
	return Array.from({ length: to - from + 1 }, (_, i) => ev(from + i));
}

// The server: each session has events 1..last; the reads answer from that.
let server: Record<string, { last: number; extra?: Partial<Session> } | 'gone'> = {};
function answer() {
	getMock.mockImplementation(async (_c, _p, id: string) => {
		const s = server[id];
		if (s === undefined || s === 'gone') throw new ApiError(404, `GET ${id}`);
		return { session: row(id, s.last, s.extra), messages: [], view: null };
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

/** The reads one switch made, by kind. */
function reads() {
	return { session: getMock.mock.calls.length, history: beforeMock.mock.calls.length, events: afterMock.mock.calls.length };
}

beforeEach(() => {
	vi.useFakeTimers();
	for (const m of [getMock, afterMock, beforeMock, listMock]) m.mockReset();
	listMock.mockResolvedValue({ sessions: [] });
	server = { a: { last: 40 }, b: { last: 10 } };
	answer();
});
afterEach(() => vi.useRealTimers());

/** Open `id` in a fresh controller, as the dashboard does per selection, and let its first read settle. */
async function visit(id: string) {
	const c = new SessionController('p');
	const before = reads();
	const shown = c.sync(id);
	// What is on screen before any answer: the kept copy, or nothing yet.
	const instant = c.session?.events.length ?? 0;
	await shown;
	await vi.advanceTimersByTimeAsync(0);
	const after = reads();
	return {
		c,
		instant,
		made: { session: after.session - before.session, history: after.history - before.history, events: after.events - before.events }
	};
}

describe('instant session switching (IMM-3646)', () => {
	it('a first open reads the row twice, the newest stretch and the events after it; a switch back shows the kept copy with no read first and reads only the row and the delta', async () => {
		const first = await visit('a');
		expect(first.instant).toBe(0);
		expect(first.made).toEqual({ session: 2, history: 1, events: 1 });
		first.c.destroy();
		expect(cachedSessionIDs()).toEqual(['a']);

		(await visit('b')).c.destroy();
		server.a = { last: 43 };
		const back = await visit('a');
		// On screen before any answer, and caught up from the cursor it held.
		expect(back.instant).toBe(40);
		expect(back.made).toEqual({ session: 1, history: 0, events: 1 });
		expect(afterMock.mock.calls.at(-1)?.[3]).toBe(40);
		expect(back.c.session?.events.map((e) => e.seq).slice(-4)).toEqual([40, 41, 42, 43]);
		expect(back.c.session?.syncing).toBe(false);
		back.c.destroy();
	});

	it('marks the kept copy syncing until its read answers', async () => {
		(await visit('a')).c.destroy();
		let release!: () => void;
		getMock.mockImplementationOnce(() => new Promise((r) => (release = () => r({ session: row('a', 40), messages: [], view: null }))));
		const c = new SessionController('p');
		void c.sync('a');
		expect(c.session?.syncing).toBe(true);
		release();
		await vi.advanceTimersByTimeAsync(0);
		expect(c.session?.syncing).toBe(false);
		c.destroy();
	});

	it('drops a kept session that was deleted since, and says it is not found', async () => {
		(await visit('a')).c.destroy();
		server.a = 'gone';
		const c = new SessionController('p');
		await c.sync('a');
		await vi.advanceTimersByTimeAsync(0);
		expect(c.session).toBeNull();
		expect(c.openError).toMatchObject({ id: 'a', notFound: true });
		expect(cachedSessionIDs()).toEqual([]);
		c.destroy();
		expect(cachedSessionIDs()).toEqual([]);
	});

	it('drops a kept session the caller lost access to', async () => {
		(await visit('a')).c.destroy();
		getMock.mockRejectedValueOnce(new ApiError(403, 'GET a'));
		const c = new SessionController('p');
		await c.sync('a');
		await vi.advanceTimersByTimeAsync(0);
		expect(c.session).toBeNull();
		expect(c.openError).toMatchObject({ id: 'a', notFound: false });
		c.destroy();
		expect(cachedSessionIDs()).toEqual([]);
	});

	it('does not keep an archived session', async () => {
		server.a = { last: 40, extra: { archived: true } };
		(await visit('a')).c.destroy();
		expect(cachedSessionIDs()).toEqual([]);
	});

	it('reads the newest stretch again when the kept copy is far behind', async () => {
		(await visit('a')).c.destroy();
		server.a = { last: 40 + HISTORY_STRETCH_CAP + 1 };
		const back = await visit('a');
		expect(back.made).toEqual({ session: 1, history: 1, events: 1 });
		expect(back.c.session?.events.at(-1)?.seq).toBe(40 + HISTORY_STRETCH_CAP + 1);
		expect(back.c.session?.events.some((e) => e.seq <= 40)).toBe(false);
		back.c.destroy();
	});

	it('resumes a live kept session\'s stream from the cursor it held', async () => {
		const urls: string[] = [];
		vi.stubGlobal(
			'EventSource',
			class {
				constructor(u: string) {
					urls.push(u);
				}
				addEventListener() {}
				close() {}
			}
		);
		const live = { last: 40, extra: { status: 'running' } as Partial<Session> };
		server.a = live;
		getMock.mockImplementation(async (_c, _p, id: string) => {
			const s = server[id];
			if (s === undefined || s === 'gone') throw new ApiError(404, `GET ${id}`);
			return { session: row(id, s.last, s.extra), messages: [], view: { roots: [] } };
		});
		(await visit('a')).c.destroy();
		server.a = { ...live, last: 45 };
		const back = await visit('a');
		expect(back.made).toEqual({ session: 1, history: 0, events: 1 });
		expect(new URL(urls.at(-1)!, 'http://x').searchParams.get('after_seq')).toBe('45');
		back.c.destroy();
		vi.unstubAllGlobals();
	});

	// StepStream and the agent tabs open their session from an effect. A kept copy opens synchronously, so its reads
	// must not become the effect's dependencies: the copy's next change would re-run it without end (an OOM in CI).
	it('opening a kept copy from an effect does not make the effect depend on it', async () => {
		(await visit('a')).c.destroy();
		let runs = 0;
		let ctrl: SessionController | null = null;
		const stop = $effect.root(() => {
			$effect(() => {
				runs++;
				const c = new SessionController('p');
				ctrl = c;
				void c.sync('a');
				return () => c.destroy();
			});
		});
		await vi.advanceTimersByTimeAsync(0);
		server.a = { last: 41 };
		await vi.advanceTimersByTimeAsync(IDLE_WATCH_MS);
		expect(ctrl!.session?.afterSeq).toBe(41);
		expect(runs).toBe(1);
		stop();
	});

	it('takes the copy out while it is open, so a second controller reads its own', async () => {
		(await visit('a')).c.destroy();
		const one = await visit('a');
		const two = await visit('a');
		expect(two.instant).toBe(0);
		expect(two.c.session).not.toBe(one.c.session);
		one.c.destroy();
		two.c.destroy();
	});

	it('keeps a copy for the project it was read in only', async () => {
		(await visit('a')).c.destroy();
		expect(takeSession('other', 'a')).toBeNull();
		expect(takeSession('p', 'a')).not.toBeNull();
	});
});

describe('the cache bounds (IMM-3646)', () => {
	function kept(id: string, events = 1) {
		const c = newConv(row(id, events));
		c.loaded = true;
		c.historyLoaded = true;
		c.events = evs(1, events);
		c.afterSeq = events;
		return c;
	}

	it('keeps the most recent RECENT_SESSIONS, dropping the least recent', () => {
		for (let i = 0; i <= RECENT_SESSIONS; i++) keepSession('p', kept(`s${i}`));
		expect(cachedSessionIDs()).toHaveLength(RECENT_SESSIONS);
		expect(cachedSessionIDs()).not.toContain('s0');
		// Kept again: most recent now, so the next eviction takes another.
		keepSession('p', takeSession('p', 's1')!);
		keepSession('p', kept('extra'));
		expect(cachedSessionIDs()).toContain('s1');
		expect(cachedSessionIDs()).not.toContain('s2');
	});

	it('keeps pinned sessions besides the recent ones', () => {
		setPinnedSessions(['pin']);
		keepSession('p', kept('pin'));
		for (let i = 0; i < RECENT_SESSIONS + 3; i++) keepSession('p', kept(`s${i}`));
		expect(cachedSessionIDs()).toContain('pin');
		expect(cachedSessionIDs()).toHaveLength(RECENT_SESSIONS + 1);
		setPinnedSessions([]);
		expect(cachedSessionIDs()).not.toContain('pin');
	});

	it('holds as many events per kept session as an open one does', () => {
		expect(CACHED_EVENTS_CAP).toBe(LIVE_EVENTS_CAP);
	});

	it('cuts a kept session to CACHED_EVENTS_CAP events and forgets a scroll into what was cut', () => {
		const c = kept('big', CACHED_EVENTS_CAP + 300);
		c.scrollTop = 120;
		keepSession('p', c);
		expect(c.events).toHaveLength(CACHED_EVENTS_CAP);
		expect(c.events[0].seq).toBe(301);
		expect(c.hasOlder).toBe(true);
		expect(c.windowStart).toBe(301);
		expect(c.scrollTop).toBeUndefined();
	});

	it('does not keep a copy whose read failed or that never loaded', () => {
		const failed = kept('f');
		failed.error = 'Could not read this session.';
		keepSession('p', failed);
		const unread = newConv(row('u', 0));
		keepSession('p', unread);
		expect(cachedSessionIDs()).toEqual([]);
	});
});

describe('the prefetch pool (IMM-3691)', () => {
	function kept(id: string) {
		const c = newConv(row(id, 1));
		c.loaded = true;
		c.historyLoaded = true;
		c.events = evs(1, 1);
		c.afterSeq = 1;
		return c;
	}

	it('keeps the most recent PREFETCHED_SESSIONS in the pool, apart from the main cache', () => {
		keepSession('p', kept('main'));
		for (let i = 0; i <= PREFETCHED_SESSIONS; i++) keepPrefetched('p', kept(`s${i}`));
		expect(prefetchedSessionIDs()).toEqual(['s1', 's2', 's3']);
		expect(cachedSessionIDs()).toEqual(['main']);
		expect(hasSession('s0')).toBe(false);
	});

	it('never evicts from the main cache, however many prefetches land', () => {
		for (let i = 0; i < RECENT_SESSIONS; i++) keepSession('p', kept(`k${i}`));
		for (let i = 0; i < RECENT_SESSIONS * 3; i++) keepPrefetched('p', kept(`x${i}`));
		expect(cachedSessionIDs()).toHaveLength(RECENT_SESSIONS);
		expect(cachedSessionIDs()).toContain('k0');
	});

	it('a copy the main cache holds is not added to the pool', () => {
		keepSession('p', kept('a'));
		keepPrefetched('p', kept('a'));
		expect(prefetchedSessionIDs()).toEqual([]);
		expect(cachedSessionIDs()).toEqual(['a']);
	});

	it('takeSession promotes a prefetched copy out of the pool, and only for its project', () => {
		keepPrefetched('p', kept('a'));
		expect(takeSession('other', 'a')).toBeNull();
		expect(takeSession('p', 'a')).not.toBeNull();
		expect(prefetchedSessionIDs()).toEqual([]);
		expect(hasSession('a')).toBe(false);
	});

	it('a pinned copy that lands in the pool later is not dropped by the pool bound', () => {
		keepPrefetched('p', kept('pin'));
		setPinnedSessions(['pin']);
		for (let i = 0; i < PREFETCHED_SESSIONS + 2; i++) keepPrefetched('p', kept(`s${i}`));
		expect(prefetchedSessionIDs()).toContain('pin');
		expect(prefetchedSessionIDs()).toHaveLength(PREFETCHED_SESSIONS + 1);
		setPinnedSessions([]);
	});

	it('does not pool a pinned session or a copy that may not be kept', () => {
		setPinnedSessions(['pin']);
		keepPrefetched('p', kept('pin'));
		const failed = kept('f');
		failed.error = 'Could not read this session.';
		keepPrefetched('p', failed);
		expect(prefetchedSessionIDs()).toEqual([]);
	});
});

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { MIN_LIVED_MS, REOPEN_JITTER_MS, backoffDelay, createListingFeed, LISTING_STREAM_URL, ADMIN_PODS_STREAM_URL } from '$lib/listingFeed';
import { sourceFactory } from '$lib/testing/fakeEventSource';

// The jitter draws 0 unless a test says otherwise (IMM-3388), so the delays below are the backoff itself.
beforeEach(() => {
	vi.useFakeTimers();
	vi.spyOn(Math, 'random').mockReturnValue(0);
});
afterEach(() => {
	vi.useRealTimers();
	vi.restoreAllMocks();
});

function doc(state = 'visible') {
	let fn: (() => void) | null = null;
	return {
		visibilityState: state,
		addEventListener: (_: 'visibilitychange', l: () => void) => (fn = l),
		removeEventListener: () => (fn = null),
		fire(next: string) {
			this.visibilityState = next;
			fn?.();
		}
	};
}

describe('the listing feed (IMM-2649)', () => {
	it('opens one stream for any number of subscribers, closes it with the last, and signals each of them', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc() });
		const a = vi.fn();
		const b = vi.fn();
		const offA = feed.subscribe(a);
		const offB = feed.subscribe(b);
		expect(f.made).toHaveLength(1);
		expect(f.made[0].url).toBe(LISTING_STREAM_URL);
		f.last.listing();
		expect([a.mock.calls.length, b.mock.calls.length]).toEqual([1, 1]);
		offA();
		expect(f.last.closed).toBe(false);
		f.last.listing();
		expect([a.mock.calls.length, b.mock.calls.length]).toEqual([1, 2]);
		offB();
		expect(f.last.closed).toBe(true);
	});

	it('is live once the stream has spoken, and not while it reconnects or is closed', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc() });
		const lives: boolean[] = [];
		const off = feed.subscribe(() => {}, (l) => lives.push(l));
		expect(feed.live()).toBe(false);
		f.last.listing();
		expect(feed.live()).toBe(true);
		vi.advanceTimersByTime(MIN_LIVED_MS);
		f.last.drop(); // the server ends a stream every few minutes
		expect(feed.live()).toBe(false);
		vi.advanceTimersByTime(0); // the reopen's jitter
		f.last.listing();
		expect(feed.live()).toBe(true);
		expect(lives).toEqual([true, false, true]);
		off();
		expect(feed.live()).toBe(false);
	});

	it('reopens soon after a stream that was up has ended, and signals on its first listing', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), retryMs: 1000 });
		const signal = vi.fn();
		feed.subscribe(signal);
		f.last.listing();
		vi.advanceTimersByTime(5 * 60_000); // the server's five minutes
		f.last.drop();
		vi.advanceTimersByTime(0); // a jitter of 0: no backoff, no fallback
		expect(f.made).toHaveLength(2); // no wait, no fallback
		expect(f.made[0].closed).toBe(true);
		signal.mockClear();
		f.last.listing(); // the read for whatever changed meanwhile
		expect(signal).toHaveBeenCalledTimes(1);
	});

	it('backs off, not at once, after a stream that dropped within seconds or never came up', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), retryMs: 1000 });
		feed.subscribe(() => {});
		f.last.drop(); // never spoke
		expect(f.made).toHaveLength(1);
		vi.advanceTimersByTime(1000);
		expect(f.made).toHaveLength(2);
		f.last.listing();
		vi.advanceTimersByTime(MIN_LIVED_MS - 1);
		f.last.drop(); // spoke, then dropped too soon: a loop must not run hot, and its first event did not reset the backoff
		expect(f.made).toHaveLength(2);
		vi.advanceTimersByTime(1999);
		expect(f.made).toHaveLength(2);
		vi.advanceTimersByTime(1);
		expect(f.made).toHaveLength(3);
	});

	it('keeps the stream open for a hidden-tab subscriber, and closes it when the last one leaves', () => {
		const f = sourceFactory();
		let visibility = 'visible';
		const listeners: Array<() => void> = [];
		const d = { get visibilityState() { return visibility; }, addEventListener: (_: string, l: () => void) => listeners.push(l), removeEventListener() {} };
		const feed = createListingFeed({ create: f.create, doc: d as never });
		const offA = feed.subscribe(() => {});
		const offB = feed.subscribe(() => {}, undefined, { whileHidden: true });
		visibility = 'hidden';
		listeners.forEach((l) => l());
		expect(f.last.closed).toBe(false);
		offB();
		expect(f.last.closed).toBe(true);
		offA();
	});

	it('reopens with a doubling delay when the browser gives up, and signals on the first listing after', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), retryMs: 1000, maxRetryMs: 3000 });
		const signal = vi.fn();
		feed.subscribe(signal);
		f.last.listing();
		f.last.giveUp();
		expect(f.made).toHaveLength(1);
		vi.advanceTimersByTime(999);
		expect(f.made).toHaveLength(1);
		vi.advanceTimersByTime(1);
		expect(f.made).toHaveLength(2);
		f.last.giveUp();
		vi.advanceTimersByTime(1999);
		expect(f.made).toHaveLength(2);
		vi.advanceTimersByTime(1);
		expect(f.made).toHaveLength(3);
		f.last.giveUp();
		vi.advanceTimersByTime(3000); // capped, not 4000
		expect(f.made).toHaveLength(4);
		signal.mockClear();
		f.last.listing();
		expect(signal).toHaveBeenCalledTimes(1);
		expect(feed.live()).toBe(true);
	});

	it('tells a subscriber when the server ends the stream for good, and not for a retryable error', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), retryMs: 1000 });
		const ended = vi.fn();
		feed.subscribe(() => {}, undefined, { onEnded: ended });
		f.last.listing();
		f.last.frame({ reason: 'unauthorized', retry: true });
		expect(ended).not.toHaveBeenCalled();
		vi.advanceTimersByTime(1000);
		f.last.listing();
		f.last.frame({ reason: 'unauthorized', retry: false });
		expect(ended).toHaveBeenCalledTimes(1);
	});

	it('does not reopen after a final error frame, but does after a retryable one', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), retryMs: 1000 });
		feed.subscribe(() => {});
		f.last.listing();
		f.last.frame({ reason: 'unauthorized', retry: true });
		vi.advanceTimersByTime(1000);
		expect(f.made).toHaveLength(2);
		f.last.listing();
		f.last.frame({ reason: 'unauthorized', retry: false });
		vi.advanceTimersByTime(120_000);
		expect(f.made).toHaveLength(2);
		expect(feed.live()).toBe(false);
	});

	it('closes while the tab is hidden and reopens when it shows', () => {
		const f = sourceFactory();
		const d = doc();
		const feed = createListingFeed({ create: f.create, doc: d });
		feed.subscribe(() => {});
		f.last.listing();
		d.fire('hidden');
		expect(f.made[0].closed).toBe(true);
		expect(feed.live()).toBe(false);
		d.fire('visible');
		expect(f.made).toHaveLength(2);
	});

	it('opens nothing without EventSource, and stays not live', () => {
		const feed = createListingFeed({ create: () => undefined as never, doc: doc() });
		const off = feed.subscribe(() => {});
		expect(feed.live()).toBe(false);
		off();
	});

	it('passes the reason of each listing event, and reads an odd one as structure', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc() });
		const got: string[] = [];
		feed.subscribe((r) => got.push(r));
		f.last.listing('events');
		f.last.listing('structure');
		// A frame with no data, or data that is not JSON, reads everything.
		(f.last as unknown as { emit: (t: string, d?: string) => void }).emit('listing');
		(f.last as unknown as { emit: (t: string, d?: string) => void }).emit('listing', 'not json');
		expect(got).toEqual(['events', 'structure', 'structure', 'structure']);
	});

	// IMM-3388: the server sends a listing event the moment a stream opens. A stream dropped right after it was reopened
	// every retryMs for ever, since that first event reset the backoff, and each reopen read every list.
	it('does not reconnect faster than the backoff when each stream ends right after its first event', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), retryMs: 1000, maxRetryMs: 8000 });
		feed.subscribe(() => {});
		const waits: number[] = [];
		for (let i = 0; i < 6; i++) {
			f.last.listing();
			f.last.drop();
			const before = f.made.length;
			let waited = 0;
			while (f.made.length === before) {
				vi.advanceTimersByTime(100);
				waited += 100;
			}
			waits.push(waited);
		}
		// Doubling from retryMs, capped, and never shorter.
		expect(waits).toEqual([1000, 2000, 4000, 8000, 8000, 8000]);
	});

	it('counts the reopens over two minutes of streams that end at once: a handful, not one per retryMs', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), retryMs: 2000, maxRetryMs: 30_000 });
		feed.subscribe(() => {});
		const end = Date.now() + 120_000;
		let seen = 0;
		while (Date.now() < end) {
			if (f.made.length > seen) {
				seen = f.made.length;
				f.last.listing();
				f.last.drop();
			}
			vi.advanceTimersByTime(100);
		}
		// 2, 4, 8, 16, 30, 30, 30 s: 8 streams. Before IMM-3388 it was one every 2 s: 61.
		expect(f.made.length).toBeLessThanOrEqual(8);
	});

	it('resets the backoff only after a stream that lived MIN_LIVED_MS', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), retryMs: 1000 });
		feed.subscribe(() => {});
		f.last.giveUp();
		vi.advanceTimersByTime(1000);
		f.last.giveUp();
		vi.advanceTimersByTime(2000);
		expect(f.made).toHaveLength(3);
		f.last.listing();
		vi.advanceTimersByTime(MIN_LIVED_MS);
		f.last.drop();
		vi.advanceTimersByTime(0);
		expect(f.made).toHaveLength(4);
		f.last.giveUp();
		vi.advanceTimersByTime(1000); // back to the first delay
		expect(f.made).toHaveLength(5);
	});

	it('adds a jitter of up to half the backoff, and up to REOPEN_JITTER_MS after a stream that lived', () => {
		expect(backoffDelay(0, 2000, 30_000, () => 0)).toBe(2000);
		expect(backoffDelay(0, 2000, 30_000, () => 0.999)).toBe(2999);
		expect(backoffDelay(3, 2000, 30_000, () => 0.5)).toBe(20_000);
		expect(backoffDelay(10, 2000, 30_000, () => 0)).toBe(30_000);
		expect(backoffDelay(100, 2000, 30_000, () => 0.999)).toBeLessThanOrEqual(45_000);
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), random: () => 0.999 });
		feed.subscribe(() => {});
		f.last.listing();
		vi.advanceTimersByTime(MIN_LIVED_MS);
		f.last.drop();
		vi.advanceTimersByTime(REOPEN_JITTER_MS - 2);
		expect(f.made).toHaveLength(1);
		vi.advanceTimersByTime(2);
		expect(f.made).toHaveLength(2);
	});
});

describe('the Admin pods feed (IMM-3737)', () => {
	it('opens its own url, hears its own event and not the listing one, and reconnects with backoff', () => {
		const f = sourceFactory();
		const feed = createListingFeed({ create: f.create, doc: doc(), url: ADMIN_PODS_STREAM_URL, event: 'pods' });
		const seen = vi.fn();
		feed.subscribe(seen);
		expect(f.made[0].url).toBe(ADMIN_PODS_STREAM_URL);
		f.last.listing();
		expect(seen).not.toHaveBeenCalled();
		f.last.emit('pods', '{"reason":"structure"}');
		expect(seen).toHaveBeenCalledTimes(1);
		expect(feed.live()).toBe(true);
		f.last.drop(); // dropped at once: counts as a failure, reopened after the backoff
		expect(feed.live()).toBe(false);
		vi.advanceTimersByTime(2000);
		expect(f.made).toHaveLength(2);
	});
});

import type { FilesSourceLike, VisibilityDoc } from '$lib/filesStream';

/**
 * The live signal for the lists (IMM-2649): one EventSource on GET /api/v1/listing/stream, shared by everything on the
 * page that shows a list (the sessions list, the Agents dialog, Activity, Queue). A `listing` event carries nothing;
 * it means "read your list again". The first one after each (re)connect is a signal too, so a change made while the
 * stream was down is never missed.
 *
 * `live()` says whether the stream is up. Nothing reads a list on a timer: a stream that ends or fails is reopened
 * (soon after one that was up for MIN_LIVED_MS, with a doubling delay after one that was not), and its first event reads.
 * Every reopen waits a random part of its delay more (jitter), so a server restart is not met by every tab at once.
 */
export const LISTING_STREAM_URL = '/api/v1/listing/stream';

/** What a signal says changed: `events` when a run only stored events, `structure` for anything else (a category, not data). */
export type ListingReason = 'structure' | 'events';

export interface ListingFeed {
	/** Call `onSignal` for each `listing` event; `onLive` when the stream goes up or down. Returns the unsubscribe. */
	subscribe(onSignal: (reason: ListingReason) => void, onLive?: (live: boolean) => void, opts?: { whileHidden?: boolean; onEnded?: () => void }): () => void;
	/** The stream is connected and has said something since it connected. */
	live(): boolean;
}

export const ADMIN_PODS_STREAM_URL = '/api/v1/admin/directory/pods/stream';

export interface ListingFeedOptions {
	/** The stream to open and the event it sends (IMM-3737: the Admin's pods stream sends `pods`); default the listing stream. */
	url?: string;
	event?: string;
	create?: (url: string) => FilesSourceLike;
	doc?: VisibilityDoc;
	/** Reopen delays after the browser gives up: the first, and the longest (it doubles per failure). */
	retryMs?: number;
	maxRetryMs?: number;
	/** The random draw in [0, 1) for jitter; tests pin it. */
	random?: () => number;
}

/** The least a stream must have lived for its end to be reopened soon rather than after a backoff. */
export const MIN_LIVED_MS = 5000;

/** The most a reopen after a stream that lived waits (its jitter), so tabs do not all reconnect in the same instant. */
export const REOPEN_JITTER_MS = 1000;

/**
 * The wait before reopen number `failures` (0 for the first in a row): `first` doubled per failure, at most `longest`,
 * plus up to half of it again at random (IMM-3388). It is never shorter than the backoff itself.
 */
export function backoffDelay(failures: number, first: number, longest: number, random: () => number = Math.random): number {
	const base = Math.min(longest, first * 2 ** Math.min(failures, 30));
	return Math.round(base + base * 0.5 * random());
}

export function createListingFeed(o: ListingFeedOptions = {}): ListingFeed {
	// Looked up when a stream opens, so a test (or a browser without EventSource) is seen as it is then.
	const create = (u: string): FilesSourceLike | undefined => (o.create ? o.create(u) : typeof EventSource !== 'undefined' ? new EventSource(u) : undefined);
	const doc = o.doc ?? (typeof document !== 'undefined' ? document : undefined);
	const first = o.retryMs ?? 2000;
	const longest = o.maxRetryMs ?? 30000;
	const random = o.random ?? Math.random;
	const signals = new Set<(reason: ListingReason) => void>();
	const lives = new Set<(live: boolean) => void>();
	let src: FilesSourceLike | null = null;
	let timer: ReturnType<typeof setTimeout> | null = null;
	let failures = 0;
	let finished = false;
	let isLive = false;
	let openedAt = 0;
	// Subscribers that need the stream while the tab is hidden (the tab title follows it).
	let hiddenKeepers = 0;
	// Called when the server ends the stream for good (access withdrawn: a 401), so a list can say so.
	const endeds = new Set<() => void>();

	const setLive = (v: boolean) => {
		if (isLive === v) return;
		isLive = v;
		for (const f of [...lives]) f(v);
	};
	const stop = () => {
		if (timer) clearTimeout(timer);
		timer = null;
		src?.close();
		src = null;
		setLive(false);
	};
	const connect = () => {
		stop();
		const s = create(o.url ?? LISTING_STREAM_URL);
		if (!s) return;
		src = s;
		openedAt = Date.now();
		s.addEventListener(o.event ?? 'listing', (ev) => {
			if (src !== s) return;
			// Not a reset of the backoff (IMM-3388): the server sends one at once, so a stream that is dropped right after
			// it would otherwise be reopened every `first` ms for ever. A stream that lived MIN_LIVED_MS resets it.
			setLive(true);
			let reason: ListingReason = 'structure';
			try {
				if ((JSON.parse((ev as MessageEvent).data) as { reason?: string }).reason === 'events') reason = 'events';
			} catch {
				/* no or odd data reads as structure: read everything */
			}
			for (const f of [...signals]) f(reason);
		});
		s.addEventListener('error', (ev) => {
			if (src !== s) return;
			const data = (ev as MessageEvent).data;
			if (typeof data === 'string' && data !== '') {
				// The server's own error frame; retry:false (access withdrawn) is final.
				let retry = false;
				try {
					retry = (JSON.parse(data) as { retry?: boolean }).retry === true;
				} catch {
					/* treated as final */
				}
				if (!retry) {
					finished = true;
					stop();
					for (const f of [...endeds]) f();
					return;
				}
			} else {
				// The server ends a stream every few minutes on purpose, and a network drop ends it too. One that was
				// up is reopened soon (a jitter of at most REOPEN_JITTER_MS), whose first event reads the lists; one
				// that never came up backs off. A stream that lived less than MIN_LIVED_MS counts as a failure, so a
				// server that drops each one at once is not reopened in a tight loop.
				const wasLive = isLive && Date.now() - openedAt >= MIN_LIVED_MS;
				stop();
				if (wasLive) {
					failures = 0;
					timer = setTimeout(connect, Math.round(REOPEN_JITTER_MS * random()));
					return;
				}
			}
			stop();
			timer = setTimeout(connect, backoffDelay(failures, first, longest, random));
			failures++;
		});
	};
	const onVisibility = () => {
		if (finished || !doc || signals.size === 0) return;
		if (doc.visibilityState === 'hidden') {
			if (hiddenKeepers === 0) stop();
		} else if (src === null) {
			failures = 0;
			connect();
		}
	};
	const open = () => {
		if (!doc || doc.visibilityState !== 'hidden' || hiddenKeepers > 0) connect();
		doc?.addEventListener('visibilitychange', onVisibility);
	};
	const close = () => {
		doc?.removeEventListener('visibilitychange', onVisibility);
		finished = false;
		stop();
	};

	return {
		live: () => isLive,
		subscribe(onSignal, onLive, opts) {
			const wasEmpty = signals.size === 0;
			const keeper = opts?.whileHidden === true;
			signals.add(onSignal);
			if (onLive) lives.add(onLive);
			if (keeper) hiddenKeepers++;
			if (opts?.onEnded) endeds.add(opts.onEnded);
			if (wasEmpty) open();
			else if (keeper && !finished && src === null && timer === null) connect();
			let done = false;
			return () => {
				if (done) return;
				done = true;
				signals.delete(onSignal);
				if (onLive) lives.delete(onLive);
				if (opts?.onEnded) endeds.delete(opts.onEnded);
				if (keeper) {
					hiddenKeepers--;
					if (hiddenKeepers === 0 && signals.size > 0 && doc?.visibilityState === 'hidden') stop();
				}
				if (signals.size === 0) close();
			};
		}
	};
}

let shared: ListingFeed | null = null;

/** The page's shared feed, made when first used. */
export const listingFeed: ListingFeed = {
	live: () => (shared ?? (shared = createListingFeed())).live(),
	// The options too (IMM-3388): whileHidden and onEnded were dropped here, so a list never heard that its stream ended.
	subscribe: (onSignal, onLive, opts) => (shared ?? (shared = createListingFeed())).subscribe(onSignal, onLive, opts)
};

let sharedPods: ListingFeed | null = null;

/** The Admin's agent pods feed (IMM-3737): the same reconnect and backoff, on GET /admin/directory/pods/stream, whose `pods` event means "read the pods list again". */
export const adminPodsFeed: ListingFeed = {
	live: () => (sharedPods ?? (sharedPods = createListingFeed({ url: ADMIN_PODS_STREAM_URL, event: 'pods' }))).live(),
	subscribe: (onSignal, onLive, opts) => (sharedPods ?? (sharedPods = createListingFeed({ url: ADMIN_PODS_STREAM_URL, event: 'pods' }))).subscribe(onSignal, onLive, opts)
};

/** Replaces the Admin's pods feed. For tests. */
export function setAdminPodsFeed(feed: ListingFeed | null) {
	sharedPods = feed;
}

/** Replaces the shared feed. For tests: the component tests run with a feed that is never up (src/test-setup.ts). */
export function setSharedListingFeed(feed: ListingFeed | null) {
	shared = feed;
}

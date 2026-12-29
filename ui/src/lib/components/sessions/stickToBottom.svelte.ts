/**
 * Keeps a growing thread scrolled to its latest entry while the reader is
 * there, and leaves them alone once they have scrolled up (IMM-2402). The
 * decisions are pure functions; StickToBottom holds the state around them and
 * touches the page only through the Scroller it is given.
 */

/** A scroll position, as the three numbers every scroller reports. */
export type ScrollMetrics = { top: number; client: number; height: number };

/** How far from the bottom still counts as at the bottom, in px: a few px of slack, so a reader a line up is not dragged down. */
export const NEAR_BOTTOM_PX = 12;

/** How long after a click or tap inside the stream its growth counts as the reader's own (a card they opened), in ms. */
export const TAP_GRACE_MS = 600;

/** Whether the reader is at, or within `slack` px of, the bottom. */
export function nearBottom(m: ScrollMetrics, slack = NEAR_BOTTOM_PX): boolean {
	return m.height - (m.top + m.client) <= slack;
}

/** What to do when the thread's entry count goes from `before` to `after`. */
export type EntryChange = { follow: boolean; unseen: number };

/**
 * Follow the new entries when the reader is pinned to the bottom; otherwise
 * leave the scroll alone and add the new ones to the unseen count. Fewer
 * entries (a filter changed, another session) never add to the count.
 */
export function onEntryChange(pinned: boolean, before: number, after: number, unseen: number): EntryChange {
	const added = Math.max(0, after - before);
	if (pinned) return { follow: added > 0, unseen: 0 };
	return { follow: false, unseen: unseen + added };
}

/**
 * How many entries were put in front of the one that used to be first (IMM-2585): older history loaded at the
 * top. 0 when the old first entry is gone (another session, a filter) or is still first. Those entries are
 * not news, so they must not add to the unseen count.
 */
export function prependedCount(previousFirstKey: string | undefined, entries: readonly { key: string; fold?: { parts: readonly { key: string }[] } }[]): number {
	// A tool call whose start came in with the older stretch is folded now, under a new key (`f<first part>`): the
	// old first entry is then a part of that row, so the row is the old first entry's place, not new content.
	const i = entries.findIndex((x) => x.key === previousFirstKey || (x.fold?.parts.some((p) => p.key === previousFirstKey) ?? false));
	return i > 0 ? i : 0;
}

/**
 * How many entries came in after the one that was last (IMM-3485), -1 when it is gone. Older history goes in at the
 * top but not always above the first entry: rows pinned to the stream's start (repository clones, mounts, a message
 * in flight from long ago) stay first, and counting from them read a whole older stretch as new arrivals.
 */
export function appendedCount(previousLastKey: string | undefined, entries: readonly { key: string; fold?: { parts: readonly { key: string }[] } }[]): number {
	if (previousLastKey === undefined) return -1;
	for (let i = entries.length - 1; i >= 0; i--) {
		const x = entries[i];
		if (x.key === previousLastKey || (x.fold?.parts.some((p) => p.key === previousLastKey) ?? false)) return entries.length - 1 - i;
	}
	return -1;
}

/**
 * Where to scroll so the reader keeps their place when `grew` px of content are added above them (IMM-2585).
 * The page's own scroll anchoring is off for the stream, so this is the one adjustment.
 */
export function keepPlace(top: number, before: number, after: number): number {
	return top + Math.max(0, after - before);
}

/** Smooth scrolling unless the reader asked the system for less motion. */
export function scrollBehavior(reducedMotion: boolean): ScrollBehavior {
	return reducedMotion ? 'auto' : 'smooth';
}

/**
 * The element that scrolls `node`'s content: its nearest scrollable ancestor, else the document's own scrolling
 * element (IMM-2590). Read from the page rather than assumed, so a layout that moves the scroll into a box
 * (IMM-2589) does not leave history paging restoring the wrong one.
 */
export function scrollContainerOf(node: Element | null): HTMLElement {
	for (let p = node?.parentElement ?? null; p && p !== document.body && p !== document.documentElement; p = p.parentElement) {
		const y = getComputedStyle(p).overflowY;
		if ((y === 'auto' || y === 'scroll' || y === 'overlay') && p.scrollHeight > p.clientHeight) return p;
	}
	return (document.scrollingElement ?? document.documentElement) as HTMLElement;
}

/** Scroll `container` to `top`, instantly: the page through the window, a box through its own scrollTop. */
export function scrollContainerTo(container: HTMLElement, top: number) {
	if (container === (document.scrollingElement ?? document.documentElement)) window.scrollTo({ top, behavior: 'instant' });
	else container.scrollTop = top;
}

/** The thing being scrolled: the page in the app, a fake in tests. */
export interface Scroller {
	metrics(): ScrollMetrics;
	scrollToBottom(behavior: ScrollBehavior): void;
	reducedMotion(): boolean;
	/** Run `cb` once layout has settled (next frame). Optional: a scroller without it only follows once. */
	afterLayout?(cb: () => void): void;
	/** Scroll to `top` at once. Optional: without it a resumed session starts at the top of what is shown. */
	scrollTo?(top: number): void;
}

/** The page scrolls (the composer is sticky within it), so the scroller is the document. */
export function pageScroller(): Scroller {
	return {
		metrics() {
			const e = document.scrollingElement ?? document.documentElement;
			return { top: e.scrollTop, client: e.clientHeight, height: e.scrollHeight };
		},
		scrollToBottom(behavior) {
			const e = document.scrollingElement ?? document.documentElement;
			window.scrollTo({ top: e.scrollHeight, behavior });
		},
		scrollTo(top) {
			window.scrollTo({ top, behavior: 'instant' });
		},
		afterLayout(cb) {
			// Reading scrollHeight already forced layout; this runs after the frame's other work (images, markdown) is queued.
			setTimeout(cb, 0);
		},
		reducedMotion() {
			return typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
		}
	};
}

export class StickToBottom {
	/** The reader is at the bottom: new entries are followed. */
	pinned = $state(true);
	/** Entries that arrived while the reader was scrolled up. */
	unseen = $state(0);
	private count = 0;
	// A smooth jump is on its way down: the scroll events on the way are not the reader leaving.
	private settling = false;
	private lastTop = 0;
	private lastHeight = 0;
	// The stream's own height at its last resize; 0 while it is hidden (the Files tab) or not yet measured.
	private streamHeight = 0;
	// When the reader last clicked or tapped inside the stream.
	private tappedAt = -Infinity;
	// The sticky comms area's height at its last measure; 0 until measured.
	private followHeight = 0;
	// After reset, until the reader scrolls: any growth of the stream (content laying out) re-pins to the bottom,
	// including the first measure, which is otherwise not growth (IMM-3478).
	private opening = false;
	private generation = 0;
	/** The first pin of a session has happened and layout has settled once: older history may be loaded. */
	settled = $state(false);

	constructor(private readonly scroller: Scroller) {}

	/** A new session was opened: start at its bottom, with nothing unseen. */
	reset(count: number) {
		this.count = count;
		this.pinned = true;
		this.unseen = 0;
		this.settling = false;
		this.streamHeight = 0;
		this.tappedAt = -Infinity;
		this.opening = true;
		this.settled = false;
		const gen = ++this.generation;
		this.follow();
		const done = () => {
			if (gen === this.generation) this.settled = true;
		};
		if (this.scroller.afterLayout) this.scroller.afterLayout(done);
		else done();
	}

	/**
	 * A kept session opened again where the reader left it, up the thread (IMM-3646): back at `top`, not pinned, so
	 * what came in since counts as unseen rather than pulling them down.
	 */
	resume(count: number, top: number) {
		this.count = count;
		this.pinned = false;
		this.unseen = 0;
		this.settling = false;
		this.streamHeight = 0;
		this.tappedAt = -Infinity;
		this.opening = false;
		this.settled = false;
		const gen = ++this.generation;
		this.scroller.scrollTo?.(top);
		this.remember();
		const done = () => {
			if (gen === this.generation) this.settled = true;
		};
		if (this.scroller.afterLayout) this.scroller.afterLayout(done);
		else done();
	}

	/**
	 * Scroll to the real bottom now, and once more after layout if the page grew meanwhile (wrapping text, several
	 * lines at once): the end is read from the page, never estimated from what was added (IMM-3478).
	 */
	private follow() {
		this.scroller.scrollToBottom('auto');
		this.remember();
		const height = this.lastHeight;
		this.scroller.afterLayout?.(() => {
			if (!this.pinned || this.settling) return;
			const m = this.scroller.metrics();
			// Only when the page grew since the scroll (layout settling): a page that did not is not ours to move.
			if (m.height > height && m.height - (m.top + m.client) > 1) {
				this.scroller.scrollToBottom('auto');
				this.remember();
			}
		});
	}

	private remember() {
		const m = this.scroller.metrics();
		this.lastTop = m.top;
		this.lastHeight = m.height;
	}

	/** The entry count after a poll or a filter change. Call after the DOM has the new entries. */
	entries(count: number, prepended = 0) {
		// Older history loaded at the top (IMM-2585) is not an arrival: it neither follows nor counts as unseen.
		const r = onEntryChange(this.pinned, this.count + prepended, count, this.unseen);
		this.count = count;
		this.unseen = r.unseen;
		if (r.follow) this.follow();
	}

	/** The reader clicked or tapped inside the stream (opening or closing a card): the growth that follows is theirs. */
	tapped(now = Date.now()) {
		this.tappedAt = now;
	}

	/**
	 * The stream changed height without a new entry: a reply streaming into its entry, a result filling in, an
	 * image loading (IMM-2569). Growth is followed while pinned, like a new entry. A height of 0 is the stream
	 * hidden under Files, and showing it again is not growth: the scroll it had is restored separately.
	 */
	resized(height: number, now = Date.now()) {
		const before = this.streamHeight;
		this.streamHeight = height;
		if (!this.pinned) return;
		if (this.opening ? height <= before : before <= 0 || height <= before) return;
		if (now - this.tappedAt <= TAP_GRACE_MS) {
			// The reader opened something: leave it in view. They stay pinned only if it still ends at the bottom.
			this.pinned = nearBottom(this.scroller.metrics());
			return;
		}
		this.settling = false;
		this.follow();
	}

	/**
	 * The sticky comms area under the stream changed height (IMM-2590): a waiting bar or an error line appeared. It
	 * sits over the bottom of the viewport, so growth covers the newest entries and nothing scrolls by itself; a
	 * pinned reader is taken to the bottom again. The first measure (0 to its height) is not growth.
	 */
	followResized(height: number) {
		const before = this.followHeight;
		this.followHeight = height;
		if (before <= 0 || height <= before || !this.pinned) return;
		this.follow();
	}

	/** A scroll event: the reader is pinned again when they reach the bottom, unpinned when they leave it. */
	scrolled() {
		const m = this.scroller.metrics();
		const up = m.top < this.lastTop && m.height >= this.lastHeight;
		this.lastTop = m.top;
		this.lastHeight = m.height;
		// Any upward scroll is the reader leaving: our own scrolls only ever go down. A shrinking page
		// that clamps the position (a body collapsed) is not the reader and is judged by distance below.
		if (up) {
			this.opening = false;
			this.pinned = false;
			this.settling = false;
			return;
		}
		const near = nearBottom(m);
		// Opening, before the reader acts: a scroll that did not go up but sits short of the bottom is the page growing
		// between our scroll and its event (markdown, code, images laying out), not the reader. Unpinning there left the
		// first open short of the bottom for good (IMM-3499): follow again instead.
		if (this.opening && this.pinned && !near) {
			this.follow();
			return;
		}
		if (this.settling) {
			if (near) this.settling = false;
			else return;
		}
		this.pinned = near;
		if (near) this.unseen = 0;
	}

	/** The reader took over (wheel, touch, key) while a jump was settling. */
	interrupted() {
		this.opening = false;
		this.settling = false;
	}

	/** The "Jump to latest" button. */
	jump() {
		this.pinned = true;
		this.unseen = 0;
		const behavior = scrollBehavior(this.scroller.reducedMotion());
		this.settling = behavior === 'smooth' && !nearBottom(this.scroller.metrics());
		this.scroller.scrollToBottom(behavior);
		this.remember();
	}
}

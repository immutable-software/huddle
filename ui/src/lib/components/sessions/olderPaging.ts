/**
 * A safety net on loading older history (IMM-3485), whatever keeps the sentinel in view: at most one load in flight,
 * a minimum interval between loads, and a growing interval while loads leave the reader exactly where they were with
 * the sentinel still showing (nothing on screen is moving, so loading on would walk the whole history). The reader
 * scrolling resets it. Pure state with an injectable clock, so it is tested without a page.
 */

/** The shortest time between two older-history loads, in ms. */
export const OLDER_MIN_INTERVAL_MS = 500;
/** The longest the interval grows to while loads keep leaving the scroll where it was, in ms. */
export const OLDER_MAX_INTERVAL_MS = 16_000;

export class OlderPaging {
	/** A load has started and not finished. */
	inFlight = false;
	private lastDone = -Infinity;
	private interval: number;

	constructor(
		private readonly now: () => number = () => Date.now(),
		private readonly min = OLDER_MIN_INTERVAL_MS,
		private readonly max = OLDER_MAX_INTERVAL_MS
	) {
		this.interval = min;
	}

	/** How long until a load may start: 0 now, Infinity while one is in flight. */
	wait(): number {
		if (this.inFlight) return Infinity;
		return Math.max(0, this.lastDone + this.interval - this.now());
	}

	/** The interval the next load waits for after the last one finished. */
	get currentInterval(): number {
		return this.interval;
	}

	/** Claim the one load slot. False when a load is already in flight. */
	start(): boolean {
		if (this.inFlight) return false;
		this.inFlight = true;
		return true;
	}

	/**
	 * A load finished. `stuck` is the sentinel still in view with the scroll where it was before the load: the next
	 * waits twice as long (up to the cap). Anything else goes back to the minimum.
	 */
	done(stuck: boolean) {
		this.inFlight = false;
		this.lastDone = this.now();
		this.interval = stuck ? Math.min(this.max, this.interval * 2) : this.min;
	}

	/** The reader scrolled: the back-off is theirs to end. The minimum interval still holds. */
	reset() {
		this.interval = this.min;
	}
}

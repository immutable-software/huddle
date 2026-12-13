/**
 * Group the sessions list by date (IMM-3130): each row goes to the bucket of its last activity, counted in calendar days
 * of the viewer's time zone. A row pinned (IMM-3300 wires the pins) goes to the PINNED group first, outside the dates.
 * The rows keep the order they came in (the list's sort), so each bucket is the sort inside it.
 */

export type DateBucket = 'pinned' | 'today' | 'yesterday' | 'previous7' | 'older';

/** The groups, top to bottom. */
export const DATE_BUCKETS: readonly DateBucket[] = ['pinned', 'today', 'yesterday', 'previous7', 'older'];

export const DATE_BUCKET_LABELS: Record<DateBucket, string> = {
	pinned: 'Pinned',
	today: 'Today',
	yesterday: 'Yesterday',
	previous7: 'Previous 7 days',
	older: 'Older'
};

export interface DateGroup<T> {
	bucket: DateBucket;
	label: string;
	rows: T[];
}

const DAY_MS = 86_400_000;

/** The viewer's time zone (IANA name), as the browser has it. */
export function localTimeZone(): string {
	return Intl.DateTimeFormat().resolvedOptions().timeZone;
}

/**
 * The calendar day of an instant in a time zone, as a whole number of days since 1970-01-01. Two instants are on the same
 * day when their numbers are equal; the day turns at local midnight of that zone.
 */
export function calendarDay(ms: number, timeZone: string): number {
	const parts = new Intl.DateTimeFormat('en-CA', { timeZone, year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(ms);
	const field = (type: string) => Number(parts.find((p) => p.type === type)?.value);
	return Date.UTC(field('year'), field('month') - 1, field('day')) / DAY_MS;
}

/**
 * The bucket of a last activity at `at` (epoch ms), seen from `now`, in `timeZone`: today, yesterday, previous7 (the
 * seven days before yesterday, 2 to 8 days back) or older. An activity in the future (clock skew) counts as today, and
 * an unknown one (NaN) as older.
 */
export function dateBucket(at: number, now: number, timeZone: string): Exclude<DateBucket, 'pinned'> {
	if (!Number.isFinite(at) || !Number.isFinite(now)) return 'older';
	const days = calendarDay(now, timeZone) - calendarDay(at, timeZone);
	if (days <= 0) return 'today';
	if (days === 1) return 'yesterday';
	if (days <= 8) return 'previous7';
	return 'older';
}

/**
 * Group `rows` by date. `at` gives a row's last activity in epoch ms; `pinned` (optional) puts a row in the PINNED group;
 * `timeZone` defaults to the viewer's. Empty buckets are left out, and the groups come in DATE_BUCKETS order.
 */
export function groupByDate<T>(
	rows: readonly T[],
	o: { now: number; at: (row: T) => number; pinned?: (row: T) => boolean; timeZone?: string }
): DateGroup<T>[] {
	const zone = o.timeZone ?? localTimeZone();
	const byBucket = new Map<DateBucket, T[]>();
	for (const row of rows) {
		const bucket = o.pinned?.(row) ? 'pinned' : dateBucket(o.at(row), o.now, zone);
		const list = byBucket.get(bucket);
		if (list) list.push(row);
		else byBucket.set(bucket, [row]);
	}
	return DATE_BUCKETS.filter((b) => byBucket.has(b)).map((bucket) => ({ bucket, label: DATE_BUCKET_LABELS[bucket], rows: byBucket.get(bucket)! }));
}

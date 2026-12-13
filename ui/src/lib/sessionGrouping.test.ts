import { describe, it, expect } from 'vitest';
import { calendarDay, dateBucket, groupByDate, DATE_BUCKET_LABELS } from './sessionGrouping';

// Instants are written in UTC; the zone decides the calendar day. On Dec 13 2026 New York is UTC-5 (EST), Tokyo UTC+9.
const NY = 'America/New_York';
const TOKYO = 'Asia/Tokyo';
const utc = (day: number, h = 0, m = 0, s = 0, ms = 0) => Date.UTC(2026, 11, day, h, m, s, ms);

describe('the calendar day of an instant', () => {
	it('turns at local midnight of the zone, not at UTC midnight', () => {
		// New York midnight of Dec 13 is 05:00 UTC; Tokyo midnight of Dec 13 is 15:00 UTC of Dec 12.
		expect(calendarDay(utc(13, 5) - 1, NY)).toBe(calendarDay(utc(12, 12), NY));
		expect(calendarDay(utc(13, 5), NY)).toBe(calendarDay(utc(13, 12), NY));
		expect(calendarDay(utc(12, 15) - 1, TOKYO)).toBe(calendarDay(utc(12, 1), TOKYO));
		expect(calendarDay(utc(12, 15), TOKYO)).toBe(calendarDay(utc(13, 1), TOKYO));
	});
});

describe('dateBucket', () => {
	// 10:00 on Dec 13 in New York.
	const now = utc(13, 15);

	it('puts an activity just before local midnight in yesterday, and just after it in today (New York)', () => {
		const midnight = utc(13, 5); // 00:00 EST, Dec 13
		expect(dateBucket(midnight - 1, now, NY)).toBe('yesterday');
		expect(dateBucket(midnight, now, NY)).toBe('today');
	});

	it('puts an activity just before local midnight in yesterday, and just after it in today (Tokyo)', () => {
		const midnight = utc(12, 15); // 00:00 JST, Dec 13
		const tokyoNow = utc(12, 16); // 01:00 JST, Dec 13
		expect(dateBucket(midnight - 1, tokyoNow, TOKYO)).toBe('yesterday');
		expect(dateBucket(midnight, tokyoNow, TOKYO)).toBe('today');
	});

	it('reads the same instant as a different day in each zone', () => {
		// 16:00 UTC on Dec 12 is 11:00 on Dec 12 in New York, and 01:00 on Dec 13 in Tokyo.
		const at = utc(12, 16);
		const nyNow = utc(13, 6); // 01:00 EST, Dec 13
		const tokyoNow = utc(13, 6); // 15:00 JST, Dec 13
		expect(dateBucket(at, nyNow, NY)).toBe('yesterday');
		expect(dateBucket(at, tokyoNow, TOKYO)).toBe('today');
	});

	it('counts the 7-day edge: 2 to 8 days back is previous 7, 9 days back is older', () => {
		expect(dateBucket(utc(11, 12), now, NY)).toBe('previous7'); // Dec 11, 2 days back
		expect(dateBucket(utc(5, 12), now, NY)).toBe('previous7'); // Dec 5, 8 days back
		expect(dateBucket(utc(5, 4, 59, 59, 999), now, NY)).toBe('older'); // the last moment of Dec 4, 9 days back
		expect(dateBucket(utc(6, 4, 59, 59, 999), now, NY)).toBe('previous7'); // the last moment of Dec 5, 8 days back
	});

	it('puts an activity of the same day in today, whatever the hour', () => {
		expect(dateBucket(utc(13, 5), now, NY)).toBe('today');
		expect(dateBucket(utc(13, 14, 59), now, NY)).toBe('today');
	});

	it('counts a future activity (clock skew) as today, and an unknown one as older', () => {
		expect(dateBucket(now + 3_600_000, now, NY)).toBe('today');
		expect(dateBucket(Number.NaN, now, NY)).toBe('older');
	});
});

describe('groupByDate', () => {
	type Row = { id: string; at: number; pinned?: boolean };
	const rows: Row[] = [
		{ id: 'old', at: utc(1, 12) },
		{ id: 'today-late', at: utc(13, 14) },
		{ id: 'week', at: utc(7, 12) },
		{ id: 'today-early', at: utc(13, 6) },
		{ id: 'yest', at: utc(12, 12) },
		{ id: 'pin-old', at: utc(1, 12), pinned: true },
		{ id: 'today-2', at: utc(13, 9) }
	];
	const now = utc(13, 15);
	const group = (o: { pinned?: (r: Row) => boolean } = { pinned: (r: Row) => !!r.pinned }) => groupByDate<Row>(rows, { now, timeZone: NY, at: (r) => r.at, ...o });

	it('buckets rows in TODAY, YESTERDAY, PREVIOUS 7 DAYS, OLDER, keeping the input order inside each', () => {
		const groups = group({});
		expect(groups.map((g) => [g.bucket, g.label])).toEqual([
			['today', DATE_BUCKET_LABELS.today],
			['yesterday', DATE_BUCKET_LABELS.yesterday],
			['previous7', DATE_BUCKET_LABELS.previous7],
			['older', DATE_BUCKET_LABELS.older]
		]);
		expect(groups[0].rows.map((r) => r.id)).toEqual(['today-late', 'today-early', 'today-2']);
		expect(groups[1].rows.map((r) => r.id)).toEqual(['yest']);
		expect(groups[2].rows.map((r) => r.id)).toEqual(['week']);
		expect(groups[3].rows.map((r) => r.id)).toEqual(['old', 'pin-old']);
	});

	it('puts pinned rows in a PINNED group first, outside the date buckets', () => {
		const groups = group();
		expect(groups[0].bucket).toBe('pinned');
		expect(groups[0].label).toBe('Pinned');
		expect(groups[0].rows.map((r) => r.id)).toEqual(['pin-old']);
		expect(groups.find((g) => g.bucket === 'older')!.rows.map((r) => r.id)).toEqual(['old']);
	});

	it('leaves out empty buckets', () => {
		const one = groupByDate([{ at: utc(13, 6) }], { now, timeZone: NY, at: (r) => r.at });
		expect(one.map((g) => g.bucket)).toEqual(['today']);
		expect(groupByDate([] as { at: number }[], { now, timeZone: NY, at: (r) => r.at })).toEqual([]);
	});

	it('uses the viewer time zone when none is given', () => {
		const groups = groupByDate(rows, { now, at: (r) => r.at });
		expect(groups.flatMap((g) => g.rows)).toHaveLength(rows.length);
	});
});

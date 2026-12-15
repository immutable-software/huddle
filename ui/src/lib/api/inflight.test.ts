import { describe, expect, it } from 'vitest';
import { inFlightCount, shared } from './inflight';

// IMM-3388: concurrent identical reads share one request.
describe('shared in-flight reads', () => {
	const deferred = <T>() => {
		let resolve!: (v: T) => void;
		let reject!: (e: unknown) => void;
		const promise = new Promise<T>((a, b) => ((resolve = a), (reject = b)));
		return { promise, resolve, reject };
	};

	it('runs one request for concurrent callers of a key, and gives each its own copy of an array', async () => {
		let runs = 0;
		const d = deferred<number[]>();
		const run = () => (runs++, d.promise);
		const a = shared('k', run);
		const b = shared('k', run);
		const c = shared('other', () => (runs++, Promise.resolve([9])));
		d.resolve([1, 2]);
		const [ra, rb, rc] = await Promise.all([a, b, c]);
		expect(runs).toBe(2);
		expect(ra).toEqual([1, 2]);
		expect(rb).toEqual([1, 2]);
		expect(ra).not.toBe(rb);
		expect(rc).toEqual([9]);
		expect(inFlightCount()).toBe(0);
	});

	it('asks again once the request has finished: it is not a cache', async () => {
		let runs = 0;
		await shared('k', async () => (runs++, 1));
		await shared('k', async () => (runs++, 1));
		expect(runs).toBe(2);
	});

	it('aborts the request only when every caller has aborted', async () => {
		const d = deferred<string>();
		let inner: AbortSignal | undefined;
		const run = (s: AbortSignal) => ((inner = s), d.promise);
		const one = new AbortController();
		const two = new AbortController();
		const a = shared('k', run, one.signal);
		const b = shared('k', run, two.signal);
		one.abort();
		await expect(a).rejects.toMatchObject({ name: 'AbortError' });
		expect(inner?.aborted).toBe(false);
		two.abort();
		await expect(b).rejects.toMatchObject({ name: 'AbortError' });
		expect(inner?.aborted).toBe(true);
		expect(inFlightCount()).toBe(0);
	});

	it('hands a failure to every caller', async () => {
		const d = deferred<string>();
		const a = shared('k', () => d.promise);
		const b = shared('k', () => d.promise);
		d.reject(new Error('boom'));
		await expect(a).rejects.toThrow('boom');
		await expect(b).rejects.toThrow('boom');
	});
});

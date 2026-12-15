/**
 * Concurrent identical reads share one request (IMM-3388). The sessions list and the side menu's list both read
 * GET /api/v1/activity with the same query on every listing signal; each read the same rows, twice.
 *
 * `shared(key, run, signal)` runs `run` once for every caller that asks for `key` while it is in flight, and hands
 * each its own copy of the answer's top level (an array is copied, so one caller's sort is not another's). A caller
 * that aborts gets an AbortError at once; the request itself is aborted only when every caller has, so one caller's
 * abort never fails another's read. A finished request is forgotten: this is not a cache, the next read asks again.
 */
type Entry = { promise: Promise<unknown>; controller: AbortController; callers: number };

const inFlight = new Map<string, Entry>();

function abortError(): Error {
	return typeof DOMException !== 'undefined' ? new DOMException('The operation was aborted.', 'AbortError') : Object.assign(new Error('aborted'), { name: 'AbortError' });
}

const copy = <T>(v: T): T => (Array.isArray(v) ? ([...v] as T) : v);

export function shared<T>(key: string, run: (signal: AbortSignal) => Promise<T>, signal?: AbortSignal): Promise<T> {
	if (signal?.aborted) return Promise.reject(abortError());
	let entry = inFlight.get(key);
	if (!entry) {
		const controller = new AbortController();
		const e: Entry = { controller, callers: 0, promise: Promise.resolve() };
		e.promise = run(controller.signal).finally(() => {
			if (inFlight.get(key) === e) inFlight.delete(key);
		});
		// The shared promise's own rejection is each caller's to handle; this keeps it from counting as unhandled.
		e.promise.catch(() => {});
		inFlight.set(key, e);
		entry = e;
	}
	const e = entry;
	e.callers++;
	return new Promise<T>((resolve, reject) => {
		let done = false;
		const onAbort = () => {
			if (done) return;
			done = true;
			reject(abortError());
			if (--e.callers === 0) {
				if (inFlight.get(key) === e) inFlight.delete(key);
				e.controller.abort();
			}
		};
		signal?.addEventListener('abort', onAbort, { once: true });
		e.promise.then(
			(v) => {
				if (done) return;
				done = true;
				signal?.removeEventListener('abort', onAbort);
				e.callers--;
				resolve(copy(v as T));
			},
			(err) => {
				if (done) return;
				done = true;
				signal?.removeEventListener('abort', onAbort);
				e.callers--;
				reject(err);
			}
		);
	});
}

/** How many reads are in flight; for tests. */
export function inFlightCount(): number {
	return inFlight.size;
}

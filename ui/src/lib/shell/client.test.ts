import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { BACKOFF_MS, MAX_INPUT_FRAME, ShellClient, SHELLS_OFF_REASON, shellPath, shellSocketURL, type ShellStatus, type SocketLike } from './client';

class FakeSocket implements SocketLike {
	static all: FakeSocket[] = [];
	binaryType = 'blob';
	readyState = 0;
	sent: (string | Uint8Array)[] = [];
	closed: { code?: number; reason?: string } | null = null;
	onopen: SocketLike['onopen'] = null;
	onmessage: SocketLike['onmessage'] = null;
	onclose: SocketLike['onclose'] = null;
	onerror: SocketLike['onerror'] = null;
	constructor(public url: string) {
		FakeSocket.all.push(this);
	}
	send(d: string | ArrayBufferLike | ArrayBufferView) {
		this.sent.push(typeof d === 'string' ? d : (d as Uint8Array));
	}
	close(code?: number, reason?: string) {
		this.closed = { code, reason };
		this.readyState = 3;
	}
	open() {
		this.readyState = 1;
		this.onopen?.({});
	}
	recv(data: unknown) {
		this.onmessage?.({ data });
	}
	status(o: object) {
		this.recv(JSON.stringify({ type: 'status', ...o }));
	}
	drop(code = 1006, reason = '') {
		this.readyState = 3;
		this.onclose?.({ code, reason });
	}
	json() {
		return this.sent.filter((s): s is string => typeof s === 'string').map((s) => JSON.parse(s));
	}
}

function fakeTerm() {
	const cbs: (() => void)[] = [];
	return {
		cbs,
		written: [] as Uint8Array[],
		resets: 0,
		write(d: Uint8Array, cb?: () => void) {
			this.written.push(d);
			if (cb) cbs.push(cb);
		},
		reset() {
			this.resets++;
		},
		flush() {
			cbs.splice(0).forEach((c) => c());
		}
	};
}

function setup(extra: object = {}) {
	const term = fakeTerm();
	const statuses: ShellStatus[] = [];
	const c = new ShellClient({ url: 'wss://h/x', term, onStatus: (s) => statuses.push(s), createSocket: (u) => new FakeSocket(u), unavailable: async () => false, highWater: 100, lowWater: 40, ...extra });
	c.connect();
	const sock = () => FakeSocket.all[FakeSocket.all.length - 1];
	return { c, term, statuses, sock };
}
const bytes = (n: number) => new Uint8Array(n).fill(65).buffer;

beforeEach(() => {
	vi.useFakeTimers();
	FakeSocket.all = [];
});
afterEach(() => vi.useRealTimers());

describe('paths', () => {
	it('keeps the browser WebSocket path in one place and turns it into a ws URL', () => {
		expect(shellPath('p 1', 's1')).toBe('/api/v1/projects/p%201/sessions/s1/shell');
		expect(shellSocketURL('/api/v1/x', 'https://huddle.test/?a=1')).toBe('wss://huddle.test/api/v1/x');
		expect(shellSocketURL('/api/v1/x', 'http://localhost:5173/')).toBe('ws://localhost:5173/api/v1/x');
	});
});

describe('frames and status', () => {
	it('asks for binary frames, goes connecting, starting, ready, and clears the screen for the replay', () => {
		const { statuses, sock, term } = setup();
		expect(sock().binaryType).toBe('arraybuffer');
		sock().open();
		sock().status({ state: 'ready' });
		expect(statuses.map((s) => s.state)).toEqual(['connecting', 'starting', 'ready']);
		expect(term.resets).toBe(1);
	});

	it('sends input as binary UTF-8 frames, split at 64 KiB, and nothing before ready', () => {
		const { c, sock } = setup();
		sock().open();
		c.input('early');
		expect(sock().sent).toEqual([]);
		sock().status({ state: 'ready' });
		c.input('héllo');
		const f = sock().sent[0] as Uint8Array;
		expect(f).toBeInstanceOf(Uint8Array);
		expect(new TextDecoder().decode(f)).toBe('héllo');
		c.input('a'.repeat(MAX_INPUT_FRAME + 10));
		expect(sock().sent.slice(1).map((x) => (x as Uint8Array).length)).toEqual([MAX_INPUT_FRAME, 10]);
	});

	it('writes binary output to the terminal', () => {
		const { sock, term } = setup();
		sock().open();
		sock().status({ state: 'ready' });
		sock().recv(new Uint8Array([104, 105]).buffer);
		expect(Array.from(term.written[0])).toEqual([104, 105]);
	});

	it('sends the size on ready and on each resize, and remembers one given early', () => {
		const { c, sock } = setup();
		c.resize(100, 30);
		sock().open();
		expect(sock().json()).toEqual([]);
		sock().status({ state: 'ready' });
		expect(sock().json()).toEqual([{ type: 'resize', cols: 100, rows: 30 }]);
		c.resize(120, 40);
		expect(sock().json().at(-1)).toEqual({ type: 'resize', cols: 120, rows: 40 });
	});

	it('pings every 25 seconds while open', () => {
		const { sock } = setup();
		sock().open();
		vi.advanceTimersByTime(50_000);
		expect(sock().json().filter((m) => m.type === 'ping')).toHaveLength(2);
	});

	it('ignores pong and malformed text', () => {
		const { statuses, sock } = setup();
		sock().open();
		const n = statuses.length;
		sock().recv('{"type":"pong"}');
		sock().recv('not json');
		expect(statuses.length).toBe(n);
	});

	it('does not reconnect after a closed status, and reports its reason and exit code', () => {
		const { statuses, sock } = setup();
		sock().open();
		sock().status({ state: 'ready' });
		sock().status({ state: 'closed', reason: 'exited', code: 3 });
		sock().drop(1000);
		vi.advanceTimersByTime(60_000);
		expect(FakeSocket.all).toHaveLength(1);
		expect(statuses.at(-1)).toEqual({ state: 'closed', reason: 'exited', code: 3 });
	});
});

describe('flow control on xterm write callbacks', () => {
	it('pauses at the high watermark and resumes once the writes drain below the low one', () => {
		const { sock, term } = setup();
		sock().open();
		sock().status({ state: 'ready' });
		sock().recv(bytes(60));
		expect(sock().json().some((m) => m.type === 'pause')).toBe(false);
		sock().recv(bytes(60));
		expect(sock().json().filter((m) => m.type === 'pause')).toHaveLength(1);
		sock().recv(bytes(10));
		expect(sock().json().filter((m) => m.type === 'pause')).toHaveLength(1);
		term.cbs.shift()!(); // 130 -> 70, still above low
		expect(sock().json().some((m) => m.type === 'resume')).toBe(false);
		term.cbs.shift()!(); // 70 -> 10
		expect(sock().json().filter((m) => m.type === 'resume')).toHaveLength(1);
		term.flush();
		expect(sock().json().filter((m) => m.type === 'resume')).toHaveLength(1);
	});
});

describe('reconnect', () => {
	it('retries with the design backoff (1, 2, 4, 8, 15 s, then 15 s) and resets after ready', () => {
		const { statuses, sock } = setup();
		sock().open();
		sock().status({ state: 'ready' });
		sock().drop();
		expect(statuses.at(-1)?.state).toBe('reconnecting');
		for (const [i, d] of [...BACKOFF_MS, 15000].entries()) {
			const n = FakeSocket.all.length;
			vi.advanceTimersByTime(d - 1);
			expect(FakeSocket.all).toHaveLength(n);
			vi.advanceTimersByTime(1);
			expect(FakeSocket.all).toHaveLength(n + 1);
			if (i < BACKOFF_MS.length) sock().drop(); // never became ready
		}
		sock().open();
		sock().status({ state: 'ready' });
		sock().drop();
		const n = FakeSocket.all.length;
		vi.advanceTimersByTime(1000);
		expect(FakeSocket.all).toHaveLength(n + 1);
	});

	it('clears the screen and sends the size again on the new attach', () => {
		const { c, sock, term } = setup();
		c.resize(90, 20);
		sock().open();
		sock().status({ state: 'ready' });
		sock().drop();
		vi.advanceTimersByTime(1000);
		sock().open();
		sock().status({ state: 'ready' });
		expect(term.resets).toBe(2);
		expect(sock().json()).toEqual([{ type: 'resize', cols: 90, rows: 20 }]);
	});

	it('does not retry a refusal (1008), and gives up after the attempt limit', () => {
		const a = setup();
		a.sock().drop(1008, 'forbidden');
		vi.advanceTimersByTime(60_000);
		expect(FakeSocket.all).toHaveLength(1);
		expect(a.statuses.at(-1)).toEqual({ state: 'closed', reason: 'forbidden' });

		FakeSocket.all = [];
		const b = setup({ maxAttempts: 2 });
		for (let i = 0; i < 3; i++) {
			b.sock().drop();
			vi.advanceTimersByTime(20_000);
		}
		expect(FakeSocket.all).toHaveLength(3);
		expect(b.statuses.at(-1)).toEqual({ state: 'closed', reason: 'unreachable' });
	});

	it('close() stops it for good, and restart() connects again', () => {
		const { c, sock, statuses } = setup();
		sock().open();
		sock().status({ state: 'ready' });
		const first = sock();
		c.close();
		expect(first.closed?.reason).toBe('client');
		first.drop(1000);
		vi.advanceTimersByTime(60_000);
		expect(FakeSocket.all).toHaveLength(1);
		expect(statuses.at(-1)).toEqual({ state: 'closed', reason: 'client' });
		c.restart();
		expect(FakeSocket.all).toHaveLength(2);
		expect(statuses.at(-1)?.state).toBe('connecting');
	});
});

// IMM-3489: a server with shells off answers 404 before any upgrade; the browser sees close 1006.
describe('shells not enabled on the server', () => {
	it('ends closed with the reason and stops retrying when the probe says unavailable', async () => {
		const unavailable = vi.fn(async () => true);
		const { statuses, sock } = setup({ unavailable });
		sock().drop();
		await vi.advanceTimersByTimeAsync(0);
		expect(unavailable).toHaveBeenCalledTimes(1);
		expect(statuses[statuses.length - 1]).toEqual({ state: 'closed', reason: SHELLS_OFF_REASON });
		await vi.advanceTimersByTimeAsync(60000);
		expect(FakeSocket.all).toHaveLength(1);
	});

	it('keeps retrying when the probe says the shell exists, and probes only once', async () => {
		const unavailable = vi.fn(async () => false);
		const { sock } = setup({ unavailable });
		sock().drop();
		await vi.advanceTimersByTimeAsync(BACKOFF_MS[0]);
		sock().drop();
		await vi.advanceTimersByTimeAsync(BACKOFF_MS[1]);
		expect(FakeSocket.all.length).toBeGreaterThanOrEqual(3);
		expect(unavailable).toHaveBeenCalledTimes(1);
	});

	it('does not probe a connection that opened', async () => {
		const unavailable = vi.fn(async () => true);
		const { sock } = setup({ unavailable });
		sock().open();
		sock().drop();
		await vi.advanceTimersByTimeAsync(0);
		expect(unavailable).not.toHaveBeenCalled();
	});
});

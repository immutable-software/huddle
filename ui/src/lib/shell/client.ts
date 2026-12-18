// The session shell's protocol client (IMM-3408). It speaks the wire protocol of docs/session-shell-server.md through
// the API's relay: binary frames carry terminal bytes both ways; text frames carry JSON control (`resize`, `pause`,
// `resume`, `ping` up; `status`, `pong` down). The terminal and the WebSocket are injected, so the unit tests drive it
// with fakes and the component only wires xterm.js to it.

/** The one place the browser WebSocket path lives (docs/design/session-shell.md, section 2). */
export function shellPath(projectID: string, sessionID: string): string {
	return `/api/v1/projects/${encodeURIComponent(projectID)}/sessions/${encodeURIComponent(sessionID)}/shell`;
}

/** The ws(s) URL of a path on the page's own origin. */
export function shellSocketURL(path: string, base: string = location.href): string {
	const u = new URL(path, base);
	u.protocol = u.protocol === 'https:' ? 'wss:' : 'ws:';
	return u.toString();
}

export type ShellState = 'connecting' | 'starting' | 'ready' | 'reconnecting' | 'closed';
export type ShellStatus = { state: ShellState; reason?: string; code?: number };

/** What the client needs of a WebSocket (the browser's satisfies it). */
export interface SocketLike {
	binaryType: string;
	readyState: number;
	send(data: string | ArrayBufferLike | ArrayBufferView): void;
	close(code?: number, reason?: string): void;
	onopen: ((e: unknown) => void) | null;
	onmessage: ((e: { data: unknown }) => void) | null;
	onclose: ((e: { code: number; reason?: string }) => void) | null;
	onerror: ((e: unknown) => void) | null;
}

/** What the client needs of the terminal: xterm.js's `write(data, callback)` and a reset for a replay. */
export interface TerminalLike {
	write(data: Uint8Array, callback?: () => void): void;
	reset(): void;
}

export interface ShellOptions {
	url: string;
	term: TerminalLike;
	onStatus: (s: ShellStatus) => void;
	createSocket?: (url: string) => SocketLike;
	/** Reconnect delays in ms; the last repeats. Design: 1, 2, 4, up to 15 seconds. */
	backoff?: number[];
	/** Give up after this many failed attempts in a row (never reached `ready`). */
	maxAttempts?: number;
	/** Bytes written to the terminal but not yet parsed above which the PTY is paused, and below which it resumes. */
	highWater?: number;
	lowWater?: number;
	pingMs?: number;
	/**
	 * IMM-3489: asked once, after the first socket closes without ever opening (a pre-upgrade HTTP error reaches the
	 * browser as close 1006 with no detail). True means the server answered that shells are not enabled; the default is a
	 * plain GET of the same path (the route answers 404 before any upgrade, and a request without Upgrade headers never
	 * reaches the shell).
	 */
	unavailable?: () => Promise<boolean>;
}

/** The reason shown when the server has session shells off. */
export const SHELLS_OFF_REASON = 'Shells are not enabled on this server';

export const BACKOFF_MS = [1000, 2000, 4000, 8000, 15000];
export const HIGH_WATER = 256 * 1024;
export const LOW_WATER = 64 * 1024;
/** The server refuses an input frame over 64 KiB (1009). */
export const MAX_INPUT_FRAME = 64 * 1024;
const OPEN = 1;

export class ShellClient {
	private opts: Required<Omit<ShellOptions, 'createSocket' | 'unavailable'>> & { createSocket: (url: string) => SocketLike };
	private sock: SocketLike | null = null;
	private timer: ReturnType<typeof setTimeout> | null = null;
	private pinger: ReturnType<typeof setInterval> | null = null;
	private attempts = 0;
	private pending = 0;
	private paused = false;
	private ready = false;
	private opened = false;
	private probed = false;
	private done = false;
	private size: { cols: number; rows: number } | null = null;
	private enc = new TextEncoder();
	private unavailableCheck: () => Promise<boolean>;
	status: ShellStatus = { state: 'connecting' };

	constructor(o: ShellOptions) {
		this.unavailableCheck = o.unavailable ?? (async () => {
			const u = new URL(o.url);
			u.protocol = u.protocol === 'wss:' ? 'https:' : 'http:';
			const r = await fetch(u.toString(), { credentials: 'same-origin' });
			return r.status === 404;
		});
		this.opts = {
			backoff: BACKOFF_MS,
			maxAttempts: 30,
			highWater: HIGH_WATER,
			lowWater: LOW_WATER,
			pingMs: 25000,
			createSocket: (url) => new WebSocket(url) as unknown as SocketLike,
			...o
		} as typeof this.opts;
	}

	connect(): void {
		if (this.done) return;
		this.clearTimer();
		const s = this.opts.createSocket(this.opts.url);
		s.binaryType = 'arraybuffer';
		this.sock = s;
		this.ready = false;
		this.set({ state: this.attempts > 0 ? 'reconnecting' : 'connecting' });
		s.onopen = () => {
			if (this.sock !== s) return;
			this.opened = true;
			this.pinger = setInterval(() => this.control({ type: 'ping' }), this.opts.pingMs);
			this.set({ state: 'starting' });
		};
		s.onmessage = (e) => {
			if (this.sock === s) this.onMessage(e.data);
		};
		s.onclose = (e) => {
			if (this.sock === s) this.onClose(e);
		};
		s.onerror = () => {};
	}

	/** Terminal input (xterm's onData string). Dropped while no shell is attached. */
	input(data: string): void {
		if (!this.sock || this.sock.readyState !== OPEN || !this.ready) return;
		const bytes = this.enc.encode(data);
		for (let i = 0; i < bytes.length; i += MAX_INPUT_FRAME) this.sock.send(bytes.subarray(i, i + MAX_INPUT_FRAME));
	}

	/** The terminal's size; sent now when attached, and again after every reattach. */
	resize(cols: number, rows: number): void {
		this.size = { cols, rows };
		if (this.ready) this.sendSize();
	}

	/** Ends the shell from this side: no reconnect. The server decides what happens to the pod. */
	close(): void {
		if (this.done) return;
		this.done = true;
		this.teardown();
		this.sock?.close(1000, 'client');
		this.sock = null;
		this.set({ state: 'closed', reason: 'client' });
	}

	/** Starts again after a closed status. */
	restart(): void {
		this.teardown();
		this.sock?.close(1000, 'restart');
		this.sock = null;
		this.done = false;
		this.attempts = 0;
		this.opened = false;
		this.probed = false;
		this.connect();
	}

	private onMessage(data: unknown): void {
		if (typeof data === 'string') {
			let m: { type?: string; state?: string; reason?: string; code?: number };
			try {
				m = JSON.parse(data);
			} catch {
				return;
			}
			if (m.type === 'status') this.onServerStatus(m);
			return;
		}
		const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength) : null;
		if (!bytes) return;
		this.pending += bytes.length;
		this.opts.term.write(bytes, () => {
			this.pending -= bytes.length;
			if (this.paused && this.pending <= this.opts.lowWater) {
				this.paused = false;
				this.control({ type: 'resume' });
			}
		});
		if (!this.paused && this.pending >= this.opts.highWater) {
			this.paused = true;
			this.control({ type: 'pause' });
		}
	}

	private onServerStatus(m: { state?: string; reason?: string; code?: number }): void {
		if (m.state === 'ready') {
			// The server replays its ring on every attach: start from a clean screen so it is not doubled.
			this.opts.term.reset();
			this.ready = true;
			this.attempts = 0;
			this.set({ state: 'ready' });
			this.sendSize();
		} else if (m.state === 'starting') {
			this.set({ state: 'starting' });
		} else if (m.state === 'closed') {
			this.done = true;
			this.teardown();
			this.set({ state: 'closed', reason: m.reason, code: m.code });
			this.sock?.close(1000);
			this.sock = null;
		}
	}

	private onClose(e: { code: number; reason?: string }): void {
		this.teardown();
		this.sock = null;
		if (this.done) return;
		// 1008 and 4xxx: the API refused (no permission, revoked); retrying cannot help.
		if (e.code === 1008 || (e.code >= 4000 && e.code < 5000)) {
			this.done = true;
			this.set({ state: 'closed', reason: e.reason || 'refused' });
			return;
		}
		if (!this.opened && !this.probed && this.attempts === 0) {
			// Never opened: ask once, alongside the first retry, whether the server has shells at all.
			this.probed = true;
			void this.probe();
		}
		this.retry();
	}

	private async probe(): Promise<void> {
		let off = false;
		try {
			off = await this.unavailableCheck();
		} catch {
			// Unreachable: an ordinary dropped connection, the retries go on.
		}
		if (!off || this.done || this.status.state === 'ready') return;
		this.done = true;
		this.teardown();
		this.sock?.close(1000, 'unavailable');
		this.sock = null;
		this.set({ state: 'closed', reason: SHELLS_OFF_REASON });
	}

	private retry(): void {
		this.attempts++;
		if (this.attempts > this.opts.maxAttempts) {
			this.done = true;
			this.set({ state: 'closed', reason: 'unreachable' });
			return;
		}
		const b = this.opts.backoff;
		const delay = b[Math.min(this.attempts - 1, b.length - 1)];
		this.set({ state: 'reconnecting' });
		this.timer = setTimeout(() => this.connect(), delay);
	}

	private sendSize(): void {
		if (this.size) this.control({ type: 'resize', ...this.size });
	}

	private control(m: object): void {
		if (this.sock && this.sock.readyState === OPEN) this.sock.send(JSON.stringify(m));
	}

	private teardown(): void {
		this.clearTimer();
		if (this.pinger) clearInterval(this.pinger);
		this.pinger = null;
		this.ready = false;
		this.paused = false;
		this.pending = 0;
	}

	private clearTimer(): void {
		if (this.timer) clearTimeout(this.timer);
		this.timer = null;
	}

	private set(s: ShellStatus): void {
		this.status = s;
		this.opts.onStatus(s);
	}

}

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { getSession, listSessionEvents, listSessionEventsBefore, listSessionPage, listRequests, getMySettings, type Session } from '$lib/api';
import { SessionController } from './sessionController.svelte';
import SessionThread from './SessionThread.svelte';
import { OlderPaging, OLDER_MAX_INTERVAL_MS, OLDER_MIN_INTERVAL_MS } from './olderPaging';

vi.mock('$lib/api', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api')>();
	return {
		...original,
		listSessionPage: vi.fn(),
		listProjectProviders: vi.fn(),
		getSession: vi.fn(),
		listSessionEvents: vi.fn(),
		listSessionEventsBefore: vi.fn(),
		listRequests: vi.fn(),
		getMySettings: vi.fn()
	};
});
// Files and the shell stand in: what matters here is that the stream is hidden under them.
vi.mock('$lib/components/ProjectFiles.svelte', async () => ({ default: (await import('$lib/testing/Marker.svelte')).default }));
vi.mock('$lib/components/SessionShell.svelte', async () => ({ default: (await import('$lib/testing/Marker.svelte')).default }));

const getMock = vi.mocked(getSession);
const forwardMock = vi.mocked(listSessionEvents);
const beforeMock = vi.mocked(listSessionEventsBefore);

const conv = { id: 'c-1', title: 'T', status: 'idle', provider_name: 'Kit', model: 'm', updated_at: '2026-01-01T00:00:00Z' } as unknown as Session;
const ev = (seq: number) => ({ seq, kind: 'message', received_at: '2026-01-01T00:00:00Z', event: { agent_event: { message: { text: `reply ${seq}` } } } });
const evs = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => ev(from + i));
const projectFiles = { projectID: 'p', slug: 'p', organization: 'o', sessionID: 'c-1' };

// The page: the stream is 1000px tall in a 100px window; hidden, the page is only the window tall, and the browser
// clamps the scroll to what is left (the top). That clamp is what lost Main's place.
let scrollTop = 0;
let observed: { top: number }[] = [];
type Obs = { cb: (hits: { isIntersecting: boolean }[]) => void; disconnected: boolean; target: Element | null };
let observers: Obs[] = [];
const el = document.documentElement;
const streamShown = () => !(document.querySelector('[data-testid="session-chat"]') as HTMLElement | null)?.hidden;
const height = () => (streamShown() ? 1000 : 100);

beforeEach(() => {
	vi.useFakeTimers();
	for (const m of [getMock, forwardMock, beforeMock]) m.mockReset();
	vi.mocked(listSessionPage).mockResolvedValue({ sessions: [] } as never);
	vi.mocked(listRequests).mockResolvedValue({ requests: [], truncated: false });
	vi.mocked(getMySettings).mockResolvedValue({ display: { messages: true, thoughts: true, tool_uses: true, hooks: true }, updated_at: null } as never);
	forwardMock.mockResolvedValue({ events: [], next_after_seq: 0 } as never);
	scrollTop = 0;
	observed = [];
	observers = [];
	vi.stubGlobal(
		'IntersectionObserver',
		class {
			o: Obs;
			constructor(cb: Obs['cb']) {
				this.o = { cb, disconnected: false, target: null };
				observers.push(this.o);
			}
			observe(t: Element) {
				this.o.target = t;
				observed.push({ top: el.scrollTop });
			}
			unobserve() {}
			disconnect() {
				this.o.disconnected = true;
			}
		}
	);
	Object.defineProperty(el, 'scrollHeight', { configurable: true, get: height });
	Object.defineProperty(el, 'clientHeight', { configurable: true, get: () => 100 });
	Object.defineProperty(el, 'scrollTop', { configurable: true, get: () => Math.max(0, Math.min(scrollTop, height() - 100)), set: (v) => (scrollTop = v) });
	Object.defineProperty(document, 'scrollingElement', { configurable: true, get: () => el });
	window.scrollTo = ((o: ScrollToOptions) => {
		if (typeof o.top === 'number') scrollTop = o.top;
	}) as never;
});

afterEach(() => {
	cleanup();
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

const live = () => observers.filter((o) => !o.disconnected && o.target);

async function openThread() {
	getMock.mockResolvedValue({ session: { ...conv, last_seq: 40 }, messages: [], view: null } as never);
	beforeMock.mockResolvedValueOnce({ events: evs(31, 40), next_after_seq: 40, has_more: false, has_older: true } as never);
	const ctrl = new SessionController('p');
	ctrl.openSession(conv);
	await vi.advanceTimersByTimeAsync(0);
	const view = render(SessionThread, { ctrl, s: ctrl.session!, tab: 'chat', projectFiles });
	await vi.advanceTimersByTimeAsync(0);
	beforeMock.mockClear();
	return { ctrl, view };
}

describe('returning to Main from Files or the shell (IMM-3485)', () => {
	it.each(['files', 'shell'] as const)('puts back the place Main was scrolled to after %s, and loads no older page', async (away) => {
		const { ctrl, view } = await openThread();
		// The reader scrolls up the stream.
		scrollTop = 400;
		await fireEvent.scroll(window);
		await view.rerender({ tab: away });
		await vi.advanceTimersByTimeAsync(0);
		expect(el.scrollTop).toBe(0);
		// Hidden, the sentinel is not observed: the clamped top is not the reader reaching it.
		expect(live()).toHaveLength(0);
		await fireEvent.scroll(window);
		observed = [];
		await view.rerender({ tab: 'chat' });
		await vi.advanceTimersByTimeAsync(0);
		await vi.advanceTimersByTimeAsync(0);
		expect(el.scrollTop).toBe(400);
		// Re-armed only after the restore, never at the top.
		expect(observed.length).toBeGreaterThan(0);
		expect(observed.every((o) => o.top === 400)).toBe(true);
		expect(beforeMock).not.toHaveBeenCalled();
		ctrl.destroy();
	});

	it.each(['files', 'shell'] as const)('returns to the bottom after %s when Main was pinned there', async (away) => {
		const { ctrl, view } = await openThread();
		expect(el.scrollTop).toBe(900);
		await view.rerender({ tab: away });
		await vi.advanceTimersByTimeAsync(0);
		await fireEvent.scroll(window);
		observed = [];
		await view.rerender({ tab: 'chat' });
		await vi.advanceTimersByTimeAsync(0);
		await vi.advanceTimersByTimeAsync(0);
		expect(el.scrollTop).toBe(900);
		expect(observed.every((o) => o.top === 900)).toBe(true);
		expect(beforeMock).not.toHaveBeenCalled();
		expect(screen.queryByRole('button', { name: /Jump to latest/ })).toBeNull();
		ctrl.destroy();
	});
});

describe('older-history loading is rate limited (IMM-3485)', () => {
	it('backs off when the sentinel stays in view and loads leave the scroll where it was', async () => {
		const { ctrl } = await openThread();
		// Every stretch has something new, but nothing on the page moves (the bug's state).
		let next = 30;
		beforeMock.mockImplementation((async () => {
			const seq = next--;
			return { events: [ev(seq)], next_after_seq: seq, has_more: false, has_older: true };
		}) as never);
		// The sentinel is in view every time it is observed.
		const fire = () => {
			for (const o of live()) o.cb([{ isIntersecting: true }]);
		};
		fire();
		for (let t = 0; t < 10_000; t += 50) {
			await vi.advanceTimersByTimeAsync(50);
			fire();
		}
		// Each stuck load doubles the wait: 0, 1 s, 3 s, 7 s. Four loads in ten seconds, never two at once.
		expect(beforeMock.mock.calls.length).toBe(4);
		ctrl.destroy();
	});
});

describe('OlderPaging', () => {
	it('allows one load in flight, waits the minimum between loads, doubles while stuck and resets on scroll', () => {
		let now = 0;
		const p = new OlderPaging(() => now);
		expect(p.wait()).toBe(0);
		expect(p.start()).toBe(true);
		expect(p.start()).toBe(false);
		expect(p.wait()).toBe(Infinity);
		p.done(false);
		expect(p.wait()).toBe(OLDER_MIN_INTERVAL_MS);
		now = OLDER_MIN_INTERVAL_MS;
		expect(p.wait()).toBe(0);
		p.start();
		p.done(true);
		expect(p.currentInterval).toBe(OLDER_MIN_INTERVAL_MS * 2);
		for (let i = 0; i < 20; i++) {
			p.start();
			p.done(true);
		}
		expect(p.currentInterval).toBe(OLDER_MAX_INTERVAL_MS);
		p.reset();
		expect(p.currentInterval).toBe(OLDER_MIN_INTERVAL_MS);
		p.start();
		p.done(true);
		p.start();
		p.done(false);
		expect(p.currentInterval).toBe(OLDER_MIN_INTERVAL_MS);
	});
});

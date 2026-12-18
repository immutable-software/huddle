import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { getSession, listSessionEvents, listSessionEventsBefore, listSessionPage, listRequests, getMySettings, ApiError, type Session, type DisplaySettings } from '$lib/api';
import { SessionController } from './sessionController.svelte';
import { HISTORY_AUTO_PAGES } from './sessionState';
import SessionThread from './SessionThread.svelte';


// IMM-3487: an older page that lands while the reader is at exactly scrollTop 0 moves the scroll down by the height it
// put above them, so the same entry stays on screen and the sentinel leaves the view. Tool calls that only join the
// first "N tools" run put no height there, so the load reads on until a row appears.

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

const getMock = vi.mocked(getSession);
const forwardMock = vi.mocked(listSessionEvents);
const beforeMock = vi.mocked(listSessionEventsBefore);
const listMock = vi.mocked(listSessionPage);
const reqMock = vi.mocked(listRequests);

const conv = { id: 'c-1', title: 'T', status: 'running', provider_name: 'Kit', model: 'm', updated_at: '2026-01-01T00:00:00Z' } as unknown as Session;
const other = { ...conv, id: 'c-2', title: 'Other' } as Session;

function ev(seq: number, kind: string, agent_event: object) {
	return { seq, kind, received_at: `2026-01-01T00:${String(seq).padStart(2, '0')}:00Z`, event: { agent_event } };
}
const reply = (seq: number, text = `reply ${seq}`) => ev(seq, 'message', { message: { text } });
const evs = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => reply(from + i));

function detail(c: Session, lastSeq: number) {
	return { session: { ...c, last_seq: lastSeq }, messages: [], view: { roots: [] } } as never;
}

type Obs = { cb: (hits: { isIntersecting: boolean }[]) => void; target: Element | null; disconnected: boolean };
let observers: Obs[] = [];
let scrollTop = 0;
let height = 1000;
let autoFire = false;
let resizes: (() => void)[] = [];
const scrollTo = vi.fn();
const el = document.documentElement;

beforeEach(() => {
	vi.useFakeTimers();
	for (const m of [getMock, forwardMock, beforeMock, listMock, reqMock]) m.mockReset();
	listMock.mockResolvedValue({ sessions: [] } as never);
	reqMock.mockResolvedValue({ requests: [], truncated: false });
	// Unmocked, the settings read was a real fetch to localhost:3000 that failed with a 404 (IMM-2704). Several tests set
	// ctrl.display by hand, so the read must not answer with settings that would overwrite it: it fails, as it did.
	vi.mocked(getMySettings).mockRejectedValue(new ApiError(404, 'GET /api/v1/me/settings'));
	forwardMock.mockResolvedValue({ events: [], next_after_seq: 0 } as never);
	observers = [];
	resizes = [];
	vi.stubGlobal('ResizeObserver', class { constructor(cb: () => void) { resizes.push(cb); } observe() {} unobserve() {} disconnect() {} });
	scrollTop = 0;
	height = 1000;
	autoFire = false;
	scrollTo.mockReset();
	vi.stubGlobal(
		'IntersectionObserver',
		class {
			o: Obs;
			constructor(cb: Obs['cb']) {
				this.o = { cb, target: null, disconnected: false };
				observers.push(this.o);
			}
			observe(t: Element) {
				this.o.target = t;
				// A real observer reports a target that is in view as soon as it observes it.
				if (autoFire) queueMicrotask(() => !this.o.disconnected && this.o.cb([{ isIntersecting: true }]));
			}
			unobserve() {}
			disconnect() {
				this.o.disconnected = true;
			}
		}
	);
	Object.defineProperty(el, 'scrollHeight', { configurable: true, get: () => height });
	Object.defineProperty(el, 'clientHeight', { configurable: true, get: () => 100 });
	Object.defineProperty(el, 'scrollTop', { configurable: true, get: () => scrollTop, set: (v) => (scrollTop = v) });
	Object.defineProperty(document, 'scrollingElement', { configurable: true, get: () => el });
	window.scrollTo = ((o: ScrollToOptions) => {
		scrollTo(o);
		if (typeof o.top === 'number') scrollTop = o.top;
	}) as never;
});

afterEach(() => {
	cleanup();
	vi.useRealTimers();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

const live = () => observers.filter((o) => !o.disconnected && o.target);

async function open(c: Session, lastSeq: number, newest: object[], hasOlder: boolean) {
	getMock.mockResolvedValue(detail(c, lastSeq));
	beforeMock.mockResolvedValueOnce({ events: newest, next_after_seq: lastSeq, has_more: false, has_older: hasOlder } as never);
	const ctrl = new SessionController('p');
	ctrl.openSession(c);
	await vi.advanceTimersByTimeAsync(0);
	return ctrl;
}

async function renderThread(ctrl: SessionController) {
	const r = render(SessionThread, { ctrl, s: ctrl.session! });
	await vi.advanceTimersByTimeAsync(0);
	return r;
}


const ENTRY_PX = 100;
const SENTINEL_PX = 40;
const call = (seq: number, id: string) => ev(seq, 'tool_started', { agent_id: 'a', tool_started: { tool_call_id: id, name: 'Bash', input_summary: 'ls' } });
const done = (seq: number, id: string) => ev(seq, 'tool_finished', { agent_id: 'a', tool_finished: { tool_call_id: id, status: 'TOOL_STATUS_SUCCEEDED' } });
/** Tool calls only, from `from` to `to` (an even count): started and finished pairs. */
const tools = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => (i % 2 === 0 ? call(from + i, `t${from + i}`) : done(from + i, `t${from + i - 1}`)));

/**
 * A real page's geometry: the sentinel on top, then every row of the stream ENTRY_PX tall, in DOM order. The page's
 * height follows the rows, so a prepended row moves every row below it, as layout does.
 */
function geometry() {
	const rect = Element.prototype.getBoundingClientRect;
	const rows = () => [...document.querySelectorAll<HTMLElement>('li.entry')];
	const box = (top: number, h: number) => ({ top: top - scrollTop, bottom: top - scrollTop + h, height: h, left: 0, right: 0, width: 0, x: 0, y: top - scrollTop }) as DOMRect;
	vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
		if (this.matches('[data-testid=older-sentinel]')) return box(0, SENTINEL_PX);
		if (this.matches('li.entry')) return box(SENTINEL_PX + rows().indexOf(this as HTMLElement) * ENTRY_PX, ENTRY_PX);
		return rect.call(this);
	});
	Object.defineProperty(el, 'scrollHeight', { configurable: true, get: () => SENTINEL_PX + rows().length * ENTRY_PX });
	return {
		rows: () => rows().length,
		/** The key of the first row wholly on screen. */
		firstVisible: () => rows().find((r) => r.getBoundingClientRect().top >= 0)?.dataset.key,
		sentinelInView: () => {
			const r = document.querySelector('[data-testid=older-sentinel]')!.getBoundingClientRect();
			return r.bottom > 0 && r.top < 100;
		}
	};
}

describe('an older page at scrollTop 0 keeps the reader in place (IMM-3487)', () => {
	it('moves the scroll down by exactly the height prepended, keeps the first entry on screen, and loads once', async () => {
		const ctrl = await open(conv, 40, evs(31, 40), true);
		await renderThread(ctrl);
		const g = geometry();
		scrollTop = 0;
		const loadOlder = vi.spyOn(ctrl, 'loadOlder');
		const firstBefore = g.firstVisible();
		expect(g.sentinelInView()).toBe(true);
		const rowsBefore = g.rows();
		beforeMock.mockReset();
		beforeMock.mockResolvedValueOnce({ events: evs(21, 30), next_after_seq: 30, has_older: true } as never);
		live().at(-1)!.cb([{ isIntersecting: true }]);
		await vi.advanceTimersByTimeAsync(0);
		const added = (g.rows() - rowsBefore) * ENTRY_PX;
		expect(added).toBe(1000);
		expect(Math.abs(scrollTop - added)).toBeLessThanOrEqual(1);
		expect(g.firstVisible()).toBe(firstBefore);
		expect(g.sentinelInView()).toBe(false);
		// Nothing pulls the next page while the reader stays where they are.
		await vi.advanceTimersByTimeAsync(5000);
		expect(loadOlder).toHaveBeenCalledTimes(1);
		expect(beforeMock).toHaveBeenCalledTimes(1);
		ctrl.destroy();
	});

	it('reads on past a page of tool calls that only joins the first run, then keeps the reader in place', async () => {
		// Newest: a run of tool calls, then a reply. The page before is tool calls only: they join that run, no row.
		const ctrl = await open(conv, 40, [...tools(31, 38), reply(39), reply(40)], true);
		await renderThread(ctrl);
		const g = geometry();
		scrollTop = 0;
		const rowsBefore = g.rows();
		const secondBefore = document.querySelectorAll<HTMLElement>('li.entry')[1]?.dataset.key;
		beforeMock.mockReset();
		beforeMock
			.mockResolvedValueOnce({ events: tools(21, 30), next_after_seq: 30, has_older: true } as never)
			.mockResolvedValueOnce({ events: [reply(19), reply(20)], next_after_seq: 20, has_older: true } as never);
		live().at(-1)!.cb([{ isIntersecting: true }]);
		await vi.advanceTimersByTimeAsync(0);
		// One sentinel hit read both pages: the first put nothing on screen.
		expect(beforeMock).toHaveBeenCalledTimes(2);
		expect(g.rows() - rowsBefore).toBe(2);
		expect(scrollTop).toBe(2 * ENTRY_PX);
		// The run was put back under a new key; the reply after it is still where the reader saw it.
		const second = [...document.querySelectorAll<HTMLElement>('li.entry')].find((r) => r.dataset.key === secondBefore)!;
		expect(second.getBoundingClientRect().top).toBe(SENTINEL_PX + ENTRY_PX);
		expect(g.sentinelInView()).toBe(false);
		ctrl.destroy();
	});
});

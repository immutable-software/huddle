import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { getSession, listSessionEvents, listSessionEventsBefore, listSessionPage, listRequests, getMySettings, ApiError, type Session, type DisplaySettings } from '$lib/api';
import { SessionController } from './sessionController.svelte';
import { HISTORY_AUTO_PAGES } from './sessionState';
import SessionThread from './SessionThread.svelte';

// IMM-3431: a prepended page keeps the reader's message in place and loads exactly one page per scroll to the top.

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
const requested = (seq: number) => ev(seq, 'permission_requested', { agent_id: 'a', permission_requested: { request_id: 'r1', tool_call_id: 'c1', tool_name: 'Bash', input_json: '{}' } });
const resolved = (seq: number) => ev(seq, 'permission_resolved', { agent_id: 'a', permission_resolved: { request_id: 'r1', outcome: 'PERMISSION_OUTCOME_ALLOWED', answered_by: 'PERMISSION_ANSWERER_PERSON' } });
const started = (seq: number) => ev(seq, 'tool_started', { agent_id: 'a', tool_started: { tool_call_id: 'c1', name: 'Bash', input_summary: 'ls' } });
const finished = (seq: number) => ev(seq, 'tool_finished', { agent_id: 'a', tool_finished: { tool_call_id: 'c1', status: 'TOOL_STATUS_SUCCEEDED' } });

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


function layout(docY: () => number) {
	const rect = Element.prototype.getBoundingClientRect;
	vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
		if (this.matches('li.entry')) {
			const at = this.getAttribute('data-key') === 'e31' ? docY() : docY() + 5000;
			return { top: at - scrollTop, height: 20 } as DOMRect;
		}
		return rect.call(this);
	});
}

describe('earlier history keeps the reader on their message (IMM-3431)', () => {
	async function loaded() {
		const ctrl = await open(conv, 40, evs(31, 40), true);
		await renderThread(ctrl);
		let above = 0;
		layout(() => above);
		scrollTop = 0;
		return { ctrl, setAbove: (v: number) => (above = v) };
	}

	/** Fire the sentinel; the page lands with `grow` px added above the first message. */
	async function pageIn(setAbove: (v: number) => void, above: number, page: object) {
		let release!: (v: never) => void;
		beforeMock.mockReset();
		beforeMock.mockReturnValueOnce(new Promise((r) => (release = r as never)));
		live().at(-1)!.cb([{ isIntersecting: true }]);
		await vi.advanceTimersByTimeAsync(0);
		setAbove(above);
		height = 1000 + above;
		release(page as never);
		await vi.advanceTimersByTimeAsync(0);
	}

	it('keeps the first message at the same offset after a page is prepended, and again when it settles taller', async () => {
		const { ctrl, setAbove } = await loaded();
		const offset = () => 0 - scrollTop; // e31 sits at docY, shown at docY - scrollTop
		const before = offset();
		await pageIn(setAbove, 600, { events: evs(21, 30), next_after_seq: 30, has_older: true });
		expect(600 - scrollTop).toBe(before);
		// Late layout above (markdown, images) moves the message again: it is put back.
		setAbove(700);
		resizes.forEach((cb) => cb());
		expect(700 - scrollTop).toBe(before);
		ctrl.destroy();
	});

	it('loads exactly one page for one scroll to the top, and the next when the reader gets there again', async () => {
		const { ctrl, setAbove } = await loaded();
		const calls = () => beforeMock.mock.calls.length;
		await pageIn(setAbove, 600, { events: evs(21, 30), next_after_seq: 30, has_older: true });
		const start = calls();
		expect(start).toBe(1);
		// While the place is held the sentinel is not observed: nothing pulls the next page.
		expect(live().length).toBe(0);
		await vi.advanceTimersByTimeAsync(1000);
		expect(calls()).toBe(start);
		// The page pushed the sentinel out of view, as a real observer reports when it starts (IMM-3485: it must leave
		// before it loads again); then the reader scrolls to the top again.
		live().at(-1)!.cb([{ isIntersecting: false }]);
		scrollTop = 0;
		beforeMock.mockResolvedValueOnce({ events: evs(11, 20), next_after_seq: 20, has_older: true } as never);
		live().at(-1)!.cb([{ isIntersecting: true }]);
		await vi.advanceTimersByTimeAsync(0);
		expect(calls()).toBe(start + 1);
		ctrl.destroy();
	});
});

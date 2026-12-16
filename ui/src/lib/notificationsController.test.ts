import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '$lib/api';
import { controlFeed } from '$lib/testing/tickFeed';
import { listNotifications, markAllNotificationsRead, notificationCount, NOTIFICATIONS_COUNT_PATH, NOTIFICATIONS_PATH, notificationReadPath, type Notification } from '$lib/notifications';
import { NotificationsController, type NotificationsApi } from './notificationsController.svelte';
import { acquireNotifications, dropNotifications, releaseNotifications } from './notificationsStore.svelte';
import type { ListingFeed } from '$lib/listingFeed';

const flush = () => vi.advanceTimersByTimeAsync(0);

function row(id: string, o: Partial<Notification> = {}): Notification {
	return {
		id, kind: 'session_invitation', created_at: '2026-11-22T10:00:00Z', read_at: null, dismissed_at: null, resolved_at: null, resolution: null,
		organization: { id: 'o-1', slug: 'acme', name: 'Acme' }, project: { id: 'p-1', slug: 'web', name: 'Web' },
		session: { id: `s-${id}`, title: `Session ${id}` }, actor: { user_id: 'u-2' }, excerpt: '', ...o
	};
}

function fakeApi(rows: Notification[] = []) {
	const api = {
		count: vi.fn().mockResolvedValue({ unread: rows.length, by_organization: [] }),
		list: vi.fn().mockResolvedValue({ notifications: rows, unread: rows.length }),
		markRead: vi.fn().mockImplementation(async (id: string) => ({ ...row(id), read_at: '2026-11-22T11:00:00Z' })),
		dismiss: vi.fn().mockResolvedValue(undefined),
		readAll: vi.fn().mockResolvedValue({ updated: 0 })
	};
	return api;
}
const make = (api: ReturnType<typeof fakeApi>, feed: ListingFeed) => new NotificationsController(api as unknown as NotificationsApi, feed);

beforeEach(() => vi.useFakeTimers());
afterEach(() => {
	dropNotifications();
	vi.useRealTimers();
	Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'visible' });
});

describe('NotificationsController reads', () => {
	it('reads the count on load and on each stream signal, and not the list while closed', async () => {
		const api = fakeApi([row('a'), row('b')]);
		const { feed, signal } = controlFeed();
		const c = make(api, feed);
		c.start();
		await flush();
		expect(api.count).toHaveBeenCalledTimes(1);
		expect(c.unread).toBe(2);
		signal('structure');
		await flush();
		signal('structure');
		await flush();
		expect(api.count).toHaveBeenCalledTimes(3);
		expect(api.list).not.toHaveBeenCalled();
		// A signal that only stored events cannot create a notification.
		signal('events');
		await flush();
		expect(api.count).toHaveBeenCalledTimes(3);
		c.destroy();
	});

	it('reads the list once on open, on signals while open, and stops on close', async () => {
		const api = fakeApi([row('a')]);
		const { feed, signal, subscribers } = controlFeed();
		const c = make(api, feed);
		c.start();
		await flush();
		c.open();
		await flush();
		expect(api.list).toHaveBeenCalledTimes(1);
		expect(api.list.mock.calls[0]![0]).toEqual({ state: 'open' });
		expect(c.rows.map((r) => r.id)).toEqual(['a']);
		signal();
		await flush();
		expect(api.list).toHaveBeenCalledTimes(2);
		c.close();
		const subs = subscribers();
		signal();
		await flush();
		expect(api.list).toHaveBeenCalledTimes(2);
		expect(subs).toBe(1);
		c.destroy();
	});

	it('reads again after a reconnect (the feed signals on connect)', async () => {
		const api = fakeApi([row('a')]);
		const { feed, signal } = controlFeed();
		const c = make(api, feed);
		c.start();
		c.open();
		await flush();
		api.count.mockClear();
		api.list.mockClear();
		signal('structure'); // the first signal after a reconnect
		await flush();
		expect(api.count).toHaveBeenCalledTimes(1);
		expect(api.list).toHaveBeenCalledTimes(1);
		c.destroy();
	});

	it('reads only the count, on a slow whileHidden stream, in a hidden tab', async () => {
		const api = fakeApi([row('a')]);
		const opts: Array<{ whileHidden?: boolean } | undefined> = [];
		const inner = controlFeed();
		const feed: ListingFeed = { live: inner.feed.live, subscribe: (s, l, o) => (opts.push(o), inner.feed.subscribe(s, l, o)) };
		Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
		const c = make(api, feed);
		c.start();
		c.open();
		await flush();
		expect(opts.map((o) => o?.whileHidden)).toEqual([true]);
		expect(api.count).toHaveBeenCalledTimes(1);
		expect(api.list).not.toHaveBeenCalled();
		// Hiding stops the list; showing reads the count again and restarts the list while open.
		Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'visible' });
		document.dispatchEvent(new Event('visibilitychange'));
		await flush();
		expect(api.count).toHaveBeenCalledTimes(2);
		expect(api.list).toHaveBeenCalledTimes(1);
		Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' });
		document.dispatchEvent(new Event('visibilitychange'));
		inner.signal();
		await flush();
		expect(api.count).toHaveBeenCalledTimes(4);
		expect(api.list).toHaveBeenCalledTimes(1);
		c.destroy();
	});
});

describe('NotificationsController actions', () => {
	async function opened(rows: Notification[]) {
		const api = fakeApi(rows);
		const c = make(api, controlFeed().feed);
		c.start();
		c.open();
		await flush();
		return { api, c };
	}

	it('mark read updates the row and the count locally, once', async () => {
		const { api, c } = await opened([row('a'), row('b', { organization: { id: 'o-2', slug: 'beta', name: 'Beta' } })]);
		expect(await c.markRead('b')).toBe(true);
		expect(api.markRead).toHaveBeenCalledWith('b');
		expect(c.rows.find((r) => r.id === 'b')!.read_at).toBeTruthy();
		expect(c.unread).toBe(1);
		await c.markRead('b');
		expect(c.unread).toBe(1);
		c.destroy();
	});

	it('dismiss removes the row and lowers the count only for an unread one', async () => {
		const { c } = await opened([row('a'), row('b', { read_at: '2026-11-22T10:30:00Z' })]);
		await c.dismiss('b');
		expect(c.rows.map((r) => r.id)).toEqual(['a']);
		expect(c.unread).toBe(2);
		await c.dismiss('a');
		expect(c.rows).toEqual([]);
		expect(c.unread).toBe(1);
		c.destroy();
	});

	it('read-all marks every row read and zeroes the count', async () => {
		const { api, c } = await opened([row('a'), row('b')]);
		expect(await c.readAll()).toBe(true);
		expect(api.readAll).toHaveBeenCalled();
		expect(c.rows.every((r) => r.read_at)).toBe(true);
		expect(c.unread).toBe(0);
		c.destroy();
	});

	it('leaves state alone and says so when an action fails', async () => {
		const { api, c } = await opened([row('a')]);
		api.dismiss.mockRejectedValue(new ApiError(500));
		expect(await c.dismiss('a')).toBe(false);
		expect(c.rows).toHaveLength(1);
		expect(c.unread).toBe(1);
		expect(c.error).toMatch(/dismiss/);
		c.destroy();
	});
});

describe('the notifications client', () => {
	const json = (body: unknown, status = 200) => vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status }));

	it('asks the design routes with no organization parameter', async () => {
		const f = json({ notifications: [], unread: 3 });
		await listNotifications({ state: 'open', before: '2026-11-22T00:00:00Z' }, { fetch: f });
		expect(f.mock.calls[0]![0]).toBe(`${NOTIFICATIONS_PATH}?state=open&limit=50&before=2026-11-22T00%3A00%3A00Z`);
		const g = json({ unread: 4, by_organization: [{ organization_id: 'o-1', unread: 4 }] });
		expect((await notificationCount({ fetch: g })).unread).toBe(4);
		expect(g.mock.calls[0]![0]).toBe(NOTIFICATIONS_COUNT_PATH);
		const h = json({ updated: 2 });
		await markAllNotificationsRead({ fetch: h });
		expect(h.mock.calls[0]![0]).toBe(`${NOTIFICATIONS_PATH}/read-all`);
		expect(h.mock.calls[0]![1].method).toBe('POST');
		expect(notificationReadPath('a/b')).toBe(`${NOTIFICATIONS_PATH}/a%2Fb/read`);
	});

	it('throws an ApiError carrying the status', async () => {
		await expect(notificationCount({ fetch: json({ title: 'no' }, 403) })).rejects.toMatchObject({ status: 403 });
	});
});

describe('the shared notifications controller', () => {
	it('hands out one controller and drops it with the last release', () => {
		const a = acquireNotifications();
		expect(acquireNotifications()).toBe(a);
		releaseNotifications();
		releaseNotifications();
		expect(acquireNotifications()).not.toBe(a);
		releaseNotifications();
	});
});

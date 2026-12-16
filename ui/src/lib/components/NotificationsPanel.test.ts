import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';

vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));
const gotoMock = vi.hoisted(() => vi.fn());
vi.mock('$app/navigation', () => ({ goto: gotoMock, beforeNavigate: vi.fn(), afterNavigate: vi.fn(), invalidate: vi.fn(), invalidateAll: vi.fn() }));

import { fakeRoute } from '$lib/testing/fakePage.svelte';
import { narrow } from '$lib/narrow.svelte';
import { NotificationsController, type NotificationsApi } from '$lib/notificationsController.svelte';
import { notifications, resetNotifications } from '$lib/notificationsStore.svelte';
import type { Notification } from '$lib/notifications';
import type { SessionInvitation } from '$lib/api';
import NotificationsBell from './NotificationsBell.svelte';
import NotificationsPanel from './NotificationsPanel.svelte';

const row = (o: Partial<Notification> & { id: string }): Notification => ({
	kind: 'session_mention',
	created_at: new Date(Date.now() - 5 * 60_000).toISOString(),
	read_at: null,
	dismissed_at: null,
	resolved_at: null,
	resolution: null,
	organization: { id: 'o-1', slug: 'acme', name: 'Acme' },
	project: { id: 'p-1', slug: 'web', name: 'Web' },
	session: { id: `s-${o.id}`, title: `Session ${o.id}` },
	actor: { user_id: 'u-2' },
	excerpt: '',
	...o
});
const inv = (sessionID: string, org = { id: 'o-2', slug: 'beta', name: 'Beta' }): SessionInvitation =>
	({ session_id: sessionID, organization: org, project: { id: 'p-9', slug: 'api', name: 'API' }, title: 'T', invited_by: 'u-2', invited_at: '', message: '', status: 'invited' }) as unknown as SessionInvitation;

function fakeApi() {
	return {
		count: vi.fn().mockResolvedValue({ unread: 0, by_organization: [] }),
		list: vi.fn().mockResolvedValue({ notifications: [], unread: 0 }),
		markRead: vi.fn().mockResolvedValue({ read_at: '2026-12-16T10:00:00Z' }),
		dismiss: vi.fn().mockResolvedValue(undefined),
		readAll: vi.fn().mockResolvedValue({ updated: 2 })
	} satisfies NotificationsApi;
}
function fakeSessions(invitations: SessionInvitation[] = []) {
	return { invitations, joiningIDs: [] as string[], declineIDs: [] as string[], invitationErrors: {} as Record<string, string>, join: vi.fn().mockResolvedValue(true), decline: vi.fn().mockResolvedValue(true) };
}
const viewport = (phone: boolean) => (narrow.current = phone);

let api: ReturnType<typeof fakeApi>;
function mount(rows: Notification[], sessions = fakeSessions(), unread = rows.filter((r) => !r.read_at).length) {
	const notes = new NotificationsController(api as NotificationsApi);
	notes.rows = rows;
	notes.unread = unread;
	notes.listLoaded = true;
	notifications.panelOpen = true;
	render(NotificationsPanel, { notes, sessions: sessions as never });
	return { notes, sessions };
}

beforeEach(() => {
	api = fakeApi();
	resetNotifications();
	viewport(false);
	gotoMock.mockReset();
	fakeRoute.reset('https://huddle.test/');
});
afterEach(() => {
	cleanup();
	narrow.current = false;
});

describe('the notifications panel (IMM-3443)', () => {
	it('shows nothing while closed', () => {
		const notes = new NotificationsController(api as NotificationsApi);
		render(NotificationsPanel, { notes, sessions: fakeSessions() as never });
		expect(screen.queryByRole('dialog')).toBeNull();
	});

	it('lists rows from every organization, each labelled, with project, session and age', () => {
		mount([
			row({ id: 'a', excerpt: 'please look' }),
			row({ id: 'b', kind: 'session_invitation', organization: { id: 'o-2', slug: 'beta', name: 'Beta' }, project: { id: 'p-9', slug: 'api', name: 'API' } })
		]);
		const dialog = screen.getByRole('dialog', { name: 'Notifications' });
		const rows = within(dialog).getAllByTestId('notification-row');
		expect(rows).toHaveLength(2);
		expect(within(rows[0]).getByTestId('notification-org').textContent).toBe('Acme');
		expect(within(rows[1]).getByTestId('notification-org').textContent).toBe('Beta');
		expect(rows[0].textContent).toContain('Session a');
		expect(rows[0].textContent).toContain('Web');
		expect(rows[0].textContent).toContain('please look');
		expect(rows[0].textContent).toContain('5m');
	});

	it('joins an open invitation through the sessions controller and opens the session', async () => {
		const sessions = fakeSessions([inv('s-b')]);
		const { notes } = mount([row({ id: 'b', kind: 'session_invitation' })], sessions);
		await fireEvent.click(screen.getByRole('button', { name: 'Join Session b' }));
		await waitFor(() => expect(gotoMock).toHaveBeenCalledWith('/?session=s-b', { noScroll: true }));
		expect(sessions.join).toHaveBeenCalledWith(sessions.invitations[0]);
		expect(api.markRead).toHaveBeenCalledWith('b');
		expect(notifications.panelOpen).toBe(false);
		expect(notes).toBeTruthy();
	});

	it('dismisses an invitation through the sessions controller, and any other row through the notification', async () => {
		const sessions = fakeSessions([inv('s-b')]);
		const { notes } = mount([row({ id: 'b', kind: 'session_invitation' }), row({ id: 'm' })], sessions);
		await fireEvent.click(screen.getByRole('button', { name: 'Dismiss Session b' }));
		expect(sessions.decline).toHaveBeenCalledTimes(1);
		expect(api.dismiss).not.toHaveBeenCalled();
		await fireEvent.click(screen.getByRole('button', { name: 'Dismiss Session m' }));
		await waitFor(() => expect(api.dismiss).toHaveBeenCalledWith('m'));
		await waitFor(() => expect(notes.rows.map((r) => r.id)).toEqual(['b']));
	});

	it('gives an invitation the sessions list no longer holds no Join, and shows an answered one greyed', () => {
		mount([row({ id: 'b', kind: 'session_invitation', resolved_at: '2026-12-16T09:00:00Z', resolution: 'withdrawn' })]);
		expect(screen.queryByRole('button', { name: /^Join/ })).toBeNull();
		expect(screen.getByText(/Withdrawn/)).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Dismiss Session b' })).toBeTruthy();
	});

	it('shows one row per invited session', () => {
		mount([row({ id: 'new', kind: 'session_invitation', session: { id: 's-1', title: 'One' } }), row({ id: 'old', kind: 'session_invitation', session: { id: 's-1', title: 'One' }, resolved_at: '2026-12-15T00:00:00Z', resolution: 'acted' })]);
		expect(screen.getAllByTestId('notification-row')).toHaveLength(1);
	});

	it('marks a row read and opens its session when it is opened', async () => {
		mount([row({ id: 'a', excerpt: 'hello' })]);
		await fireEvent.click(screen.getByRole('link', { name: /Session a/ }));
		await waitFor(() => expect(api.markRead).toHaveBeenCalledWith('a'));
		expect(gotoMock).toHaveBeenCalledWith('/?session=s-a', { noScroll: true });
		expect(notifications.panelOpen).toBe(false);
	});

	it('does not mark an already read row read again', async () => {
		mount([row({ id: 'a', read_at: '2026-12-16T09:00:00Z' })]);
		await fireEvent.click(screen.getByRole('link', { name: /Session a/ }));
		expect(api.markRead).not.toHaveBeenCalled();
		expect(gotoMock).toHaveBeenCalled();
	});

	it('marks all read, across organizations', async () => {
		const { notes } = mount([row({ id: 'a' }), row({ id: 'b', organization: { id: 'o-2', slug: 'beta', name: 'Beta' } })]);
		await fireEvent.click(screen.getByRole('button', { name: 'Mark all read' }));
		await waitFor(() => expect(notes.unread).toBe(0));
		expect(api.readAll).toHaveBeenCalledTimes(1);
		expect(notes.rows.every((r) => r.read_at)).toBe(true);
	});

	it('says No notifications when empty, with no heading', () => {
		mount([]);
		expect(screen.getByTestId('notifications-empty').textContent).toBe('No notifications');
		expect(screen.queryByRole('heading')).toBeNull();
		expect((screen.getByRole('button', { name: 'Mark all read' }) as HTMLButtonElement).disabled).toBe(true);
	});

	it('is a popover on a desktop and a sheet with a scrim on a phone', () => {
		mount([]);
		expect(screen.getByTestId('notifications-panel').dataset.mode).toBe('popover');
		expect(screen.queryByTestId('notifications-scrim')).toBeNull();
		cleanup();
		viewport(true);
		mount([]);
		expect(screen.getByTestId('notifications-panel').dataset.mode).toBe('sheet');
		expect(screen.getByTestId('notifications-panel').getAttribute('aria-modal')).toBe('true');
		expect(screen.getByTestId('notifications-scrim')).toBeTruthy();
	});

	it('closes on Escape and puts focus back on the bell', async () => {
		render(NotificationsBell);
		const bell = screen.getByRole('button', { name: 'Notifications' });
		mount([row({ id: 'a' })]);
		await fireEvent.keyDown(window, { key: 'Escape' });
		expect(notifications.panelOpen).toBe(false);
		expect(document.activeElement).toBe(bell);
	});

	it('closes on a press outside, not on one inside, and on a route change', async () => {
		mount([row({ id: 'a' })]);
		await fireEvent.pointerDown(screen.getByTestId('notifications-panel'));
		expect(notifications.panelOpen).toBe(true);
		await fireEvent.pointerDown(document.body);
		expect(notifications.panelOpen).toBe(false);
		notifications.panelOpen = true;
		await waitFor(() => screen.getByRole('dialog'));
		fakeRoute.goto('/settings');
		await waitFor(() => expect(notifications.panelOpen).toBe(false));
	});

	it('moves focus into the panel when it opens', async () => {
		mount([row({ id: 'a' })]);
		await waitFor(() => expect(screen.getByTestId('notifications-panel').contains(document.activeElement)).toBe(true));
	});
});

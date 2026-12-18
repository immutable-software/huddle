import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';


vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));
vi.mock('$app/navigation', async () => {
	const { fakeRoute } = await import('$lib/testing/fakePage.svelte');
	return { goto: vi.fn((to: string, opts?: { replaceState?: boolean }) => fakeRoute.goto(to, opts)), beforeNavigate: vi.fn(), afterNavigate: vi.fn(), invalidate: vi.fn(), invalidateAll: vi.fn() };
});
const api = vi.hoisted(() => ({ getMe: vi.fn(), listOrganizations: vi.fn(), listUsers: vi.fn(), listSessionInvitations: vi.fn() }));
vi.mock('$lib/api', async (importOriginal) => ({ ...((await importOriginal()) as object), ...api }));
vi.mock('$lib/notifications', async (importOriginal) => ({
	...((await importOriginal()) as object),
	notificationCount: vi.fn().mockResolvedValue({ unread: 0 }),
	listNotifications: vi.fn().mockResolvedValue({ notifications: [], unread: 0 })
}));

import Shell from '$lib/testing/ShellHarness.svelte';
import BarTitleHost from '$lib/testing/BarTitleHost.svelte';
import { fakeRoute } from '$lib/testing/fakePage.svelte';
import { shell, SHELL_KEY } from '$lib/shell.svelte';
import { leftPane } from '$lib/leftPane.svelte';
import { orgSelection } from '$lib/orgSelection.svelte';
import { NARROW_QUERY, narrow } from '$lib/narrow.svelte';
import { dropSessions } from '$lib/sessionsStore.svelte';
import { dropNotifications, notifications, resetNotifications } from '$lib/notificationsStore.svelte';
import NotificationsBell from './NotificationsBell.svelte';
import type { Me } from '$lib/api';

const me = { id: 'u-1', name: 'Ada Lovelace', email: 'ada@example.com', avatar: '', roles: [], multiple_organizations: false } as unknown as Me;
const acme = { id: 'o-1', slug: 'acme', name: 'Acme', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' };
const viewport = (phone: boolean) => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === NARROW_QUERY && phone, addEventListener: () => {}, removeEventListener: () => {} }));
const bells = () => screen.queryAllByRole('button', { name: /^Notifications/ });

beforeEach(() => {
	localStorage.clear();
	shell.load();
	shell.showPane('main');
	leftPane.clear();
	orgSelection.clear();
	resetNotifications();
	viewport(false);
	fakeRoute.reset('https://huddle.test/projects');
	api.getMe.mockReset().mockResolvedValue(me);
	api.listOrganizations.mockReset().mockResolvedValue([acme]);
	api.listUsers.mockReset().mockResolvedValue([]);
	api.listSessionInvitations.mockReset().mockResolvedValue([]);
});
afterEach(() => {
	cleanup();
	dropSessions();
	dropNotifications();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
	narrow.watch();
});

describe('the notifications bell (IMM-3442)', () => {
	it('is beside the avatar in the phone bar', async () => {
		viewport(true);
		render(BarTitleHost, { title: true });
		const bar = await screen.findByTestId('phone-bar');
		const bell = await waitFor(() => within(bar).getByRole('button', { name: 'Notifications' }));
		const corner = within(bar).getByTestId('account-corner');
		expect(corner.contains(bell)).toBe(true);
		expect(bell.compareDocumentPosition(within(bar).getByRole('button', { name: 'Account menu' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(bells()).toHaveLength(1);
	});

	it('is beside the avatar on a settings page on a phone', async () => {
		viewport(true);
		fakeRoute.reset('https://huddle.test/settings');
		render(Shell);
		const bar = await screen.findByTestId('phone-bar');
		await waitFor(() => within(bar).getByRole('button', { name: 'Notifications' }));
		expect(within(within(bar).getByTestId('account-corner')).getByRole('button', { name: 'Notifications' })).toBeTruthy();
		expect(bells()).toHaveLength(1);
	});

	it('is in the collapsed rail\'s column, under the avatar, New and Go to (IMM-3497)', async () => {
		localStorage.setItem(SHELL_KEY, JSON.stringify({ width: 420, collapsed: true }));
		render(Shell);
		const rail = await screen.findByTestId('shell-rail');
		const bell = await waitFor(() => within(rail).getByRole('button', { name: 'Notifications' }));
		expect(rail.querySelector('.group')!.contains(bell)).toBe(true);
		expect(within(rail).queryByTestId('account-corner')).toBeNull();
		expect(bells()).toHaveLength(1);
	});

	it('is in the expanded desktop footer, beside the avatar', async () => {
		render(Shell);
		const footer = await screen.findByTestId('shell-footer');
		await waitFor(() => within(footer).getByRole('button', { name: 'Notifications' }));
		expect(bells()).toHaveLength(1);
	});

	it('hides the badge at 0, shows the count, caps at 9+ and names the unread count', async () => {
		render(NotificationsBell);
		expect(screen.queryByTestId('notifications-badge')).toBeNull();
		expect(screen.getByRole('button', { name: 'Notifications' })).toBeTruthy();
		notifications.unread = 3;
		await waitFor(() => expect(screen.getByTestId('notifications-badge').textContent).toBe('3'));
		expect(screen.getByRole('button', { name: 'Notifications, 3 unread' })).toBeTruthy();
		notifications.unread = 12;
		await waitFor(() => expect(screen.getByTestId('notifications-badge').textContent).toBe('9+'));
		expect(screen.getByRole('button', { name: 'Notifications, 12 unread' })).toBeTruthy();
	});

	it('toggles panelOpen and renders nothing else', async () => {
		render(NotificationsBell);
		const bell = screen.getByRole('button', { name: 'Notifications' });
		expect(bell.getAttribute('aria-expanded')).toBe('false');
		await fireEvent.click(bell);
		expect(notifications.panelOpen).toBe(true);
		expect(bell.getAttribute('aria-expanded')).toBe('true');
		await fireEvent.click(bell);
		expect(notifications.panelOpen).toBe(false);
		expect(screen.queryByRole('dialog')).toBeNull();
	});

	it('pulses the badge on a new arrival only', async () => {
		render(NotificationsBell);
		notifications.unread = 1;
		await waitFor(() => screen.getByTestId('notifications-badge'));
		expect(screen.getByTestId('notifications-badge').classList.contains('pulse')).toBe(false);
		notifications.pulse++;
		await waitFor(() => expect(screen.getByTestId('notifications-badge').classList.contains('pulse')).toBe(true));
	});
});

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/svelte';

vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));
vi.mock('$app/navigation', async () => {
	const { fakeRoute } = await import('$lib/testing/fakePage.svelte');
	return { goto: vi.fn((to: string, opts?: { replaceState?: boolean }) => fakeRoute.goto(to, opts)), beforeNavigate: vi.fn(), afterNavigate: vi.fn(), invalidate: vi.fn(), invalidateAll: vi.fn() };
});
const api = vi.hoisted(() => ({ getMe: vi.fn(), listOrganizations: vi.fn(), listUsers: vi.fn(), listSessionInvitations: vi.fn() }));
vi.mock('$lib/api', async (importOriginal) => ({ ...((await importOriginal()) as object), ...api }));

import Shell from '$lib/testing/ShellHarness.svelte';
import BarTitleHost from '$lib/testing/BarTitleHost.svelte';
import { fakeRoute } from '$lib/testing/fakePage.svelte';
import { shell, SHELL_KEY } from '$lib/shell.svelte';
import { leftPane } from '$lib/leftPane.svelte';
import { orgSelection } from '$lib/orgSelection.svelte';
import { NARROW_QUERY, narrow } from '$lib/narrow.svelte';
import { dropSessions, runnableProjects } from '$lib/sessionsStore.svelte';
import type { Me } from '$lib/api';

const me = { id: 'u-1', name: 'Ada Lovelace', email: 'ada@example.com', avatar: '', roles: [], multiple_organizations: false } as unknown as Me;
const acme = { id: 'o-1', slug: 'acme', name: 'Acme', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' };
const viewport = (phone: boolean) => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === NARROW_QUERY && phone, addEventListener: () => {}, removeEventListener: () => {} }));
const avatars = () => screen.queryAllByRole('button', { name: /^Account menu/ });

beforeEach(() => {
	localStorage.clear();
	shell.load();
	shell.showPane('main');
	leftPane.clear();
	orgSelection.clear();
	viewport(false);
	fakeRoute.reset('https://huddle.test/projects');
	api.getMe.mockReset().mockResolvedValue(me);
	api.listOrganizations.mockReset().mockResolvedValue([acme]);
	api.listUsers.mockReset().mockResolvedValue([]);
	api.listSessionInvitations.mockReset().mockResolvedValue([]);
	runnableProjects.list = [];
});
afterEach(() => {
	cleanup();
	dropSessions();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
	narrow.watch();
});

describe('the persistent avatar (IMM-3446)', () => {
	it('ends the phone bar, right of the page bar\'s ... menu, and is the only avatar on the page', async () => {
		viewport(true);
		render(BarTitleHost, { title: true });
		const bar = await screen.findByTestId('phone-bar');
		const avatar = await waitFor(() => within(bar).getByRole('button', { name: 'Account menu' }));
		const title = within(bar).getByTestId('phone-title');
		// The avatar follows the title (where the session bar's actions and ... menu live) in the bar.
		expect(title.compareDocumentPosition(avatar) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect((bar.lastElementChild as HTMLElement).dataset.testid).toBe('account-corner');
		expect(avatars()).toHaveLength(1);
	});

	it('is at the top right of a settings page on a phone, and the only one', async () => {
		viewport(true);
		fakeRoute.reset('https://huddle.test/settings');
		render(Shell);
		const bar = await screen.findByTestId('phone-bar');
		await waitFor(() => within(bar).getByRole('button', { name: 'Account menu' }));
		expect((bar.lastElementChild as HTMLElement).dataset.testid).toBe('account-corner');
		expect(avatars()).toHaveLength(1);
	});

	it('is the last button of the collapsed rail\'s column on a desktop, under Settings, and the only one (IMM-3497)', async () => {
		localStorage.setItem(SHELL_KEY, JSON.stringify({ width: 420, collapsed: true }));
		render(Shell);
		const rail = await screen.findByTestId('shell-rail');
		const avatar = await waitFor(() => within(rail).getByRole('button', { name: 'Account menu' }));
		const first = rail.querySelector('.group')!;
		expect(first.contains(avatar)).toBe(true);
		expect(first.lastElementChild?.contains(avatar)).toBe(true);
		expect(screen.queryByTestId('phone-bar')).toBeNull();
		expect(avatars()).toHaveLength(1);
	});

	it('keeps the invitations badge on the rail\'s avatar', async () => {
		localStorage.setItem('huddle.organization.u-1', 'o-1');
		localStorage.setItem(SHELL_KEY, JSON.stringify({ width: 420, collapsed: true }));
		api.listSessionInvitations.mockResolvedValue([
			{ session_id: 'i-1', title: 'Fresh invite', project: { id: 'p-1', slug: 'web', name: 'Web' }, organization: acme, invited_by: 'u-2', invited_at: '2026-11-20T10:00:00Z', participant_count: 2 }
		]);
		render(Shell);
		const rail = await screen.findByTestId('shell-rail');
		await waitFor(() => within(rail).getByRole('button', { name: 'Account menu, 1 invitation' }));
		expect(within(rail).getByTestId('invitations-badge').textContent).toBe('1');
		expect(avatars()).toHaveLength(1);
	});

	it('is one avatar on an expanded desktop shell too (the footer\'s)', async () => {
		render(Shell);
		const footer = await screen.findByTestId('shell-footer');
		await waitFor(() => within(footer).getByRole('button', { name: 'Account menu' }));
		expect(avatars()).toHaveLength(1);
	});
});

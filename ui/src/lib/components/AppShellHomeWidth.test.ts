import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import shellSrc from './AppShell.svelte?raw';

vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));
vi.mock('$app/navigation', async () => {
	const { fakeRoute } = await import('$lib/testing/fakePage.svelte');
	return { goto: vi.fn((to: string, o?: { replaceState?: boolean }) => fakeRoute.goto(to, o)), beforeNavigate: vi.fn(), afterNavigate: vi.fn(), invalidate: vi.fn(), invalidateAll: vi.fn() };
});
const api = vi.hoisted(() => ({ getMe: vi.fn(), listOrganizations: vi.fn(), listUsers: vi.fn(), listSessionInvitations: vi.fn() }));
vi.mock('$lib/api', async (importOriginal) => ({ ...((await importOriginal()) as object), ...api }));

import Shell from '$lib/testing/ShellHarness.svelte';
import { fakeRoute } from '$lib/testing/fakePage.svelte';
import { shell } from '$lib/shell.svelte';
import { NARROW_QUERY, narrow } from '$lib/narrow.svelte';

function viewport(phone: boolean) {
	vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === NARROW_QUERY && phone, addEventListener: () => {}, removeEventListener: () => {} }));
}

beforeEach(() => {
	localStorage.clear();
	shell.load();
	shell.showPane('main');
	viewport(false);
	api.getMe.mockReset().mockResolvedValue({ id: 'u-1', name: 'Ada', email: 'a@example.com', avatar: '', roles: [], multiple_organizations: false });
	api.listOrganizations.mockReset().mockResolvedValue([]);
	api.listUsers.mockReset().mockResolvedValue([]);
	api.listSessionInvitations.mockReset().mockResolvedValue([]);
});
afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
	narrow.watch();
});

describe('Home max width (IMM-3357)', () => {
	it('defines the token and caps the main track with it, the left track taking the rest', () => {
		const rule = /\.shell\.home:not\(\.phone\):not\(\.railed\) \{([^}]*)\}/.exec(shellSrc)?.[1] ?? '';
		expect(rule).toMatch(/grid-template-columns:\s*minmax\(var\(--left-w\), 1fr\) minmax\(0, var\(--session-max-width\)\)/);
	});

	it('marks Home with the cap, and no other route', async () => {
		fakeRoute.reset('https://huddle.test/');
		render(Shell);
		await screen.findByTestId('shell-footer');
		expect(document.querySelector('.shell')!.classList.contains('home')).toBe(true);
		cleanup();
		fakeRoute.reset('https://huddle.test/projects');
		render(Shell);
		await screen.findByTestId('shell-footer');
		expect(document.querySelector('.shell')!.classList.contains('home')).toBe(false);
	});
});

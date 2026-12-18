import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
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

describe('Home max width (IMM-3496, was IMM-3357)', () => {
	it('keeps the shell grid as the dragged width and 1fr, with no Home override', () => {
		expect(shellSrc).toMatch(/\.shell \{[^}]*grid-template-columns:\s*var\(--left-w\) minmax\(0, 1fr\)/);
		expect(shellSrc).not.toMatch(/minmax\(var\(--left-w\), 1fr\)/);
		expect(shellSrc).not.toMatch(/\.shell\.home:not\(\.phone\):not\(\.railed\) \{/);
	});

	it('caps the content column at the token, left-aligned in the main pane, with a free track on the right', () => {
		const main = /\.shell\.home:not\(\.phone\) \.main \{([^}]*)\}/.exec(shellSrc)?.[1] ?? '';
		expect(main).toMatch(/display:\s*grid/);
		expect(main).toMatch(/grid-template-columns:\s*minmax\(0, var\(--session-max-width\)\) minmax\(0, 1fr\)/);
		const content = /\.shell\.home:not\(\.phone\) \.main > \.content \{([^}]*)\}/.exec(shellSrc)?.[1] ?? '';
		expect(content).toMatch(/grid-column:\s*1/);
	});

	it('the divider sets the left pane width at a wide window', async () => {
		vi.stubGlobal('innerWidth', 1920);
		shell.resize();
		fakeRoute.reset('https://huddle.test/');
		render(Shell);
		await screen.findByTestId('shell-footer');
		const el = document.querySelector('.shell') as HTMLElement;
		expect(el.style.getPropertyValue('--left-w')).toBe('420px');
		const divider = screen.getByTestId('shell-divider');
		await fireEvent.keyDown(divider, { key: 'ArrowLeft' });
		expect(el.style.getPropertyValue('--left-w')).toBe('404px');
		await fireEvent.keyDown(divider, { key: 'End' });
		expect(el.style.getPropertyValue('--left-w')).toBe('560px');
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

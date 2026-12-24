import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';

vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));
vi.mock('$app/navigation', async () => {
	const { fakeRoute } = await import('$lib/testing/fakePage.svelte');
	return {
		goto: vi.fn((to: string, opts?: { replaceState?: boolean }) => fakeRoute.goto(to, opts)),
		beforeNavigate: vi.fn(),
		afterNavigate: vi.fn(),
		invalidate: vi.fn(),
		invalidateAll: vi.fn()
	};
});
const api = vi.hoisted(() => ({ getMe: vi.fn(), listOrganizations: vi.fn(), listUsers: vi.fn(), listSessionInvitations: vi.fn() }));
vi.mock('$lib/api', async (importOriginal) => ({ ...((await importOriginal()) as object), ...api }));

import Shell from '$lib/testing/ShellHarness.svelte';
import { fakeRoute } from '$lib/testing/fakePage.svelte';
import { orgSelection } from '$lib/orgSelection.svelte';
import { NARROW_QUERY } from '$lib/narrow.svelte';

beforeEach(() => {
	localStorage.clear();
	orgSelection.clear();
	fakeRoute.reset('https://huddle.test/');
});

describe('the shell for a signed-out visitor at home (IMM-3615)', () => {
	for (const phone of [false, true]) {
		it(`renders no side menu, rail, handle, divider or account corner on a ${phone ? 'phone' : 'desktop'}, only the page`, async () => {
			vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === NARROW_QUERY && phone, addEventListener: () => {}, removeEventListener: () => {} }));
			api.getMe.mockResolvedValue(null);
			render(Shell);
			await waitFor(() => expect(api.getMe).toHaveBeenCalled());
			await waitFor(() => expect(screen.queryByTestId('left-pane')).toBeNull());
			for (const id of ['main-pane', 'shell-edge', 'shell-divider', 'phone-bar', 'shell-footer']) expect(screen.queryByTestId(id)).toBeNull();
			expect(screen.queryByRole('button', { name: 'Account menu' })).toBeNull();
		});
	}
});

import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

import { goto } from '$app/navigation';
import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import { sessionRow } from '$lib/testing/sessionFixtures';
import { NARROW_QUERY, narrow } from '$lib/narrow.svelte';
import { shell } from '$lib/shell.svelte';

// IMM-3434: tapping the session that is already open collapses the side menu on a phone, as a tap on any other
// session does, and does not navigate to the page it is already on.
const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const OPEN = '11111111-1111-4111-8111-111111111111';
const OTHER = '22222222-2222-4222-8222-222222222222';
const props = () => ({
	controller,
	rows: [sessionRow({ id: OPEN, title: 'Open one' }), sessionRow({ id: OTHER, title: 'Other one' })],
	loaded: true,
	invites: [],
	onjoined: () => {},
	selectedID: OPEN
});
const rowLink = (name: string) => screen.getByRole('link', { name: new RegExp(name) });

let stopWatch: (() => void) | undefined;
beforeEach(() => {
	vi.mocked(goto).mockClear();
	vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 404, headers: { 'content-type': 'application/json' } })));
	// A phone: the narrow query matches, so the shell shows one pane at a time.
	vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === NARROW_QUERY, addEventListener: () => {}, removeEventListener: () => {} }));
	stopWatch = narrow.watch();
	shell.showPane('left');
});
afterEach(() => {
	cleanup();
	stopWatch?.();
	vi.unstubAllGlobals();
	shell.showPane('main');
});

describe('tapping the session already open (IMM-3434)', () => {
	it('collapses the side menu on a phone without navigating', async () => {
		render(SessionsList, props());
		expect(shell.pane).toBe('left');
		await fireEvent.click(rowLink('Open one'));
		expect(shell.pane).toBe('main');
		expect(goto).not.toHaveBeenCalled();
	});

	it('navigates to another session and collapses the menu, as before', async () => {
		render(SessionsList, props());
		await fireEvent.click(rowLink('Other one'));
		expect(goto).toHaveBeenCalledOnce();
		expect(vi.mocked(goto).mock.calls[0][0]).toContain(OTHER);
	});
});

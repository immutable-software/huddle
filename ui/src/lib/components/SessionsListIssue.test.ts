import { describe, it, expect, afterEach } from 'vitest';
import { cleanup, render } from '@testing-library/svelte';

import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import { sessionRow } from '$lib/testing/sessionFixtures';

// IMM-3303: the row's linked_issue is the issue chip of its RowChips.
const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const props = (rows: ReturnType<typeof sessionRow>[]) => ({ controller, rows, loaded: true, invites: [], onjoined: () => {} });
const chip = (id: string) => document.querySelector(`li[data-id="${id}"] [data-testid="issue-chip"]`) as HTMLElement | null;
afterEach(cleanup);

describe('the issue chip on a session row (IMM-3303)', () => {
	it('shows the key of linked_issue as a chip without a link while it has no url', () => {
		render(SessionsList, props([sessionRow({ id: 'a', linked_issue: { key: 'IMM-3303' } })]));
		expect(chip('a')!.textContent).toBe('IMM-3303');
		expect(chip('a')!.tagName).toBe('SPAN');
		expect(chip('a')!.getAttribute('aria-label')).toBe('Issue IMM-3303');
	});

	it('links the chip when linked_issue has an https url', () => {
		render(SessionsList, props([sessionRow({ id: 'a', linked_issue: { key: 'IMM-1', url: 'https://linear.app/x/issue/IMM-1' } })]));
		expect(chip('a')!.getAttribute('href')).toBe('https://linear.app/x/issue/IMM-1');
	});

	it('shows no chip without linked_issue, and never links an unsafe url', () => {
		render(SessionsList, props([sessionRow({ id: 'a' }), sessionRow({ id: 'b', linked_issue: { key: 'IMM-2', url: 'javascript:alert(1)' } })]));
		expect(chip('a')).toBeNull();
		expect(chip('b')).toBeNull();
	});
});

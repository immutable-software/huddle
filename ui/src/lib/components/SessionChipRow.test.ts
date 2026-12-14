import { describe, it, expect, afterEach, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';

import SessionChipRow from './SessionChipRow.svelte';
import source from './SessionChipRow.svelte?raw';

// IMM-3358: the pips of the session header's second row, on a phone and a desktop.
const pr = { number: 233, url: 'https://github.com/acme/web/pull/233', repository: 'acme/web', state: 'open' } as const;
const NOW = Date.parse('2026-12-14T12:00:00Z');
const merged = (agoMs: number) => ({ ...pr, state: 'merged', merged_at: new Date(NOW - agoMs).toISOString() }) as const;
const issue = { key: 'IMM-1234', url: 'https://linear.app/x/issue/IMM-1234' };
afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

describe('SessionChipRow pips (IMM-3358)', () => {
	it('renders nothing when the session has none', () => {
		render(SessionChipRow, {});
		expect(screen.queryByTestId('session-chips')).toBeNull();
	});

	it('shows the branch pip when there is a branch and no pull request', () => {
		render(SessionChipRow, { branch: 'feat/x' });
		expect(screen.getByTestId('session-branch').textContent).toBe('feat/x');
		expect(screen.queryByTestId('pr-chip')).toBeNull();
	});

	it('hides the branch pip once the session has a pull request, in any state', () => {
		for (const p of [pr, { ...pr, state: 'closed' }, merged(60_000)] as const) {
			const { unmount } = render(SessionChipRow, { branch: 'feat/x', pr: p });
			expect(screen.queryByTestId('session-branch')).toBeNull();
			unmount();
		}
	});

	it('shows an open pull request as a green pip with its number, linking to GitHub', () => {
		render(SessionChipRow, { pr });
		const chip = screen.getByTestId('pr-chip');
		expect(chip.textContent).toBe('233');
		expect(chip.getAttribute('data-state')).toBe('open');
		expect(chip.getAttribute('href')).toBe(pr.url);
		expect(chip.querySelector('svg')).toBeTruthy();
		expect(source).toMatch(/\.chip\.pr\[data-state='open'\] \{\s*color: var\(--tone-green\);/);
	});

	it('shows a pull request merged in the last 5 minutes as a purple pip, and drops it after 5 minutes', async () => {
		vi.useFakeTimers({ now: NOW });
		render(SessionChipRow, { pr: merged(60_000) });
		expect(screen.getByTestId('pr-chip').getAttribute('data-state')).toBe('merged');
		expect(source).toMatch(/\.chip\.pr\[data-state='merged'\] \{\s*color: var\(--tone-purple\);/);
		// 4 of the remaining 4 minutes: still there just before the 5 minute mark.
		await vi.advanceTimersByTimeAsync(3 * 60_000);
		expect(screen.queryByTestId('pr-chip')).not.toBeNull();
		await vi.advanceTimersByTimeAsync(60_000 + 1000);
		expect(screen.queryByTestId('pr-chip')).toBeNull();
		expect(screen.queryByTestId('session-chips')).toBeNull();
	});

	it('shows no pip for a pull request merged more than 5 minutes ago, one merged with no time, or a closed one', () => {
		vi.useFakeTimers({ now: NOW });
		for (const p of [merged(6 * 60_000), { ...pr, state: 'merged' }, { ...pr, state: 'closed' }] as const) {
			const { unmount } = render(SessionChipRow, { pr: p });
			expect(screen.queryByTestId('pr-chip')).toBeNull();
			unmount();
		}
	});

	it('shows no pip for an unsafe pull request or issue address, and keeps the key without a link', () => {
		render(SessionChipRow, { pr: { ...pr, url: 'http://evil.test/x' }, issue: { key: 'X-1', url: 'javascript:alert(1)' } });
		expect(screen.queryByTestId('pr-chip')).toBeNull();
		const i = screen.getByTestId('issue-chip');
		expect(i.textContent).toBe('X-1');
		expect(i.getAttribute('href')).toBeNull();
	});

	it('shows the issue key as a grey pip linking to the issue, with a stage hook for IMM-3362', () => {
		render(SessionChipRow, { issue });
		const chip = screen.getByTestId('issue-chip');
		expect(chip.textContent).toBe('IMM-1234');
		expect(chip.getAttribute('href')).toBe(issue.url);
		expect(chip.getAttribute('data-stage')).toBe('none');
		expect(source).toMatch(/\.chip\.issue \{\s*color: var\(--tone-gray\);/);
	});

	it('shows an issue without an address as a plain pip', () => {
		render(SessionChipRow, { issue: { key: 'IMM-9' } });
		expect(screen.getByTestId('issue-chip').getAttribute('href')).toBeNull();
	});

	it('reads the issue stage when the API has one', () => {
		render(SessionChipRow, { issue: { ...issue, state: 'in_review' } });
		expect(screen.getByTestId('issue-chip').getAttribute('data-stage')).toBe('in_review');
	});

	it('orders the pull request, issue, branch and labels as separate pips', () => {
		render(SessionChipRow, { pr, issue, branch: 'feat/x', labels: [{ name: 'bug', color: 'red' }, { name: 'ui' }] });
		const row = screen.getByTestId('session-chips');
		// The branch is hidden by the pull request: pr, issue, labels.
		expect(Array.from(row.children).map((c) => (c as HTMLElement).dataset.kind)).toEqual(['pr', 'issue', 'label', 'label']);
		expect(screen.getAllByTestId('label-chip').map((l) => l.dataset.tone)).toEqual(['red', 'gray']);
	});

	it('gives a long branch its full name as a title and the button a name', () => {
		const branch = 'fix/avatar-upload-that-is-very-long';
		render(SessionChipRow, { branch });
		const b = screen.getByTestId('session-branch');
		expect(b.getAttribute('title')).toBe(branch);
		expect(b.getAttribute('aria-label')).toBe(`Branch ${branch}, copy the name`);
	});

	it('does not overlap or scroll: pips wrap, are cut with an ellipsis and use no negative margins', () => {
		expect(source).toMatch(/flex-wrap:\s*wrap/);
		expect(source).toMatch(/text-overflow:\s*ellipsis/);
		expect(source).not.toMatch(/margin-left:\s*-/);
		expect(source).not.toMatch(/overflow-x:\s*(auto|scroll)/);
	});
});

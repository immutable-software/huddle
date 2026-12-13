import { describe, it, expect, afterEach } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';

import SessionChipRow from './SessionChipRow.svelte';
import source from './SessionChipRow.svelte?raw';

// IMM-3313: the session view's chip row, under the top bar on a phone and a desktop.
const pr = { number: 233, url: 'https://github.com/acme/web/pull/233', repository: 'acme/web', state: 'open' } as const;
const all = { pr, branch: 'fix/avatar-upload-that-is-very-long', issue: { key: 'IMM-1234', url: 'https://linear.app/x/issue/IMM-1234' }, labels: [{ name: 'bug', color: 'red' }, { name: 'ui' }] };
afterEach(cleanup);

describe('SessionChipRow (IMM-3313)', () => {
	it('renders nothing when the session has none', () => {
		render(SessionChipRow, {});
		expect(screen.queryByTestId('session-chips')).toBeNull();
	});

	it('renders nothing for an unsafe pull request and issue address', () => {
		render(SessionChipRow, { pr: { ...pr, url: 'http://evil.test/x' }, issue: { key: 'X-1', url: 'javascript:alert(1)' } });
		expect(screen.queryByTestId('session-chips')).toBeNull();
	});

	it('renders only what is present', () => {
		render(SessionChipRow, { branch: 'feat/x' });
		expect(screen.getByTestId('session-branch').textContent).toBe('feat/x');
		expect(screen.queryByTestId('pr-chip')).toBeNull();
		expect(screen.queryByTestId('issue-chip')).toBeNull();
		expect(screen.queryByTestId('label-chip')).toBeNull();
	});

	it('renders the pull request, issue, branch and labels as separate chips, in that order', () => {
		render(SessionChipRow, all);
		const row = screen.getByTestId('session-chips');
		expect(Array.from(row.children).map((c) => (c as HTMLElement).dataset.kind)).toEqual(['pr', 'issue', 'branch', 'label', 'label']);
		expect(screen.getByTestId('pr-chip').getAttribute('href')).toBe(pr.url);
		expect(screen.getByTestId('pr-chip').textContent).toContain('233');
		expect(screen.getByTestId('issue-chip').textContent).toBe('IMM-1234');
		expect(screen.getAllByTestId('label-chip').map((l) => l.dataset.tone)).toEqual(['red', 'gray']);
	});

	it('gives a long branch its full name as a title and the button a name', () => {
		render(SessionChipRow, all);
		const b = screen.getByTestId('session-branch');
		expect(b.getAttribute('title')).toBe(all.branch);
		expect(b.getAttribute('aria-label')).toBe(`Branch ${all.branch}, copy the name`);
	});

	it('does not overlap or scroll: chips wrap, are cut with an ellipsis and use no negative margins', () => {
		const src = source;
		expect(src).toMatch(/flex-wrap:\s*wrap/);
		expect(src).toMatch(/text-overflow:\s*ellipsis/);
		expect(src).not.toMatch(/margin-left:\s*-/);
		expect(src).not.toMatch(/overflow-x:\s*(auto|scroll)/);
	});
});

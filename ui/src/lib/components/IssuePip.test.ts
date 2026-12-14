import { describe, it, expect, afterEach, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';

import SessionChipRow from './SessionChipRow.svelte';
import RowChips from './RowChips.svelte';
import IssuePip from './IssuePip.svelte';
import source from './IssuePip.svelte?raw';
import type { PipIssue } from '$lib/issuePip.svelte';

// IMM-3373: the issue pip is coloured by the stage of the linked issue, in the session header and on the row.
const NOW = Date.parse('2026-12-14T12:00:00Z');
const url = 'https://linear.app/x/issue/IMM-1234';
type Stage = 'todo' | 'in_progress' | 'blocked' | 'in_review' | 'done' | 'canceled';
const issueAt = (stage: Stage, name = 'Some State', agoMs?: number) => ({
	key: 'IMM-1234',
	url,
	state: { stage, name, ...(agoMs === undefined ? {} : { since: new Date(NOW - agoMs).toISOString() }) }
});

// The header and the row show the same pip, so each case runs against both.
const hosts = [
	['the session header', (issue: PipIssue) => render(SessionChipRow, { issue })],
	['the row chips', (issue: PipIssue) => render(RowChips, { issue, mobile: false })]
] as const;
const pip = () => screen.getByTestId('issue-chip');

afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

describe.each(hosts)('issue pip in %s', (_n, draw) => {
	it.each([
		['blocked', 'Blocked'],
		['in_progress', 'In Progress'],
		['in_review', 'In Review'],
		['todo', 'Todo'],
		['done', 'Done'],
		['canceled', 'Canceled']
	] as const)('carries the %s stage', (stage, name) => {
		draw(issueAt(stage, name));
		expect(pip().getAttribute('data-stage')).toBe(stage);
	});

	it('shows a check for done and a cross for canceled, and no glyph for the others', () => {
		draw(issueAt('done', 'Done'));
		expect(pip().querySelector('svg[data-glyph="check"]')).not.toBeNull();
		cleanup();
		draw(issueAt('canceled', 'Canceled'));
		expect(pip().querySelector('svg[data-glyph="cross"]')).not.toBeNull();
		cleanup();
		draw(issueAt('in_progress', 'In Progress'));
		expect(pip().querySelector('svg')).toBeNull();
	});

	it('falls back to the grey key with no state', () => {
		draw({ key: 'IMM-1234', url });
		expect(pip().getAttribute('data-stage')).toBe('none');
		expect(pip().textContent?.trim()).toBe('IMM-1234');
		expect(pip().getAttribute('aria-label')).toBe('Issue IMM-1234');
	});

	it('links to the issue url and names the stage and the raw state name', () => {
		draw(issueAt('in_review', 'Ready for Review'));
		expect(pip().getAttribute('href')).toBe(url);
		expect(pip().getAttribute('title')).toBe('Issue IMM-1234, in review, state Ready for Review');
		expect(pip().getAttribute('aria-label')).toBe('Issue IMM-1234, in review, state Ready for Review');
	});

	it('is plain text, not a link, without a url', () => {
		draw({ key: 'IMM-1', state: { stage: 'blocked', name: 'Blocked' } });
		expect(pip().getAttribute('href')).toBeNull();
		expect(pip().getAttribute('aria-label')).toBe('Issue IMM-1, blocked, state Blocked');
	});

	it('shows a done issue for 5 minutes after state.since, then hides it on a timer', async () => {
		vi.useFakeTimers();
		vi.setSystemTime(NOW);
		draw(issueAt('done', 'Done', 4 * 60 * 1000));
		expect(screen.queryByTestId('issue-chip')).not.toBeNull();
		await vi.advanceTimersByTimeAsync(59 * 1000);
		expect(screen.queryByTestId('issue-chip')).not.toBeNull();
		await vi.advanceTimersByTimeAsync(2 * 1000);
		await tick();
		expect(screen.queryByTestId('issue-chip')).toBeNull();
	});

	it('does not draw a done issue that finished more than 5 minutes ago', () => {
		vi.useFakeTimers();
		vi.setSystemTime(NOW);
		draw(issueAt('done', 'Done', 6 * 60 * 1000));
		expect(screen.queryByTestId('issue-chip')).toBeNull();
	});

	it('never hides a canceled or in progress issue by age', () => {
		vi.useFakeTimers();
		vi.setSystemTime(NOW);
		draw(issueAt('canceled', 'Canceled', 60 * 60 * 1000));
		expect(screen.queryByTestId('issue-chip')).not.toBeNull();
	});
});

describe('IssuePip colours', () => {
	it('uses theme tokens: orange, amber, green, and grey for todo, done and canceled', () => {
		expect(source).toMatch(/data-stage='blocked'\] \{ color: var\(--tone-orange\); \}/);
		expect(source).toMatch(/data-stage='in_progress'\] \{ color: var\(--tone-amber\); \}/);
		expect(source).toMatch(/data-stage='in_review'\] \{ color: var\(--tone-green\); \}/);
		expect(source).toMatch(/data-stage='todo'\],\s*\.issue\[data-stage='done'\],\s*\.issue\[data-stage='canceled'\] \{ color: var\(--tone-gray\); \}/);
		expect(source).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
	});

	it('renders standalone', () => {
		render(IssuePip, { issue: issueAt('blocked', 'Blocked') });
		expect(pip().getAttribute('data-stage')).toBe('blocked');
	});
});

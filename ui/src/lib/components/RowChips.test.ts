import { describe, it, expect, afterEach } from 'vitest';
import { cleanup, render, screen, fireEvent } from '@testing-library/svelte';
import { readFile } from 'node:fs/promises';

import RowChips from './RowChips.svelte';

// IMM-3308: the chips of a row overlap at rest and fan out on hover or focus; desktop only.
const pr = { number: 42, url: 'https://github.com/acme/web/pull/42', repository: 'acme/web', state: 'open' } as const;
const all = { pr, branch: 'fix/avatar', issue: { key: 'IMM-1234', url: 'https://linear.app/x/issue/IMM-1234' }, labels: [{ name: 'bug', color: 'red' }, { name: 'ui' }] };
const stack = () => screen.getByTestId('row-chip-stack');
afterEach(cleanup);

describe('RowChips (IMM-3308)', () => {
	it('renders nothing when there is no data', () => {
		render(RowChips, { mobile: false });
		expect(screen.queryByTestId('row-chip-stack')).toBeNull();
	});

	it('renders the chips for the data present', () => {
		render(RowChips, { mobile: false, branch: 'feat/x' });
		expect(screen.getByTestId('row-branch').textContent).toBe('feat/x');
		expect(screen.queryByTestId('pr-chip')).toBeNull();
		expect(screen.queryByTestId('issue-chip')).toBeNull();
		expect(screen.queryByTestId('label-chip')).toBeNull();
	});

	it('renders PR, branch, issue and labels together', () => {
		render(RowChips, { mobile: false, ...all });
		expect(screen.getByTestId('pr-chip').getAttribute('href')).toBe(pr.url);
		expect(screen.getByTestId('row-branch')).toBeTruthy();
		expect(screen.getByTestId('issue-chip').getAttribute('href')).toBe(all.issue.url);
		const labels = screen.getAllByTestId('label-chip');
		expect(labels.map((l) => l.textContent)).toEqual(['bug', 'ui']);
		expect(labels[0].dataset.tone).toBe('red');
		expect(labels[1].dataset.tone).toBe('gray');
	});

	it('shows an issue with no link as a plain named chip (IMM-3303)', () => {
		render(RowChips, { mobile: false, issue: { key: 'IMM-9', url: '' } });
		const c = screen.getByTestId('issue-chip');
		expect(c.textContent).toBe('IMM-9');
		expect(c.getAttribute('href')).toBeNull();
		expect(c.getAttribute('aria-label')).toBe('Issue IMM-9');
	});

	it('makes the PR and the issue separate focusable links with names', () => {
		render(RowChips, { mobile: false, ...all });
		const links = screen.getAllByRole('link');
		expect(links).toHaveLength(2);
		for (const l of links) {
			expect(l.getAttribute('tabindex')).not.toBe('-1');
			expect(l.getAttribute('title') || l.textContent).toBeTruthy();
		}
		expect(screen.getByRole('link', { name: /IMM-1234/ })).toBeTruthy();
		expect(screen.getByRole('button', { name: /Branch fix\/avatar/ })).toBeTruthy();
	});

	it('is overlapped at rest and fanned on hover, back on leave', async () => {
		render(RowChips, { mobile: false, ...all });
		expect(stack().dataset.fanned).toBe('false');
		await fireEvent.pointerEnter(stack(), { pointerType: 'mouse' });
		expect(stack().dataset.fanned).toBe('true');
		expect(stack().classList.contains('fanned')).toBe(true);
		await fireEvent.pointerLeave(stack(), { pointerType: 'mouse' });
		expect(stack().dataset.fanned).toBe('false');
	});

	it('stays closed while the pointer is elsewhere on the row (IMM-3477)', async () => {
		const row = document.body.appendChild(document.createElement('div'));
		row.dataset.testid = 'session-row';
		render(RowChips, { target: row, props: { mobile: false, ...all } });
		await fireEvent.pointerEnter(row, { pointerType: 'mouse' });
		expect(stack().dataset.fanned).toBe('false');
		await fireEvent.pointerEnter(stack(), { pointerType: 'mouse' });
		expect(stack().dataset.fanned).toBe('true');
		row.remove();
	});

	it('fans out on keyboard focus', async () => {
		render(RowChips, { mobile: false, ...all });
		await fireEvent.focusIn(screen.getByTestId('issue-chip'));
		expect(stack().dataset.fanned).toBe('true');
		await fireEvent.focusOut(screen.getByTestId('issue-chip'));
		expect(stack().dataset.fanned).toBe('false');
	});

	it('uses the first touch tap to fan out, and follows the link on the second', async () => {
		render(RowChips, { mobile: false, ...all });
		const link = screen.getByTestId('issue-chip');
		await fireEvent.pointerDown(link, { pointerType: 'touch' });
		expect(await fireEvent.click(link)).toBe(false);
		expect(stack().dataset.fanned).toBe('true');
		await fireEvent.pointerDown(link, { pointerType: 'touch' });
		expect(await fireEvent.click(link)).toBe(true);
	});

	it('shows no chips at phone width', () => {
		render(RowChips, { mobile: true, ...all });
		expect(screen.queryByTestId('row-chip-stack')).toBeNull();
	});

	it('stops the animation for reduced motion and overlays with a solid background', async () => {
		const css = await readFile('src/lib/components/RowChips.svelte', 'utf8');
		expect(css).toMatch(/@media \(prefers-reduced-motion: reduce\) \{[^}]*transition: none;/);
		expect(css).toMatch(/ease-in-out/);
		expect(css).toMatch(/\.item \{[^}]*background: var\(--surface\);/);
	});
});

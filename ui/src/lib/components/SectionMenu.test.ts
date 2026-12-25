import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { readFileSync } from 'node:fs';

const nav = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => nav);

import SectionMenu from './SectionMenu.svelte';
import type { SectionMenuItem } from '$lib/sectionMenu';

const items: SectionMenuItem[] = [
	{ key: 'a', label: 'Alpha', href: '/s/a', current: true },
	{ key: 'b', label: 'Beta', href: '/s/b' },
	{ key: 'c', label: 'Gamma', href: '/s/c', group: 'More' },
	{ key: 'd', label: 'Delta', href: '/s/d', group: 'More' }
];

beforeEach(() => nav.goto.mockReset());
afterEach(cleanup);

const mount = (list = items) => render(SectionMenu, { title: 'Things', label: 'Thing sections', items: list });

describe('the section menu (IMM-2941)', () => {
	it('has no Back row: the Settings bar goes up and closes (IMM-3618)', () => {
		mount();
		const menu = screen.getByRole('navigation', { name: 'Thing sections' });
		expect(within(menu).queryByRole('button')).toBeNull();
		expect(within(menu).getByText('Things')).toBeTruthy();
	});

	it('lists the entries as links to their own addresses, the open one marked current', () => {
		mount();
		const links = within(screen.getByRole('list')).getAllByRole('link');
		expect(links.map((a) => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-current')])).toEqual([
			['Alpha', '/s/a', 'page'],
			['Beta', '/s/b', null],
			['Gamma', '/s/c', null],
			['Delta', '/s/d', null]
		]);
	});

	it('names the list by the section title', () => {
		mount();
		expect(screen.getByRole('list', { name: 'Things' })).toBeTruthy();
	});

	it('draws a group label once, over the first entry of the group', () => {
		mount();
		expect(screen.getAllByText('More')).toHaveLength(1);
		const labels = Array.from(screen.getByRole('list').children).map((li) => li.textContent?.trim());
		expect(labels).toEqual(['Alpha', 'Beta', 'More', 'Gamma', 'Delta']);
	});

	it('draws no group label where no entry has a group', () => {
		mount(items.slice(0, 2));
		expect(screen.getByRole('list').children).toHaveLength(2);
	});

	it('keeps 44px targets for every entry, and marks the open one by more than colour', () => {
		const src = readFileSync('src/lib/components/SectionMenu.svelte', 'utf8');
		expect(/\ba\s*{[^}]*min-height:\s*var\(--touch, 44px\)/.test(src)).toBe(true);
		expect(/a\[aria-current='page'\]\s*{[^}]*box-shadow: inset 3px/.test(src)).toBe(true);
		expect(/@media \(forced-colors: active\)/.test(src)).toBe(true);
	});

	it('wraps long names instead of widening the pane (390px)', () => {
		const src = readFileSync('src/lib/components/SectionMenu.svelte', 'utf8');
		expect(/\ba\s*{[^}]*overflow-wrap: anywhere/.test(src)).toBe(true);
		expect(/\.section-menu\s*{[^}]*min-width: 0/.test(src)).toBe(true);
	});
});

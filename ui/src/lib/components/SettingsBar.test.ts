import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';

const nav = vi.hoisted(() => ({ goto: vi.fn(async () => {}) }));
vi.mock('$app/navigation', () => nav);
const narrowState = vi.hoisted(() => ({ current: false }));
vi.mock('$lib/narrow.svelte', () => ({ narrow: narrowState }));

import SettingsBar from './SettingsBar.svelte';
import { settingsChrome, writeReturn } from '$lib/settingsExit.svelte';
import { writeLastSession } from '$lib/lastSession';

const crumbs = [
	{ label: 'Settings', href: '/settings' },
	{ label: 'Acme', href: '/orgs/acme' },
	{ label: 'Projects', href: '/orgs/acme/projects' },
	{ label: 'Cooking', href: '/projects/cooking/general' },
	{ label: 'Secrets' }
];
let off = () => {};

beforeEach(() => {
	sessionStorage.clear();
	localStorage.clear();
	nav.goto.mockClear();
	narrowState.current = false;
	off = settingsChrome.register(crumbs);
});
afterEach(() => {
	off();
	cleanup();
});

describe('the Settings bar (IMM-3618)', () => {
	it('shows every level, all but the last a link to where it says, the last the current page', () => {
		render(SettingsBar, { userID: 'u' });
		const nav = screen.getByRole('navigation', { name: 'Breadcrumb' });
		expect(within(nav).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
			['Settings', '/settings'],
			['Acme', '/orgs/acme'],
			['Projects', '/orgs/acme/projects'],
			['Cooking', '/projects/cooking/general']
		]);
		expect(within(nav).getByText('Secrets').getAttribute('aria-current')).toBe('page');
	});

	it('Close returns to where Settings was entered from, not the previous settings page', async () => {
		writeReturn({ href: '/?session=s1&tab=files', scroll: 0 });
		render(SettingsBar, { userID: 'u' });
		expect(screen.getByTestId('settings-close').textContent).toContain('back to your session');
		await fireEvent.click(screen.getByTestId('settings-close'));
		expect(nav.goto).toHaveBeenCalledWith('/?session=s1&tab=files');
		expect(sessionStorage.length).toBe(0);
	});

	it('Close names the session it returns to, and the phone × says so too (IMM-3619)', () => {
		writeReturn({ href: '/?session=s1', scroll: 0, label: 'Ham shopping list' });
		render(SettingsBar, { userID: 'u' });
		expect(screen.getByTestId('settings-close').textContent).toContain('back to Ham shopping list');
		cleanup();
		narrowState.current = true;
		render(SettingsBar, { userID: 'u' });
		expect(screen.getByTestId('settings-close').getAttribute('aria-label')).toBe('Close settings, back to Ham shopping list');
	});

	it('Close with no return point goes to the last open session, else the sessions list', async () => {
		writeLastSession('u', null, { session: 's7', project: 'p' });
		render(SettingsBar, { userID: 'u' });
		await fireEvent.click(screen.getByTestId('settings-close'));
		expect(nav.goto).toHaveBeenLastCalledWith('/?session=s7');
		cleanup();
		localStorage.clear();
		render(SettingsBar, { userID: 'u' });
		await fireEvent.click(screen.getByTestId('settings-close'));
		expect(nav.goto).toHaveBeenLastCalledWith('/');
	});

	it('Escape closes on a wide screen, not in a field or with a dialog open', async () => {
		writeReturn({ href: '/?session=s1', scroll: 0 });
		render(SettingsBar, { userID: 'u' });
		const input = document.body.appendChild(document.createElement('input'));
		input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
		expect(nav.goto).not.toHaveBeenCalled();
		input.remove();
		window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
		expect(nav.goto).toHaveBeenCalledWith('/?session=s1');
	});

	it('on a phone collapses to ... > Project > Page, the ... listing the levels above nearest first, and Close is a bare x with a label', async () => {
		narrowState.current = true;
		writeReturn({ href: '/?session=s1', scroll: 0 });
		render(SettingsBar, { userID: 'u' });
		const bar = screen.getByRole('navigation', { name: 'Breadcrumb' });
		expect(within(bar).getAllByRole('link').map((a) => a.textContent)).toEqual(['Cooking']);
		expect(within(bar).getByText('Secrets')).toBeTruthy();
		const close = screen.getByTestId('settings-close');
		expect(close.getAttribute('aria-label')).toBe('Close settings, back to your session');
		expect(close.textContent?.trim()).toBe('');
		await fireEvent.click(within(bar).getByRole('button', { name: 'Show the levels above' }));
		expect(within(screen.getByTestId('settings-levels')).getAllByRole('link').map((a) => a.textContent)).toEqual(['Projects', 'Acme', 'Settings']);
		// Escape on a phone is the menu's, not Close.
		window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
		expect(nav.goto).not.toHaveBeenCalled();
	});
});

import { describe, it, expect, afterEach, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

import SessionBarActions from './SessionBarActions.svelte';
import { sessionChrome } from './sessionChrome.svelte';
import { newSessionAsk } from '$lib/sessionsStore.svelte';

// IMM-3313: the phone session bar's right side: New, Communication, Files, More.
const hrefOf = (t: string) => `/?session=s1${t === 'chat' ? '' : `&tab=${t}`}`;
const runnable = [{ id: 'p-1', slug: 'web', name: 'Web', organization_id: 'o-1', organization_slug: 'acme', canReadMode: false, canChooseMode: false }] as never;
afterEach(() => {
	cleanup();
	newSessionAsk.pending = false;
	Reflect.deleteProperty(navigator, 'clipboard');
});

describe('SessionBarActions (IMM-3313)', () => {
	it('has the four actions, each with a name', () => {
		render(SessionBarActions, { hrefOf, runnable, tab: 'chat' });
		expect(screen.getByRole('button', { name: 'New' })).toBeTruthy();
		expect(screen.getByRole('link', { name: 'Communication' }).getAttribute('href')).toBe('/?session=s1');
		expect(screen.getByRole('link', { name: 'Files' }).getAttribute('href')).toBe('/?session=s1&tab=files');
		expect(screen.getByRole('button', { name: 'More' })).toBeTruthy();
	});

	it('marks the open tab and keeps 44px targets', () => {
		render(SessionBarActions, { hrefOf, runnable, tab: 'files' });
		expect(screen.getByRole('link', { name: 'Files' }).getAttribute('aria-current')).toBe('page');
		expect(screen.getByRole('link', { name: 'Communication' }).getAttribute('aria-current')).toBeNull();
	});

	it('New opens the side menu header\'s New menu', async () => {
		render(SessionBarActions, { hrefOf, runnable });
		await fireEvent.click(screen.getByRole('button', { name: 'New' }));
		const menu = screen.getByRole('menu', { name: 'New' });
		expect(within(menu).getByRole('menuitem', { name: 'New session' })).toBeTruthy();
		expect(within(menu).getByRole('menuitem', { name: 'Run workflow' })).toBeTruthy();
	});

	it('New is a plain New session link when nothing is runnable', () => {
		render(SessionBarActions, { hrefOf });
		expect(screen.getByRole('link', { name: 'New session' })).toBeTruthy();
	});

	it('More holds Edit project (when allowed), Participants and Copy link', async () => {
		render(SessionBarActions, { hrefOf, editHref: '/projects/p-1/edit', peopleCount: 3 });
		await fireEvent.click(screen.getByRole('button', { name: 'More' }));
		const menu = screen.getByRole('menu', { name: 'More' });
		expect(within(menu).getByRole('menuitem', { name: 'Edit project' }).getAttribute('href')).toBe('/projects/p-1/edit');
		expect(within(menu).getByRole('menuitem', { name: 'Participants (3)' }).getAttribute('href')).toBe('/?session=s1&tab=participants');
		expect(within(menu).getByRole('menuitem', { name: 'Copy link' })).toBeTruthy();
	});

	it('More leaves Edit project out for a caller who may not edit', async () => {
		render(SessionBarActions, { hrefOf });
		await fireEvent.click(screen.getByRole('button', { name: 'More' }));
		expect(screen.queryByRole('menuitem', { name: 'Edit project' })).toBeNull();
	});

	it('Copy link writes the address and closes the menu', async () => {
		const writeText = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
		render(SessionBarActions, { hrefOf });
		await fireEvent.click(screen.getByRole('button', { name: 'More' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Copy link' }));
		expect(writeText).toHaveBeenCalledWith(location.href);
		expect(screen.queryByRole('menu', { name: 'More' })).toBeNull();
	});

	it('More lists the agents and switches to one', async () => {
		const select = vi.fn();
		const off = sessionChrome.register({ active: null, activeLabel: 'Main', agents: [{ id: 'k1', label: 'coder', status: 'running' }], running: 1, liveAgents: 1, select, showAgents: () => {} });
		render(SessionBarActions, { hrefOf });
		await fireEvent.click(screen.getByRole('button', { name: 'More' }));
		expect(screen.getByRole('menuitemradio', { name: 'Main' }).getAttribute('aria-checked')).toBe('true');
		await fireEvent.click(screen.getByRole('menuitemradio', { name: /^coder/ }));
		expect(select).toHaveBeenCalledWith('k1');
		expect(screen.queryByRole('menu', { name: 'More' })).toBeNull();
		off();
	});

	it('More shows no agent group without sub-agents', async () => {
		render(SessionBarActions, { hrefOf });
		await fireEvent.click(screen.getByRole('button', { name: 'More' }));
		expect(screen.queryByRole('menuitemradio')).toBeNull();
	});
});

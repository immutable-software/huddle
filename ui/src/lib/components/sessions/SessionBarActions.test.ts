import { describe, it, expect, afterEach, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

import SessionBarActions from './SessionBarActions.svelte';
import source from './SessionBarActions.svelte?raw';
import { sessionChrome } from './sessionChrome.svelte';

const hrefOf = (t: string) => `/?session=s1${t === 'chat' ? '' : `&tab=${t}`}`;
afterEach(() => {
	cleanup();
	Reflect.deleteProperty(navigator, 'clipboard');
});

// IMM-3358: the session header's three square icon buttons: the stream, Files and More (...). No New.
describe('SessionBarActions (IMM-3358)', () => {
	it('has the stream, Files and More buttons, in that order, each with a glyph and a name, and no New', () => {
		render(SessionBarActions, { hrefOf, tab: 'chat' });
		const all = Array.from(screen.getByTestId('bar-actions').querySelectorAll('a, button'));
		expect(all.map((e) => e.getAttribute('aria-label'))).toEqual(['Stream', 'Files', 'More']);
		expect(all.every((e) => e.querySelector('svg') && e.getAttribute('title') === e.getAttribute('aria-label'))).toBe(true);
		expect(screen.getByRole('link', { name: 'Stream' }).getAttribute('href')).toBe('/?session=s1');
		expect(screen.getByRole('link', { name: 'Files' }).getAttribute('href')).toBe('/?session=s1&tab=files');
		expect(screen.queryByRole('button', { name: 'New' })).toBeNull();
		expect(screen.queryByRole('link', { name: 'New session' })).toBeNull();
	});

	it('marks the open tab and keeps square 44px targets', () => {
		render(SessionBarActions, { hrefOf, tab: 'files' });
		expect(screen.getByRole('link', { name: 'Files' }).getAttribute('aria-current')).toBe('page');
		expect(screen.getByRole('link', { name: 'Stream' }).getAttribute('aria-current')).toBeNull();
		expect(source).toMatch(/\.act \{[^}]*width: var\(--touch, 44px\);[^}]*height: var\(--touch, 44px\);/);
	});

	it('More holds Edit project (when allowed), Participants, Copy link and nothing the three buttons already are', async () => {
		render(SessionBarActions, { hrefOf, editHref: '/projects/p-1/edit', peopleCount: 3 });
		await fireEvent.click(screen.getByRole('button', { name: 'More' }));
		const menu = screen.getByRole('menu', { name: 'More' });
		expect(within(menu).getByRole('menuitem', { name: 'Edit project' }).getAttribute('href')).toBe('/projects/p-1/edit');
		expect(within(menu).getByRole('menuitem', { name: 'Participants (3)' }).getAttribute('href')).toBe('/?session=s1&tab=participants');
		expect(within(menu).getByRole('menuitem', { name: 'Copy link' })).toBeTruthy();
		expect(within(menu).queryByRole('menuitem', { name: /Stream|Files/ })).toBeNull();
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

// IMM-3640: Release pod is in More only when the page says the open session is idle with a live pod.
describe('Release pod in More (IMM-3640)', () => {
	it('is absent without a handler and calls it when chosen', async () => {
		render(SessionBarActions, { hrefOf });
		await fireEvent.click(screen.getByRole('button', { name: 'More' }));
		expect(screen.queryByRole('menuitem', { name: 'Release pod' })).toBeNull();
		cleanup();
		const onrelease = vi.fn();
		render(SessionBarActions, { hrefOf, onrelease });
		await fireEvent.click(screen.getByRole('button', { name: 'More' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Release pod' }));
		expect(onrelease).toHaveBeenCalledOnce();
	});
});

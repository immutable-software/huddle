import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';

const nav = vi.hoisted(() => ({ goto: vi.fn() }));
vi.mock('$app/navigation', () => nav);
const route = vi.hoisted(() => ({ page: { url: new URL('http://x/') } }));
vi.mock('$app/state', () => route);

import SectionMenu from './SectionMenu.svelte';

const items = [{ key: 'a', label: 'Alpha', href: '/s/a', current: true }];
const mount = () => render(SectionMenu, { title: 'Things', label: 'Thing sections', items });

beforeEach(() => nav.goto.mockReset());
afterEach(cleanup);

describe('the side menu Back follows the route (IMM-3389)', () => {
	it.each([
		['/projects/research/files?path=a&org=acme', '/projects'],
		['/acme/research/sessions', '/projects'],
		['/projects', '/orgs'],
		['/orgs/acme/providers', '/orgs'],
		['/settings/mcp-servers', '/'],
		['/account/tokens', '/']
	])('from %s, Back and Escape go to %s', async (path, target) => {
		route.page.url = new URL(`http://x${path}`);
		mount();
		await fireEvent.click(screen.getByRole('button', { name: /Back/ }));
		expect(nav.goto).toHaveBeenLastCalledWith(target);
		window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
		expect(nav.goto).toHaveBeenCalledTimes(2);
		expect(nav.goto).toHaveBeenLastCalledWith(target);
	});

	it('an explicit backHref still wins', async () => {
		route.page.url = new URL('http://x/projects/a/general');
		render(SectionMenu, { title: 'T', label: 'L', items, backHref: '/elsewhere' });
		await fireEvent.click(screen.getByRole('button', { name: /Back/ }));
		expect(nav.goto).toHaveBeenLastCalledWith('/elsewhere');
	});
});

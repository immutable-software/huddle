import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { parseListFilters } from '$lib/sessionFilters';
import { SessionSelection } from '$lib/sessionSelection.svelte';
import SessionsPaneHeader from './SessionsPaneHeader.svelte';
import { runnableProjects } from '$lib/sessionsStore.svelte';
import ShellRail from './ShellRail.svelte';
import newMenuSource from './NewMenu.svelte?raw';
import headerSource from './SessionsPaneHeader.svelte?raw';
import avatarSource from './AvatarPopout.svelte?raw';

// The side menu header's menus after IMM-3497 (#443 clipped the toolbar row with a horizontal clip-path): each menu is a
// top-layer popover placed from its button's rect, so the clip cannot cut it and the list cannot paint over it, with an
// opaque surface token.
vi.mock('$app/state', () => ({ page: { url: new URL('https://huddle.test/'), params: {} } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn(async () => {}) }));

const me = { id: 'u-1', name: 'Ada', email: 'ada@example.test', avatar: '' };
const runnable = [{ id: 'p-1', name: 'Web', slug: 'web', organization_slug: 'acme' }];

beforeEach(() => {
	vi.clearAllMocks();
	runnableProjects.list = runnable;
});
afterEach(cleanup);

const header = () =>
	render(SessionsPaneHeader, {
		props: { filters: parseListFilters(new URLSearchParams()), sort: 'recent', rows: [], shown: [], orgs: [], projects: [], multiOrg: false, selection: new SessionSelection(), perms: {}, runnable, me } as never
	});

function expectTopLayerFixed(menu: HTMLElement) {
	expect(menu.getAttribute('popover')).toBe('manual');
	expect(menu.style.position).toBe('fixed');
	expect(menu.style.left).not.toBe('');
	expect(menu.style.top !== '' || menu.style.bottom !== '').toBe(true);
}

describe('menus that open from the clipped header toolbar', () => {
	it('New is a placed popover', async () => {
		header();
		await fireEvent.click(screen.getByRole('button', { name: 'New' }));
		expectTopLayerFixed(await screen.findByRole('menu', { name: 'New' }));
	});

	it('View options is a placed popover', async () => {
		header();
		await fireEvent.click(screen.getByRole('button', { name: 'View options' }));
		expectTopLayerFixed(await screen.findByRole('menu', { name: 'View options' }));
	});

	it('the avatar menu is a placed popover', async () => {
		header();
		await fireEvent.click(screen.getByTestId('avatar-trigger'));
		expectTopLayerFixed(await screen.findByTestId('avatar-panel'));
	});

	it('Escape closes the New menu and focus returns to its button', async () => {
		header();
		const button = screen.getByRole('button', { name: 'New' });
		await fireEvent.click(button);
		const menu = await screen.findByRole('menu', { name: 'New' });
		await fireEvent.keyDown(menu, { key: 'Escape' });
		await waitFor(() => expect(screen.queryByRole('menu', { name: 'New' })).toBeNull());
		expect(document.activeElement).toBe(button);
	});

	it('a press outside closes the View options menu', async () => {
		header();
		await fireEvent.click(screen.getByRole('button', { name: 'View options' }));
		await screen.findByRole('menu', { name: 'View options' });
		await fireEvent.pointerDown(document.body);
		await waitFor(() => expect(screen.queryByRole('menu', { name: 'View options' })).toBeNull());
	});
});

describe('menus that open from the collapsed rail', () => {
	it('New opens as a placed popover beside the button', async () => {
		render(ShellRail, { props: { me, settingsHref: '/account' } as never });
		await fireEvent.click(screen.getByRole('button', { name: 'New' }));
		expectTopLayerFixed(await screen.findByRole('menu', { name: 'New' }));
	});

	it('the avatar menu opens as a placed popover', async () => {
		render(ShellRail, { props: { me, settingsHref: '/account' } as never });
		await fireEvent.click(screen.getByTestId('avatar-trigger'));
		expectTopLayerFixed(await screen.findByTestId('avatar-panel'));
	});
});

describe('the menus draw an opaque surface', () => {
	const block = (src: string, sel: string) => {
		const i = src.indexOf(`${sel} {`);
		expect(i, sel).toBeGreaterThan(-1);
		return src.slice(i, src.indexOf('}', i));
	};

	it('uses a solid surface token, never the glass or a transparent value', () => {
		for (const [src, sel] of [
			[newMenuSource, '.menu'],
			[headerSource, '.menu'],
			[avatarSource, '.panel']
		] as const) {
			const css = block(src, sel);
			expect(css, sel).toMatch(/background: var\(--(page|surface-raised)\);/);
			expect(css, sel).not.toMatch(/glass|transparent|rgba|opacity/);
			// Fixed, so the top layer places it by the measured rect; never absolute inside the clipped row.
			expect(css, sel).toContain('position: fixed;');
		}
	});

	it('the header row still clips only horizontally, and no menu is positioned inside it', () => {
		expect(block(headerSource, '.bar')).toContain('clip-path');
		expect(block(headerSource, '.menu')).not.toContain('position: absolute');
	});
});

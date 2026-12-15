import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';

// The terminal lab (IMM-3398): global Admin only, one tab per library, each library mocked here so the test
// checks the page's wiring, not the libraries.
const nav = vi.hoisted(() => ({ beforeNavigate: vi.fn(), goto: vi.fn() }));
vi.mock('$app/navigation', () => nav);
vi.mock('$lib/api', async (importOriginal) => ({ ...((await importOriginal()) as object), getMe: vi.fn() }));

const libs = vi.hoisted(() => {
	const disposable = () => ({ dispose: vi.fn() });
	const fake = (name: string) => {
		const t = {
			name,
			cols: 80,
			rows: 24,
			onDataCb: null as null | ((d: string) => void),
			written: [] as string[],
			open: vi.fn(),
			focus: vi.fn(),
			dispose: vi.fn(),
			loadAddon: vi.fn(),
			unicode: { activeVersion: '6' },
			write: vi.fn((d: string, cb?: () => void) => {
				t.written.push(typeof d === 'string' ? d : '');
				cb?.();
			}),
			onData: vi.fn((cb: (d: string) => void) => {
				t.onDataCb = cb;
				return disposable();
			})
		};
		return t;
	};
	return {
		ghostty: [] as ReturnType<typeof fake>[],
		xterm: [] as ReturnType<typeof fake>[],
		wterm: [] as { el: HTMLElement; opts: { wasmUrl?: string; renderer?: string; onData?: (d: string) => void }; init: ReturnType<typeof vi.fn>; destroy: ReturnType<typeof vi.fn>; written: string[] }[],
		ghosttyLoad: vi.fn(async (url: string) => ({ url })),
		webgl: vi.fn(),
		fake
	};
});

vi.mock('ghostty-web', () => ({
	Ghostty: { load: libs.ghosttyLoad },
	Terminal: vi.fn(function () {
		const t = libs.fake('ghostty');
		libs.ghostty.push(t);
		return t;
	}),
	FitAddon: vi.fn(function () {
		return { fit: vi.fn(), dispose: vi.fn() };
	})
}));
vi.mock('ghostty-web/ghostty-vt.wasm?url', () => ({ default: '/_app/ghostty-vt.wasm' }));
vi.mock('@xterm/xterm', () => ({
	Terminal: vi.fn(function () {
		const t = libs.fake('xterm');
		libs.xterm.push(t);
		return t;
	})
}));
vi.mock('@xterm/xterm/css/xterm.css', () => ({}));
vi.mock('@xterm/addon-fit', () => ({ FitAddon: vi.fn(function () { return { fit: vi.fn() }; }) }));
vi.mock('@xterm/addon-unicode11', () => ({ Unicode11Addon: vi.fn(function () { return {}; }) }));
vi.mock('@xterm/addon-web-links', () => ({ WebLinksAddon: vi.fn(function () { return {}; }) }));
vi.mock('@xterm/addon-webgl', () => ({
	WebglAddon: vi.fn(function () {
		libs.webgl();
		return { onContextLoss: vi.fn(), dispose: vi.fn() };
	})
}));
vi.mock('@wterm/dom', () => ({
	WTerm: vi.fn(function (el: HTMLElement, opts: (typeof libs.wterm)[number]['opts']) {
		const t = {
			el,
			opts,
			cols: 80,
			rows: 24,
			written: [] as string[],
			init: vi.fn(async () => t),
			destroy: vi.fn(),
			focus: vi.fn(),
			fit: vi.fn(),
			write: vi.fn((d: string) => t.written.push(d))
		};
		libs.wterm.push(t);
		return t;
	})
}));
vi.mock('@wterm/dom/src/terminal.css', () => ({}));
vi.mock('@wterm/core/wasm?url', () => ({ default: '/_app/wterm.wasm' }));

import Page from './+page.svelte';
import { getMe } from '$lib/api';
import { user } from '$lib/testing/orgFixtures';

const admin = user([{ role: 'Admin', domain: 'global' }]);

beforeEach(() => {
	libs.ghostty.length = 0;
	libs.xterm.length = 0;
	libs.wterm.length = 0;
	libs.ghosttyLoad.mockClear();
	libs.webgl.mockClear();
	nav.beforeNavigate.mockReset();
	vi.mocked(getMe).mockReset().mockResolvedValue(admin);
});
afterEach(() => {
	cleanup();
	vi.restoreAllMocks();
});

const tab = (name: RegExp) => screen.findByRole('tab', { name });
const settle = () => vi.waitFor(() => expect(screen.queryByText(/Loading/)).toBeNull());

describe('the terminal lab (IMM-3398)', () => {
	it.each([
		['an Organization Admin', user([{ role: 'Organization Admin', domain: 'org:o1' }])],
		['an Admin of an organization only', user([{ role: 'Admin', domain: 'org:o1' }])],
		['nobody signed in', null]
	])('refuses %s and loads no library', async (_who, me) => {
		vi.mocked(getMe).mockResolvedValue(me);
		render(Page);
		expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'You do not have access to this page.');
		expect(screen.queryByRole('tablist')).toBeNull();
		expect(screen.queryByTestId('terminal-host')).toBeNull();
		expect(libs.ghostty.length + libs.xterm.length + libs.wterm.length).toBe(0);
		expect(libs.ghosttyLoad).not.toHaveBeenCalled();
	});

	it('shows an error and no terminal when /me fails', async () => {
		vi.mocked(getMe).mockRejectedValue(new Error('503'));
		render(Page);
		expect((await screen.findByRole('alert')).textContent).toMatch(/Could not check your access/);
		expect(screen.queryByTestId('terminal-host')).toBeNull();
	});

	it('mounts ghostty-web first, from the same-origin WASM asset, and renders the script', async () => {
		render(Page);
		expect((await tab(/ghostty-web/)).getAttribute('aria-selected')).toBe('true');
		await vi.waitFor(() => expect(libs.ghostty).toHaveLength(1));
		expect(libs.ghosttyLoad).toHaveBeenCalledWith('/_app/ghostty-vt.wasm');
		const t = libs.ghostty[0];
		expect(t.open).toHaveBeenCalledWith(screen.getByTestId('terminal-host'));
		await vi.waitFor(() => expect(t.written.join('')).toMatch(/lab.*\$ $/s));
		expect(t.written.join('')).toContain('ghostty-web 0.4.0, renderer canvas');
		expect(t.written.join('')).toContain('\x1b[48;2;');
		expect(t.written.join('')).toContain('\x1b[?2004h');
	});

	it('echoes typed input locally and logs the keys', async () => {
		render(Page);
		await vi.waitFor(() => expect(libs.ghostty[0]?.onDataCb).toBeTruthy());
		const t = libs.ghostty[0];
		await vi.waitFor(() => expect(screen.getByRole('button', { name: /Colours/ }).hasAttribute('disabled')).toBe(false));
		t.written.length = 0;
		t.onDataCb!('hi');
		t.onDataCb!('\r');
		await vi.waitFor(() => expect(t.written.join('')).toContain('you typed: hi (2 chars)'));
		await fireEvent.click(screen.getByRole('button', { name: 'Esc' }));
		expect(screen.getByText('<Esc>')).toBeTruthy();
	});

	it('mounts xterm.js with the WebGL renderer when its tab opens, and disposes the previous terminal', async () => {
		render(Page);
		await vi.waitFor(() => expect(libs.ghostty).toHaveLength(1));
		await fireEvent.click(await tab(/xterm\.js/));
		await vi.waitFor(() => expect(libs.xterm).toHaveLength(1));
		expect(libs.ghostty[0].dispose).toHaveBeenCalled();
		expect(libs.webgl).toHaveBeenCalled();
		expect(libs.xterm[0].unicode.activeVersion).toBe('11');
		await vi.waitFor(() => expect(libs.xterm[0].written.join('')).toContain('xterm.js 6.0.0, renderer webgl'));
	});

	it('mounts wterm with its WASM by URL when its tab opens', async () => {
		render(Page);
		await fireEvent.click(await tab(/wterm/));
		await vi.waitFor(() => expect(libs.wterm).toHaveLength(1));
		const t = libs.wterm[0];
		expect(t.opts.wasmUrl).toBe('/_app/wterm.wasm');
		expect(t.opts.renderer).toBe('dom');
		expect(t.init).toHaveBeenCalled();
		await vi.waitFor(() => expect(t.written.join('')).toContain('wterm 0.6.1, renderer dom'));
	});

	it('says why a WASM library cannot start when the CSP refuses WebAssembly, and still mounts xterm.js', async () => {
		vi.spyOn(WebAssembly, 'compile').mockRejectedValue(new Error('CSP'));
		render(Page);
		expect((await screen.findByRole('alert')).textContent).toMatch(/refuses WebAssembly, so ghostty-web cannot start/);
		expect(libs.ghostty).toHaveLength(0);
		await fireEvent.click(await tab(/xterm\.js/));
		await vi.waitFor(() => expect(libs.xterm).toHaveLength(1));
	});

	it('leaves by a full load, so the looser policy never reaches another page', async () => {
		const assign = vi.fn();
		vi.spyOn(window, 'location', 'get').mockReturnValue({ ...window.location, pathname: '/lab/terminals', assign } as Location);
		render(Page);
		await settle();
		const guard = nav.beforeNavigate.mock.calls[0][0] as (n: unknown) => void;
		const cancel = vi.fn();
		guard({ to: { url: new URL('https://h.test/settings') }, cancel, willUnload: false });
		expect(cancel).toHaveBeenCalled();
		expect(assign).toHaveBeenCalledWith('https://h.test/settings');
		const cancel2 = vi.fn();
		guard({ to: { url: new URL('https://h.test/x') }, cancel: cancel2, willUnload: true });
		expect(cancel2).not.toHaveBeenCalled();
	});
});


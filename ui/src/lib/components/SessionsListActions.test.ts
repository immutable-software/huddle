import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import { cleanup, render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';

const api = vi.hoisted(() => ({ stopSession: vi.fn(), renameSession: vi.fn(), dismissSession: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), ...api, createApiClient: () => ({}) }));

import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import { sessionRow } from '$lib/testing/sessionFixtures';

// IMM-3128: the row's quick actions and context menu call the existing handlers, with a confirm where there is one.
const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const onchanged = vi.fn();
const props = (rows: ReturnType<typeof sessionRow>[], o: Record<string, unknown> = {}) => ({
	controller,
	rows,
	loaded: true,
	invites: [],
	onjoined: () => {},
	canStop: () => true,
	canArchive: () => true,
	onchanged,
	...o
});
const li = (id: string) => document.querySelector(`li[data-id="${id}"]`) as HTMLElement;
const btn = (id: string, action: string) => li(id).querySelector(`[data-testid="row-action-${action}"]`) as HTMLElement | null;
const dlg = async () => within(await screen.findByRole('alertdialog'));
const flush = () => new Promise((r) => setTimeout(r, 0));
/** The row's menu item, opened through the toolbar's More button (IMM-3338); null when the menu has no such action. */
async function item(scope: HTMLElement, action: string): Promise<HTMLElement | null> {
	if (!document.querySelector('[data-testid="row-menu"]')) {
		await fireEvent.click(scope.querySelector('[data-testid="row-action-more"]')!);
		await flush();
	}
	return document.querySelector<HTMLElement>(`[data-testid="row-menu-${action}"]`);
}


beforeEach(() => {
	for (const f of Object.values(api)) f.mockReset().mockResolvedValue({});
	onchanged.mockReset();
	// The rows' avatars ask the user directory over fetch; answer it here so no read reaches a socket.
	vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 404, headers: { 'content-type': 'application/json' } })));
});
afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

describe('the quick actions of a session row (IMM-3128)', () => {
	it('shows the toolbar on hover with exactly Pin and More, and Stop in the menu only for a running session', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', status: 'running' }), sessionRow({ id: 'b', status: 'idle' })]));
		const bar = li('a').querySelector('[data-testid="row-toolbar"]')!;
		expect(bar.getAttribute('data-shown')).toBe('false');
		await fireEvent.pointerEnter(li('a').querySelector('[data-testid="session-row"]')!, { pointerType: 'mouse' });
		expect(bar.getAttribute('data-shown')).toBe('true');
		expect([...bar.querySelectorAll('button')].map((x) => x.getAttribute('data-testid'))).toEqual(['row-action-pin', 'row-action-more']);
		expect(await item(li('a'), 'stop')).toBeTruthy();
		await fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
		await flush();
		expect(await item(li('b'), 'stop')).toBeNull();
		expect(await item(li('b'), 'rename')).toBeTruthy();
	});

	it('shifts the row chips while the toolbar shows', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', branch: 'feat/x' })]));
		const stack = li('a').querySelector('[data-testid="row-chip-stack"]')!;
		expect(stack.getAttribute('data-shifted')).toBe('false');
		await fireEvent.pointerEnter(li('a').querySelector('[data-testid="session-row"]')!, { pointerType: 'mouse' });
		expect(stack.getAttribute('data-shifted')).toBe('true');
	});

	it('leaves Stop out where the caller may not, and never offers Delete (IMM-3327)', async () => {
		render(SessionsList, props([sessionRow({ id: 'a' })], { canStop: () => false, canArchive: () => false }));
		expect(await item(li('a'), 'stop')).toBeNull();
		expect(await item(li('a'), 'delete')).toBeNull();
		expect(await item(li('a'), 'hide')).toBeTruthy();
	});

	it('opens the session in a new tab', async () => {
		const open = vi.spyOn(window, 'open').mockReturnValue(null);
		render(SessionsList, props([sessionRow({ id: 'a' })], { hrefOf: (id: string) => `/?session=${id}` }));
		await fireEvent.click((await item(li('a'), 'open'))!);
		expect(open).toHaveBeenCalledWith('/?session=a', '_blank', 'noopener,noreferrer');
		open.mockRestore();
	});

	it('stops after a confirm, and not when cancelled', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', status: 'running' })]));
		await fireEvent.click((await item(li('a'), 'stop'))!);
		await screen.findByRole('alertdialog');
		expect(api.stopSession).not.toHaveBeenCalled();
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Cancel' }));
		expect(screen.queryByRole('alertdialog')).toBeNull();
		await fireEvent.click((await item(li('a'), 'stop'))!);
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Stop' }));
		await waitFor(() => expect(api.stopSession).toHaveBeenCalledWith(expect.anything(), 'p-1', 'a'));
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
	});

	it('renames through a dialog with the new title', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'Old name' })]));
		await fireEvent.click((await item(li('a'), 'rename'))!);
		const field = (await screen.findByLabelText('Session title')) as HTMLInputElement;
		expect(field.value).toBe('Old name');
		await fireEvent.input(field, { target: { value: '  New name ' } });
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Rename' }));
		await waitFor(() => expect(api.renameSession).toHaveBeenCalledWith(expect.anything(), 'p-1', 'a', 'New name'));
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
	});

	it('refuses an empty title without calling the API', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'Old name' })]));
		await fireEvent.click((await item(li('a'), 'rename'))!);
		const field = (await screen.findByLabelText('Session title')) as HTMLInputElement;
		await fireEvent.input(field, { target: { value: '   ' } });
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Rename' }));
		expect((await screen.findByRole('alert')).textContent).toMatch(/1 to 200/);
		expect(api.renameSession).not.toHaveBeenCalled();
	});

	it('offers the same actions, and Copy link, in the context menu, and runs them through the same handlers', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', status: 'running' })]));
		await fireEvent.contextMenu(screen.getByRole('link', { name: /A session/ }), { clientX: 10, clientY: 10 });
		await flush();
		expect(screen.getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['Open in new tab', 'Rename', 'Pin', 'Stop', 'Hide', 'Archive', 'Copy link']);
		expect(screen.queryByRole('menuitem', { name: 'Delete' })).toBeNull();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Stop' }));
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Stop' }));
		await waitFor(() => expect(api.stopSession).toHaveBeenCalledOnce());
	});

	it('offers Dismiss in the menu for a failed session', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', status: 'failed' })]));
		await fireEvent.contextMenu(screen.getByRole('link', { name: /A session/ }), { clientX: 10, clientY: 10 });
		await flush();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Dismiss' }));
		await waitFor(() => expect(api.dismissSession).toHaveBeenCalledWith(expect.anything(), 'p-1', 'a'));
	});

	it('keeps exactly one link named after the session in a row', () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'Fix the avatar' })]));
		expect(screen.getAllByRole('link', { name: /Fix the avatar/ })).toHaveLength(1);
	});
});

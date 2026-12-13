import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import { cleanup, render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';

const api = vi.hoisted(() => ({ stopSession: vi.fn(), deleteSession: vi.fn(), renameSession: vi.fn(), dismissSession: vi.fn() }));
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
	canDelete: () => true,
	onchanged,
	...o
});
const li = (id: string) => document.querySelector(`li[data-id="${id}"]`) as HTMLElement;
const btn = (id: string, action: string) => li(id).querySelector(`[data-testid="row-action-${action}"]`) as HTMLElement | null;
const dlg = async () => within(await screen.findByRole('alertdialog'));
const flush = () => new Promise((r) => setTimeout(r, 0));

beforeEach(() => {
	for (const f of Object.values(api)) f.mockReset().mockResolvedValue({});
	onchanged.mockReset();
});
afterEach(cleanup);

describe('the quick actions of a session row (IMM-3128)', () => {
	it('shows the toolbar on hover, with Stop only for a running session', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', status: 'running' }), sessionRow({ id: 'b', status: 'idle' })]));
		const bar = li('a').querySelector('[data-testid="row-toolbar"]')!;
		expect(bar.getAttribute('data-shown')).toBe('false');
		await fireEvent.pointerEnter(li('a').querySelector('[data-testid="session-row"]')!, { pointerType: 'mouse' });
		expect(bar.getAttribute('data-shown')).toBe('true');
		expect(btn('a', 'stop')).toBeTruthy();
		expect(btn('b', 'stop')).toBeNull();
		expect(btn('b', 'rename')).toBeTruthy();
	});

	it('shifts the row chips while the toolbar shows', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', branch: 'feat/x' })]));
		const stack = li('a').querySelector('[data-testid="row-chip-stack"]')!;
		expect(stack.getAttribute('data-shifted')).toBe('false');
		await fireEvent.pointerEnter(li('a').querySelector('[data-testid="session-row"]')!, { pointerType: 'mouse' });
		expect(stack.getAttribute('data-shifted')).toBe('true');
	});

	it('leaves Stop and Delete out where the caller may not', () => {
		render(SessionsList, props([sessionRow({ id: 'a' })], { canStop: () => false, canDelete: () => false }));
		expect(btn('a', 'stop')).toBeNull();
		expect(btn('a', 'delete')).toBeNull();
	});

	it('opens the session in a new tab', async () => {
		const open = vi.spyOn(window, 'open').mockReturnValue(null);
		render(SessionsList, props([sessionRow({ id: 'a' })], { hrefOf: (id: string) => `/?session=${id}` }));
		await fireEvent.click(btn('a', 'open')!);
		expect(open).toHaveBeenCalledWith('/?session=a', '_blank', 'noopener,noreferrer');
		open.mockRestore();
	});

	it('stops after a confirm, and not when cancelled', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', status: 'running' })]));
		await fireEvent.click(btn('a', 'stop')!);
		await screen.findByRole('alertdialog');
		expect(api.stopSession).not.toHaveBeenCalled();
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Cancel' }));
		expect(screen.queryByRole('alertdialog')).toBeNull();
		await fireEvent.click(btn('a', 'stop')!);
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Stop' }));
		await waitFor(() => expect(api.stopSession).toHaveBeenCalledWith(expect.anything(), 'p-1', 'a'));
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
	});

	it('deletes after a confirm', async () => {
		render(SessionsList, props([sessionRow({ id: 'a' })]));
		await fireEvent.click(btn('a', 'delete')!);
		await screen.findByRole('alertdialog');
		expect(api.deleteSession).not.toHaveBeenCalled();
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(api.deleteSession).toHaveBeenCalledWith(expect.anything(), 'p-1', 'a'));
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
	});

	it('renames through a dialog with the new title', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'Old name' })]));
		await fireEvent.click(btn('a', 'rename')!);
		const field = (await screen.findByLabelText('Session title')) as HTMLInputElement;
		expect(field.value).toBe('Old name');
		await fireEvent.input(field, { target: { value: '  New name ' } });
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Rename' }));
		await waitFor(() => expect(api.renameSession).toHaveBeenCalledWith(expect.anything(), 'p-1', 'a', 'New name'));
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
	});

	it('refuses an empty title without calling the API', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'Old name' })]));
		await fireEvent.click(btn('a', 'rename')!);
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
		expect(screen.getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['Open in new tab', 'Rename', 'Pin', 'Stop', 'Delete', 'Copy link']);
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Delete' }));
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(api.deleteSession).toHaveBeenCalledOnce());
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

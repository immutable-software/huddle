import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import { cleanup, render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';

const api = vi.hoisted(() => ({
	setSessionHidden: vi.fn(),
	setSessionArchived: vi.fn(),
	setWorkflowRunHidden: vi.fn(),
	setWorkflowRunArchived: vi.fn()
}));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), ...api, createApiClient: () => ({}) }));

import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import type { OrganizationWorkflowRun, WorkflowRunDetail } from '$lib/api/workflowRuns';
import { sessionRow } from '$lib/testing/sessionFixtures';

// IMM-3327: Hide (the caller's own) and Archive (everyone's, with the right and a confirm) replace Delete on a session
// row and a workflow run row; optimistic, with a rollback and a message; Show hidden and Show archived bring them back.
const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const onchanged = vi.fn();
const run = (id: string, o: Partial<OrganizationWorkflowRun> = {}): OrganizationWorkflowRun => ({
	run_id: id,
	project_id: 'p-1',
	project_slug: 'app',
	workflow_id: 'w-1',
	workflow_name: 'Issue flow',
	state: 'running',
	started_at: '2026-12-13T10:00:00Z',
	last_activity_at: '2026-12-13T10:30:00Z',
	pinned: false,
	hidden: false,
	archived: false,
	...o
});
const props = (rows: ReturnType<typeof sessionRow>[], o: Record<string, unknown> = {}) => ({
	controller,
	rows,
	loaded: true,
	invites: [],
	onjoined: () => {},
	canArchive: () => true,
	onchanged,
	loadRun: vi.fn(async () => ({ id: 'r', steps: [] }) as unknown as WorkflowRunDetail),
	...o
});
const li = (id: string) => document.querySelector(`li[data-id="${id}"]`) as HTMLElement | null;
const runLi = (id: string) => document.querySelector(`li[data-run="${id}"]`) as HTMLElement | null;
const btn = (el: HTMLElement | null, action: string) => el?.querySelector(`[data-testid="row-action-${action}"]`) as HTMLElement | null;
const dlg = async () => within(await screen.findByRole('alertdialog'));
const flush = () => new Promise((r) => setTimeout(r, 0));
/** The row's menu item, opened through the toolbar's More button (IMM-3338); null when the menu has no such action. */
async function item(scope: HTMLElement | null, action: string): Promise<HTMLElement | null> {
	if (!document.querySelector('[data-testid="row-menu"]')) {
		await fireEvent.click(scope!.querySelector('[data-testid="row-action-more"]')!);
		await flush();
	}
	return document.querySelector<HTMLElement>(`[data-testid="row-menu-${action}"]`);
}


beforeEach(() => {
	for (const f of Object.values(api)) f.mockReset().mockResolvedValue(undefined);
	onchanged.mockReset();
	vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 404, headers: { 'content-type': 'application/json' } })));
});
afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

describe('Hide and Archive of a session row (IMM-3327)', () => {
	it('has no Delete in the toolbar or the menu, but Hide and Archive', async () => {
		render(SessionsList, props([sessionRow({ id: 'a' })]));
		expect(await item(li('a'), 'delete')).toBeNull();
		expect(await item(li('a'), 'hide')).toBeTruthy();
		await fireEvent.contextMenu(screen.getByRole('link', { name: /A session/ }), { clientX: 10, clientY: 10 });
		await flush();
		const names = screen.getAllByRole('menuitem').map((i) => i.textContent);
		expect(names).toContain('Hide');
		expect(names).toContain('Archive');
		expect(names).not.toContain('Delete');
	});

	it('Hide calls the hide route, removes the row at once and offers Undo', async () => {
		render(SessionsList, props([sessionRow({ id: 'a' }), sessionRow({ id: 'b', title: 'Other' })]));
		await fireEvent.click((await item(li('a'), 'hide'))!);
		expect(li('a')).toBeNull();
		expect(li('b')).toBeTruthy();
		await waitFor(() => expect(api.setSessionHidden).toHaveBeenCalledWith(expect.anything(), 'p-1', 'a', true));
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
		await fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));
		await waitFor(() => expect(api.setSessionHidden).toHaveBeenLastCalledWith(expect.anything(), 'p-1', 'a', false));
		await waitFor(() => expect(li('a')).toBeTruthy());
	});

	it('puts the row back and says why when the hide fails', async () => {
		api.setSessionHidden.mockRejectedValue(new Error('offline'));
		render(SessionsList, props([sessionRow({ id: 'a' })]));
		await fireEvent.click((await item(li('a'), 'hide'))!);
		expect((await screen.findByTestId('hide-error')).textContent).toMatch(/Could not hide/);
		expect(li('a')).toBeTruthy();
		expect(onchanged).not.toHaveBeenCalled();
	});

	it('offers Archive only with the right', async () => {
		render(SessionsList, props([sessionRow({ id: 'a' })], { canArchive: () => false }));
		expect(await item(li('a'), 'hide')).toBeTruthy();
		expect(await item(li('a'), 'archive')).toBeNull();
	});

	it('Archive confirms, then calls the archive route and removes the row; cancel does nothing', async () => {
		render(SessionsList, props([sessionRow({ id: 'a' })]));
		await fireEvent.contextMenu(screen.getByRole('link', { name: /A session/ }), { clientX: 10, clientY: 10 });
		await flush();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Archive' }));
		const d = await dlg();
		expect(d.getByText(/Archive for everyone in the project\?/)).toBeTruthy();
		await fireEvent.click(d.getByRole('button', { name: 'Cancel' }));
		expect(api.setSessionArchived).not.toHaveBeenCalled();
		expect(li('a')).toBeTruthy();
		await fireEvent.contextMenu(screen.getByRole('link', { name: /A session/ }), { clientX: 10, clientY: 10 });
		await flush();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Archive' }));
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Archive' }));
		await waitFor(() => expect(api.setSessionArchived).toHaveBeenCalledWith(expect.anything(), 'p-1', 'a', true));
		expect(li('a')).toBeNull();
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
	});

	it('rolls an archive back with a message when it is refused', async () => {
		api.setSessionArchived.mockRejectedValue(new Error('offline'));
		render(SessionsList, props([sessionRow({ id: 'a' })]));
		await fireEvent.contextMenu(screen.getByRole('link', { name: /A session/ }), { clientX: 10, clientY: 10 });
		await flush();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Archive' }));
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Archive' }));
		expect((await screen.findByTestId('hide-error')).textContent).toMatch(/Could not archive/);
		expect(li('a')).toBeTruthy();
	});

	it('with the filters on, keeps hidden and archived rows, marks them and offers Unhide and Unarchive', async () => {
		render(SessionsList, props([sessionRow({ id: 'h', title: 'Hid', hidden: true } as never), sessionRow({ id: 'x', title: 'Arch', archived: true } as never), sessionRow({ id: 'n', title: 'Plain' })], { showHidden: true, showArchived: true }));
		expect(li('h')!.querySelector('[data-testid="row-flag"]')!.textContent).toBe('Hidden');
		expect(li('x')!.querySelector('[data-testid="row-flag"]')!.textContent).toBe('Archived');
		expect(li('n')!.querySelector('[data-testid="row-flag"]')).toBeNull();
		await fireEvent.click((await item(li('h'), 'hide'))!);
		await waitFor(() => expect(api.setSessionHidden).toHaveBeenCalledWith(expect.anything(), 'p-1', 'h', false));
		await fireEvent.contextMenu(within(li('x')!).getByRole('link'), { clientX: 10, clientY: 10 });
		await flush();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Unarchive' }));
		await waitFor(() => expect(api.setSessionArchived).toHaveBeenCalledWith(expect.anything(), 'p-1', 'x', false));
	});

	it('leaves a hidden row out unless Show hidden is on', () => {
		render(SessionsList, props([sessionRow({ id: 'h', hidden: true } as never)]));
		expect(li('h')).toBeNull();
	});

	it('keeps exactly one link named after the session in a row', () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'Fix the avatar' })]));
		expect(screen.getAllByRole('link', { name: /Fix the avatar/ })).toHaveLength(1);
	});
});

describe('Hide and Archive of a workflow run row (IMM-3327)', () => {
	it('Hide calls the run hide route and removes the run', async () => {
		render(SessionsList, props([], { runs: [run('r1')], runOrganizationID: 'o-1' }));
		await fireEvent.click((await item(runLi('r1'), 'hide'))!);
		expect(runLi('r1')).toBeNull();
		await waitFor(() => expect(api.setWorkflowRunHidden).toHaveBeenCalledWith(expect.anything(), 'p-1', 'r1', true));
	});

	it('rolls a failed run hide back with a message', async () => {
		api.setWorkflowRunHidden.mockRejectedValue(new Error('offline'));
		render(SessionsList, props([], { runs: [run('r1')], runOrganizationID: 'o-1' }));
		await fireEvent.click((await item(runLi('r1'), 'hide'))!);
		expect((await screen.findByTestId('hide-error')).textContent).toMatch(/Could not hide Issue flow/);
		expect(runLi('r1')).toBeTruthy();
	});

	it('Archive shows only with the right (asked with the project and the organization), confirms and calls the run archive route', async () => {
		const canArchive = vi.fn(() => true);
		render(SessionsList, props([], { runs: [run('r1')], runOrganizationID: 'o-1', canArchive }));
		expect(canArchive).toHaveBeenCalledWith('p-1', 'o-1');
		await fireEvent.contextMenu(screen.getByRole('button', { name: /^Issue flow/ }), { clientX: 10, clientY: 10 });
		await flush();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Archive' }));
		await fireEvent.click((await dlg()).getByRole('button', { name: 'Archive' }));
		await waitFor(() => expect(api.setWorkflowRunArchived).toHaveBeenCalledWith(expect.anything(), 'p-1', 'r1', true));
		expect(runLi('r1')).toBeNull();
	});

	it('has no Archive without the right', async () => {
		render(SessionsList, props([], { runs: [run('r1')], canArchive: () => false }));
		await fireEvent.contextMenu(screen.getByRole('button', { name: /^Issue flow/ }), { clientX: 10, clientY: 10 });
		await flush();
		expect(screen.queryByRole('menuitem', { name: 'Archive' })).toBeNull();
		expect(screen.getByRole('menuitem', { name: 'Hide' })).toBeTruthy();
	});

	it('with the filters on, marks hidden and archived runs and offers Unhide and Unarchive', async () => {
		render(SessionsList, props([], { runs: [run('h', { hidden: true }), run('x', { archived: true, workflow_name: 'Old flow' })], showHidden: true, showArchived: true, runOrganizationID: 'o-1' }));
		expect(within(runLi('h')!).getByTestId('run-flag').textContent).toBe('Hidden');
		expect(within(runLi('x')!).getByTestId('run-flag').textContent).toBe('Archived');
		await fireEvent.click((await item(runLi('h'), 'hide'))!);
		await waitFor(() => expect(api.setWorkflowRunHidden).toHaveBeenCalledWith(expect.anything(), 'p-1', 'h', false));
		await fireEvent.contextMenu(screen.getByRole('button', { name: /^Old flow/ }), { clientX: 10, clientY: 10 });
		await flush();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Unarchive' }));
		await waitFor(() => expect(api.setWorkflowRunArchived).toHaveBeenCalledWith(expect.anything(), 'p-1', 'x', false));
	});
});

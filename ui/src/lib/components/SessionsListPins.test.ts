import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/svelte';

const api = vi.hoisted(() => ({ setSessionPinned: vi.fn(), setWorkflowRunPinned: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), ...api, createApiClient: () => ({}) }));

import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import { sessionRow } from '$lib/testing/sessionFixtures';

// IMM-3300: the PINNED group at the top of the side menu, grouped by date or not, and Pin and Unpin from the row actions.
// The clock is the viewer's own: noon on Dec 13 2026 in local time.
const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const NOON = new Date(2026, 11, 13, 12).getTime();
const at = (day: number, hour = 9) => new Date(2026, 11, day, hour).toISOString();
const onchanged = vi.fn();

const props = (rows: ReturnType<typeof sessionRow>[], extra: Record<string, unknown> = {}) => ({
	controller,
	rows,
	loaded: true,
	invites: [],
	onjoined: () => {},
	onchanged,
	pinned: (r: { pinned?: boolean }) => r.pinned === true,
	...extra
});
const headings = () => screen.queryAllByRole('heading', { level: 3 }).map((h) => h.textContent);
const groupOf = (heading: string) => screen.getByRole('heading', { name: heading, level: 3 }).closest('.group') as HTMLElement;
const idsIn = (el: HTMLElement) => Array.from(el.querySelectorAll<HTMLElement>('li[data-id]')).map((li) => li.dataset.id);
const li = (id: string) => document.querySelector(`li[data-id="${id}"]`) as HTMLElement;
const runLi = (runID: string) => document.querySelector(`li[data-run="${runID}"]`) as HTMLElement;
const btn = (scope: HTMLElement, action: string) => scope.querySelector<HTMLElement>(`[data-testid="row-action-${action}"]`)!;
const flush = () => new Promise((r) => setTimeout(r, 0));
const step = (id: string, runID: string, day: number, seq: number, pinnedRun = false) =>
	sessionRow({
		id,
		title: `step ${seq}`,
		updated_at: at(day),
		workflow_run: { run_id: runID, workflow_name: 'Flow', status: 'running', step_name: `s${seq}`, seq, pinned: pinnedRun }
	} as never);

const orgRun = (id: string, day: number, pinned = false) =>
	({ run_id: id, project_id: 'p-1', project_slug: 'app', workflow_id: 'w-1', workflow_name: 'Flow', state: 'running', step_name: 's0', step_status: 'running', started_at: at(day), last_activity_at: at(day), pinned }) as never;
// Runs come from the organization's run list (IMM-3309); their step sessions are not rows of their own.
const withRuns = (runs: unknown[], extra: Record<string, unknown> = {}) => ({ runs, runOrganization: 'acme', loadRun: async () => ({}) as never, ...extra });

beforeEach(() => {
	vi.useFakeTimers({ toFake: ['Date'] });
	vi.setSystemTime(NOON);
	for (const f of Object.values(api)) f.mockReset().mockResolvedValue({});
	onchanged.mockReset();
});
afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

describe('the PINNED group in the side menu (IMM-3300)', () => {
	it('puts pinned rows first under PINNED when the rows are not grouped by date', () => {
		const rows = [sessionRow({ id: '1', title: 'today', updated_at: at(13, 8) }), sessionRow({ id: '2', title: 'pinned old', updated_at: at(1), pinned: true })];
		render(SessionsList, props(rows, { groupDate: false }));
		expect(headings()).toEqual(['Pinned']);
		expect(idsIn(groupOf('Pinned'))).toEqual(['2']);
		expect(idsIn(screen.getByTestId('sessions-unpinned'))).toEqual(['1']);
		expect(li('2').querySelector('[data-testid="row-pinned"]')).not.toBeNull();
		expect(li('1').querySelector('[data-testid="row-pinned"]')).toBeNull();
	});

	it('shows no PINNED heading in the ungrouped list when nothing is pinned', () => {
		render(SessionsList, props([sessionRow({ id: '1', title: 'today', updated_at: at(13, 8) })], { groupDate: false }));
		expect(headings()).toEqual([]);
		expect(idsIn(screen.getByTestId('sessions-rows'))).toEqual(['1']);
	});

	it('puts a pinned workflow run first in the ungrouped list', () => {
		const rows = [sessionRow({ id: 'a', title: 'loose', updated_at: at(13, 8) }), step('s1', 'run-b', 2, 0)];
		render(SessionsList, props(rows, withRuns([orgRun('run-b', 2, true)], { groupDate: false })));
		expect(headings()).toEqual(['Pinned']);
		expect(groupOf('Pinned').querySelector('[data-run="run-b"]')).not.toBeNull();
		expect(runLi('run-b').querySelector('[data-testid="run-pinned"]')).not.toBeNull();
		expect(idsIn(screen.getByTestId('sessions-unpinned'))).toEqual(['a']);
	});

	it('puts a pinned row in the PINNED group first when grouped by date too', () => {
		const rows = [sessionRow({ id: '1', title: 'today', updated_at: at(13, 8) }), sessionRow({ id: '2', title: 'pinned old', updated_at: at(1), pinned: true })];
		render(SessionsList, props(rows, { groupDate: true }));
		expect(headings()).toEqual(['Pinned', 'Today']);
		expect(idsIn(groupOf('Pinned'))).toEqual(['2']);
		expect(idsIn(groupOf('Today'))).toEqual(['1']);
	});

	it('puts a pinned run first when grouped by date', () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'loose', updated_at: at(13, 8) }), step('s1', 'run-b', 1, 0)], withRuns([orgRun('run-b', 1, true)], { groupDate: true })));
		expect(headings()).toEqual(['Pinned', 'Today']);
		expect(groupOf('Pinned').querySelector('[data-run="run-b"]')).not.toBeNull();
	});
});

describe('Pin and Unpin in the row actions (IMM-3300)', () => {
	it('pins a session through the session route and moves it to the top', async () => {
		render(SessionsList, props([sessionRow({ id: '1', title: 'today', updated_at: at(13, 8) }), sessionRow({ id: '2', title: 'older', updated_at: at(1) })], { groupDate: false }));
		expect(idsIn(screen.getByTestId('sessions-rows'))).toEqual(['1', '2']);
		btn(li('2'), 'pin').click();
		await waitFor(() => expect(idsIn(groupOf('Pinned'))).toEqual(['2']));
		expect(api.setSessionPinned).toHaveBeenCalledWith(expect.anything(), 'p-1', '2', true);
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
	});

	it('unpins a pinned session and moves it back into the list', async () => {
		render(SessionsList, props([sessionRow({ id: '1', title: 'today', updated_at: at(13, 8) }), sessionRow({ id: '2', title: 'pinned', updated_at: at(1), pinned: true })], { groupDate: false }));
		expect(btn(li('2'), 'pin').getAttribute('aria-label')).toBe('Unpin');
		btn(li('2'), 'pin').click();
		await waitFor(() => expect(headings()).toEqual([]));
		expect(api.setSessionPinned).toHaveBeenCalledWith(expect.anything(), 'p-1', '2', false);
		expect(idsIn(screen.getByTestId('sessions-rows'))).toEqual(['1', '2']);
	});

	it('pins a workflow run through the run route from its line', async () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'loose', updated_at: at(13, 8) }), step('s1', 'run-b', 1, 0)], withRuns([orgRun('run-b', 1)], { groupDate: false })));
		expect(btn(runLi('run-b'), 'pin').getAttribute('aria-label')).toBe('Pin');
		btn(runLi('run-b'), 'pin').click();
		await waitFor(() => expect(headings()).toEqual(['Pinned']));
		expect(api.setWorkflowRunPinned).toHaveBeenCalledWith(expect.anything(), 'p-1', 'run-b', true);
		expect(api.setSessionPinned).not.toHaveBeenCalled();
	});

	it('rolls a failed pin back to where the row was and says so', async () => {
		api.setSessionPinned.mockRejectedValueOnce(new Error('network down'));
		render(SessionsList, props([sessionRow({ id: '1', title: 'today', updated_at: at(13, 8) })], { groupDate: true }));
		btn(li('1'), 'pin').click();
		const note = await screen.findByTestId('pin-error');
		expect(note.textContent).toContain('Could not pin that.');
		expect(headings()).toEqual(['Today']);
		expect(idsIn(groupOf('Today'))).toEqual(['1']);
		expect(onchanged).not.toHaveBeenCalled();
		await flush();
	});

	it('rolls a failed unpin back into the PINNED group', async () => {
		api.setWorkflowRunPinned.mockRejectedValueOnce(new Error('network down'));
		render(SessionsList, props([step('s1', 'run-b', 1, 0)], withRuns([orgRun('run-b', 1, true)], { groupDate: false })));
		btn(runLi('run-b'), 'pin').click();
		expect((await screen.findByTestId('pin-error')).textContent).toContain('Could not unpin that.');
		expect(headings()).toEqual(['Pinned']);
		expect(groupOf('Pinned').querySelector('[data-run="run-b"]')).not.toBeNull();
		await flush();
	});
});

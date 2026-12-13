import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';

import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import { sessionRow } from '$lib/testing/sessionFixtures';

// IMM-3130: the sessions list grouped by date. The clock is the viewer's own: noon on Dec 13 2026 in local time, so the
// day boundaries below hold whatever zone the machine runs in.
const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const NOON = new Date(2026, 11, 13, 12).getTime();
const at = (day: number, hour = 9) => new Date(2026, 11, day, hour).toISOString();

beforeEach(() => {
	vi.useFakeTimers({ toFake: ['Date'] });
	vi.setSystemTime(NOON);
});
afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

const props = (rows: ReturnType<typeof sessionRow>[], extra: Record<string, unknown> = {}) => ({
	controller,
	rows,
	loaded: true,
	invites: [],
	onjoined: () => {},
	groupDate: true,
	...extra
});
const headings = () => screen.queryAllByRole('heading', { level: 3 }).map((h) => h.textContent);
const groupOf = (heading: string) => {
	const h = screen.getByRole('heading', { name: heading, level: 3 });
	return h.closest('.group') as HTMLElement;
};
/** The ids of the session rows in a group, in the order they are listed. */
const idsIn = (el: HTMLElement) => Array.from(el.querySelectorAll<HTMLElement>('li[data-id]')).map((li) => li.dataset.id);

describe('the group by date view option in the sessions list (IMM-3130)', () => {
	it('shows no date headings when the option is off, and one flat list of rows', () => {
		render(SessionsList, props([sessionRow({ id: 'a', title: 'A', updated_at: at(13) })], { groupDate: false }));
		expect(headings()).toEqual([]);
		expect(screen.getByTestId('sessions-rows').querySelectorAll('li').length).toBe(1);
	});

	it('puts each row under TODAY, YESTERDAY, PREVIOUS 7 DAYS or OLDER by its last activity', () => {
		render(
			SessionsList,
			props([
				sessionRow({ id: '1', title: 'today one', updated_at: at(13, 8) }),
				sessionRow({ id: '2', title: 'yesterday one', updated_at: at(12, 23) }),
				sessionRow({ id: '3', title: 'week one', updated_at: at(7) }),
				sessionRow({ id: '4', title: 'older one', updated_at: at(1) })
			])
		);
		expect(headings()).toEqual(['Today', 'Yesterday', 'Previous 7 days', 'Older']);
		expect(idsIn(groupOf('Today'))).toEqual(['1']);
		expect(idsIn(groupOf('Yesterday'))).toEqual(['2']);
		expect(idsIn(groupOf('Previous 7 days'))).toEqual(['3']);
		expect(idsIn(groupOf('Older'))).toEqual(['4']);
	});

	it('leaves out the empty buckets', () => {
		render(SessionsList, props([sessionRow({ id: '1', title: 'now', updated_at: at(13, 8) }), sessionRow({ id: '2', title: 'long ago', updated_at: at(2) })]));
		expect(headings()).toEqual(['Today', 'Older']);
	});

	it('keeps the order the list came in inside each bucket', () => {
		render(
			SessionsList,
			props([
				sessionRow({ id: '1', title: 'zeta', updated_at: at(13, 8) }),
				sessionRow({ id: '2', title: 'alpha', updated_at: at(13, 10) }),
				sessionRow({ id: '3', title: 'mid', updated_at: at(13, 9) })
			])
		);
		expect(idsIn(groupOf('Today'))).toEqual(['1', '2', '3']);
	});

	it('puts pinned rows in a PINNED group first, outside the date buckets', () => {
		const rows = [sessionRow({ id: '1', title: 'pinned old', updated_at: at(1) }), sessionRow({ id: '2', title: 'today', updated_at: at(13, 8) })];
		render(SessionsList, props(rows, { pinned: (r: { id: string }) => r.id === '1' }));
		expect(headings()).toEqual(['Pinned', 'Today']);
		expect(idsIn(groupOf('Pinned'))).toEqual(['1']);
		expect(idsIn(groupOf('Today'))).toEqual(['2']);
	});

	it('groups a workflow run by its last activity, as one row (IMM-3309)', () => {
		const run = (id: string, day: number) =>
			({ run_id: id, project_id: 'p-1', project_slug: 'app', workflow_id: 'w-1', workflow_name: 'Flow', state: 'running', step_name: 's1', step_status: 'running', started_at: at(1), last_activity_at: at(day) }) as never;
		const step = (id: string, runID: string, day: number) =>
			sessionRow({ id, title: id, updated_at: at(day), workflow_run: { run_id: runID, workflow_name: 'Flow', status: 'running', step_name: 's1', seq: 0 } } as never);
		// Run A was active today, run B long ago; their step sessions are not rows of their own.
		render(SessionsList, props([step('a1', 'run-a', 13), step('b1', 'run-b', 2)], { runs: [run('run-a', 13), run('run-b', 2)], runOrganization: 'acme', loadRun: async () => ({}) as never }));
		expect(headings()).toEqual(['Today', 'Older']);
		expect(groupOf('Today').querySelector('[data-run="run-a"]')).not.toBeNull();
		expect(groupOf('Older').querySelector('[data-run="run-b"]')).not.toBeNull();
		expect(idsIn(groupOf('Today'))).toEqual([]);
	});

	it('shows the headings again when the option is turned off and on', async () => {
		const rows = [sessionRow({ id: '1', title: 'today', updated_at: at(13, 8) })];
		const view = render(SessionsList, props(rows, { groupDate: false }));
		expect(headings()).toEqual([]);
		await view.rerender(props(rows, { groupDate: true }));
		expect(headings()).toEqual(['Today']);
		await view.rerender(props(rows, { groupDate: false }));
		expect(headings()).toEqual([]);
	});

	it('moves between rows with the arrow keys across the headings', async () => {
		render(
			SessionsList,
			props([sessionRow({ id: '1', title: 'today', updated_at: at(13, 8) }), sessionRow({ id: '2', title: 'older', updated_at: at(1) })])
		);
		const items = Array.from(document.querySelectorAll<HTMLElement>('[data-acc-item]'));
		expect(items.length).toBe(2);
		items[0].focus();
		await fireEvent.keyDown(items[0], { key: 'ArrowDown' });
		expect(document.activeElement).toBe(items[1]);
	});
});

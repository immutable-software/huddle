import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';

import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import type { OrganizationWorkflowRun, WorkflowRunDetail } from '$lib/api/workflowRuns';
import { sessionRow } from '$lib/testing/sessionFixtures';

// IMM-3309 (was IMM-3173): a workflow run is one row from the organization's run list; its step sessions are its steps
// when it expands, not rows of their own.
const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const run = (id: string, o: Partial<OrganizationWorkflowRun> = {}): OrganizationWorkflowRun => ({
	run_id: id,
	project_id: 'p-1',
	project_slug: 'app',
	workflow_id: 'w-1',
	workflow_name: 'Issue flow',
	state: 'running',
	step_name: 'Load the data',
	step_status: 'running',
	started_at: '2026-12-13T10:00:00Z',
	last_activity_at: '2026-12-13T10:30:00Z',
	pinned: false,
	hidden: false,
	archived: false,
	...o
});
const detail = (): WorkflowRunDetail =>
	({
		id: 'run-1',
		steps: [
			{ id: 'e2', seq: 1, step_name: 'Load the data', status: 'running', session_id: 's-2', created_at: '2026-12-13T10:10:00Z' },
			{ id: 'e1', seq: 0, step_name: 'Fetch the data', status: 'finished', session_id: 's-1', created_at: '2026-12-13T10:00:00Z' },
			{ id: 'e3', seq: 2, step_name: 'Review', status: 'failed', created_at: '2026-12-13T10:20:00Z' }
		]
	}) as unknown as WorkflowRunDetail;
const step = (id: string, seq: number) => sessionRow({ id, title: `step ${seq}`, workflow_run: { run_id: 'run-1', workflow_name: 'Issue flow', status: 'running', step_name: `s${seq}`, seq } } as never);
const props = (rows: ReturnType<typeof sessionRow>[], runs: OrganizationWorkflowRun[] = [run('run-1')], loadRun = vi.fn(async () => detail())) => ({
	controller,
	rows,
	runs,
	runOrganization: 'acme',
	loadRun,
	loaded: true,
	invites: [],
	onjoined: () => {}
});
// The rows' avatars ask the user directory over fetch; answer it here so no read reaches a socket.
beforeEach(() => vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 404, headers: { 'content-type': 'application/json' } }))));
afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

describe('workflow runs in the sessions list (IMM-3309)', () => {
	it('renders a run row from the run list with its name, current step and state icon', () => {
		render(SessionsList, props([]));
		const row = screen.getByTestId('workflow-run-row');
		expect(within(row).getByText('Issue flow')).toBeTruthy();
		expect(within(row).getByTestId('run-step').textContent).toBe('Load the data');
		expect(within(row).getByRole('img', { name: 'Running' }).getAttribute('data-icon')).toBe('running');
	});

	it('shows a tick for a finished run and an error glyph for a failed one', () => {
		render(SessionsList, props([], [run('a', { state: 'finished' }), run('b', { state: 'failed', workflow_name: 'Other' })]));
		expect(screen.getByRole('img', { name: 'Done' }).getAttribute('data-icon')).toBe('done');
		expect(screen.getByRole('img', { name: 'Failed' }).getAttribute('data-icon')).toBe('failed');
	});

	it('lists a run once: its step sessions are not top-level rows, an ordinary session stays', () => {
		render(SessionsList, props([step('b', 1), sessionRow({ id: 'plain', title: 'Ordinary' }), step('a', 0)]));
		expect(screen.getAllByTestId('workflow-run-row')).toHaveLength(1);
		expect(screen.getAllByTestId('session-row')).toHaveLength(1);
		expect(screen.getByText('Ordinary')).toBeTruthy();
		expect(screen.queryByText('step 0')).toBeNull();
		expect(screen.queryByTestId('run-heading')).toBeNull();
	});

	it('keeps a step session as a plain row while its run is not in the run list', () => {
		render(SessionsList, props([step('a', 0)], []));
		expect(screen.queryByTestId('workflow-run-row')).toBeNull();
		expect(screen.getByText('step 0')).toBeTruthy();
	});

	it('merges runs among the sessions by last activity', () => {
		const rows = [sessionRow({ id: 'new', title: 'Newer', updated_at: '2026-12-13T11:00:00Z' }), sessionRow({ id: 'old', title: 'Older', updated_at: '2026-12-13T09:00:00Z' })];
		render(SessionsList, props(rows));
		const text = screen.getByTestId('sessions-rows').textContent!;
		expect(text.indexOf('Newer')).toBeLessThan(text.indexOf('Issue flow'));
		expect(text.indexOf('Issue flow')).toBeLessThan(text.indexOf('Older'));
	});

	it('opens the run in the main view from the > link, with its organization', () => {
		render(SessionsList, props([]));
		const open = screen.getByRole('link', { name: 'Open run Issue flow' });
		expect(open.getAttribute('href')).toBe('/projects/app/workflows?run=run-1&org=acme');
	});

	it('expands on a row click, loads the steps once, lists them in order and links a step with a session', async () => {
		const loadRun = vi.fn(async () => detail());
		render(SessionsList, props([], [run('run-1')], loadRun));
		const toggle = screen.getByRole('button', { name: /^Issue flow/ });
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		await fireEvent.click(toggle);
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		await waitFor(() => expect(screen.getAllByTestId('run-step-item')).toHaveLength(3));
		expect(loadRun).toHaveBeenCalledExactlyOnceWith('p-1', 'run-1');
		const items = screen.getAllByTestId('run-step-item').map((li) => li.textContent!.trim());
		expect(items).toEqual(['Fetch the data', 'Load the data', 'Review']);
		expect(screen.getByRole('link', { name: 'Fetch the data' }).getAttribute('href')).toBe('/?session=s-1');
		expect(screen.queryByRole('link', { name: 'Review' })).toBeNull();
		expect(screen.getByTestId('run-steps').querySelector('[data-icon="done"]')).toBeTruthy();
		expect(screen.getByTestId('run-steps').querySelector('[data-icon="failed"]')).toBeTruthy();
		await fireEvent.click(toggle);
		await fireEvent.click(toggle);
		expect(loadRun).toHaveBeenCalledTimes(1);
	});

	it('says so while loading and when the steps cannot be read, and retries', async () => {
		let n = 0;
		const loadRun = vi.fn(async () => {
			if (n++ === 0) throw new Error('nope');
			return detail();
		});
		render(SessionsList, props([], [run('run-1')], loadRun));
		await fireEvent.click(screen.getByRole('button', { name: /^Issue flow/ }));
		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Could not load the steps'));
		await fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
		await waitFor(() => expect(screen.getAllByTestId('run-step-item')).toHaveLength(3));
		expect(loadRun).toHaveBeenCalledTimes(2);
	});

	it('shows a loading note while the steps are read', async () => {
		let release: (d: WorkflowRunDetail) => void = () => {};
		const loadRun = vi.fn(() => new Promise<WorkflowRunDetail>((r) => (release = r)));
		render(SessionsList, props([], [run('run-1')], loadRun));
		await fireEvent.click(screen.getByRole('button', { name: /^Issue flow/ }));
		expect(screen.getByRole('status').textContent).toContain('Loading steps');
		release(detail());
		await waitFor(() => expect(screen.getAllByTestId('run-step-item')).toHaveLength(3));
	});

	it('is keyboard operable: the row is a native button (Enter and Space click it) and the > is the next focusable link', async () => {
		render(SessionsList, props([]));
		const toggle = screen.getByRole('button', { name: /^Issue flow/ });
		const open = screen.getByRole('link', { name: 'Open run Issue flow' });
		// jsdom does not turn Enter or Space into a click as a browser does a button; the click is what they send.
		expect(toggle.tagName).toBe('BUTTON');
		expect(toggle.getAttribute('type')).toBe('button');
		expect(toggle.hasAttribute('data-acc-item')).toBe(true);
		expect(toggle.compareDocumentPosition(open) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(open.tabIndex).toBeGreaterThanOrEqual(0);
		toggle.focus();
		await fireEvent.click(toggle);
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		await fireEvent.click(toggle);
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		open.focus();
		expect(document.activeElement).toBe(open);
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
	});

	it('behaves the same at phone width: a tap toggles the steps and the > opens the run', async () => {
		const original = window.innerWidth;
		Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 390 });
		try {
			render(SessionsList, props([]));
			const open = screen.getByRole('link', { name: 'Open run Issue flow' });
			expect(open.getAttribute('href')).toContain('run=run-1');
			await fireEvent.click(screen.getByRole('button', { name: /^Issue flow/ }));
			expect(screen.getByRole('button', { name: /^Issue flow/ }).getAttribute('aria-expanded')).toBe('true');
		} finally {
			Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: original });
		}
	});
});

// IMM-3342: on the dashboard a run opens in the main pane beside the list.
describe('a run opened in the main pane (IMM-3342)', () => {
	const runHrefOf = (r: OrganizationWorkflowRun) => `/?run=${r.run_id}&run_project=${r.project_id}&q=x`;

	it('links the > to the page\'s run address and marks the open run as selected', () => {
		render(SessionsList, { ...props([]), runHrefOf, selectedRun: 'run-1' });
		const open = screen.getByTestId('run-open');
		expect(open.getAttribute('href')).toBe('/?run=run-1&run_project=p-1&q=x');
		expect(open.getAttribute('aria-current')).toBe('true');
	});

	it('marks no run when another is open', () => {
		render(SessionsList, { ...props([]), runHrefOf, selectedRun: 'run-2' });
		expect(screen.getByTestId('run-open').getAttribute('aria-current')).toBeNull();
	});

	it('offers Open in new tab and Copy link with the run\'s address', async () => {
		const opened = vi.fn();
		vi.stubGlobal('open', opened);
		const writeText = vi.fn(async () => {});
		Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
		render(SessionsList, { ...props([]), runHrefOf });
		const li = document.querySelector('li[data-run="run-1"]') as HTMLElement;
		await fireEvent.contextMenu(within(li).getByTestId('workflow-run-row'));
		await fireEvent.click(await screen.findByRole('menuitem', { name: 'Open in new tab' }));
		expect(opened).toHaveBeenCalledWith('/?run=run-1&run_project=p-1&q=x', '_blank', 'noopener,noreferrer');
		await fireEvent.contextMenu(within(li).getByTestId('workflow-run-row'));
		await fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy link' }));
		expect(writeText).toHaveBeenCalledWith(new URL('/?run=run-1&run_project=p-1&q=x', window.location.href).href);
	});
});

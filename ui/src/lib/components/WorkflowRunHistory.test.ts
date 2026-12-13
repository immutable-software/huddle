import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import WorkflowRunHistory from './WorkflowRunHistory.svelte';
import { goto } from '$app/navigation';
import { workflowRunsRegistry } from '$lib/api/workflowRuns';

vi.mock('$app/navigation', () => ({ goto: vi.fn(async () => {}) }));
vi.mock('$lib/api/workflowRuns', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, workflowRunsRegistry: vi.fn() };
});

const project = { id: 'p-1', slug: 'research', organization_slug: 'acme' };
const run = (id: string, over: Record<string, unknown> = {}) => ({
	id,
	workflow_name: 'Issue flow',
	status: 'finished',
	started_by: 'andrew',
	created_at: '2026-12-04T10:00:00Z',
	finished_at: '2026-12-04T10:05:00Z',
	...over
});
const reg = { workflows: vi.fn(), page: vi.fn() };

beforeEach(() => {
	vi.clearAllMocks();
	reg.workflows.mockResolvedValue([{ id: 'w-1', name: 'Issue flow', description: '', inputs: [] }, { id: 'w-2', name: 'Other', description: '', inputs: [] }]);
	reg.page.mockResolvedValue({ runs: [run('r-1'), run('r-2', { status: 'failed', started_by: 'sam', finished_at: undefined })], nextBefore: 'cur-1' });
	vi.mocked(workflowRunsRegistry).mockReturnValue(reg as never);
});
afterEach(cleanup);

const show = (o: Record<string, unknown> = {}) => render(WorkflowRunHistory, { props: { project, canRun: true, ...o } });

describe('workflow run history (IMM-3332)', () => {
	it('shows a table of runs with state, starter and duration, each opening the run', async () => {
		show();
		const rows = await screen.findAllByTestId('history-row');
		expect(rows).toHaveLength(2);
		expect(within(rows[0]).getByText('Done')).toBeTruthy();
		expect(within(rows[0]).getByText('5m 0s')).toBeTruthy();
		expect(within(rows[0]).getByRole('link', { name: 'Issue flow' }).getAttribute('href')).toBe('/projects/research/workflows?run=r-1&org=acme');
		expect(screen.getByRole('columnheader', { name: 'Started by' })).toBeTruthy();
	});

	it('preselects the workflow and state from the address and sends them to the API', async () => {
		show({ workflow: 'w-2', states: ['failed'] });
		await waitFor(() => expect(reg.page).toHaveBeenCalledWith({ workflowID: 'w-2', status: 'failed' }));
		await waitFor(() => expect((screen.getByLabelText('Workflow') as HTMLSelectElement).value).toBe('w-2'));
		expect((screen.getByRole('checkbox', { name: 'Failed' }) as HTMLInputElement).checked).toBe(true);
	});

	it('narrows by several states and by starter on the page', async () => {
		show({ states: ['failed', 'running'], startedBy: 'sa' });
		const rows = await screen.findAllByTestId('history-row');
		expect(rows).toHaveLength(1);
		expect(reg.page).toHaveBeenCalledWith({});
	});

	it('writes a changed filter to the address', async () => {
		show();
		await screen.findAllByTestId('history-row');
		await fireEvent.change(screen.getByLabelText('Workflow'), { target: { value: 'w-1' } });
		expect(goto).toHaveBeenCalledWith('/projects/research/workflows/history?workflow=w-1&org=acme');
		await fireEvent.click(screen.getByRole('checkbox', { name: 'Running' }));
		expect(goto).toHaveBeenCalledWith('/projects/research/workflows/history?state=running&org=acme');
	});

	it('pages with the cursor in the address', async () => {
		show();
		const older = await screen.findByRole('link', { name: 'Older runs' });
		expect(older.getAttribute('href')).toBe('/projects/research/workflows/history?before=cur-1&org=acme');
	});

	it('asks for the page named by before', async () => {
		show({ before: 'cur-1' });
		await waitFor(() => expect(reg.page).toHaveBeenCalledWith({ before: 'cur-1' }));
	});
});

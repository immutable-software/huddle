import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/svelte';
import WorkflowRunEntry from './WorkflowRunEntry.svelte';
import type { OrganizationWorkflowRun, WorkflowRunDetail } from '$lib/api/workflowRuns';

afterEach(cleanup);

// IMM-3492: a step that answered Failed and ended the run is stored failed, and the run with it; the side menu shows both failed.
const run = { run_id: 'r1', project_id: 'p1', project_slug: 'proj', workflow_name: 'issue-flow', state: 'failed', step_name: 'Write the code' } as unknown as OrganizationWorkflowRun;
const detail = {
	steps: [
		{ id: 'a', seq: 0, step_name: 'Assess size', status: 'finished', created_at: '2026-12-18T00:00:00Z' },
		{ id: 'b', seq: 1, step_name: 'Write the code', status: 'failed', answer: 'Failed', created_at: '2026-12-18T00:00:01Z' }
	]
} as unknown as WorkflowRunDetail;

describe('WorkflowRunEntry failed run (IMM-3492)', () => {
	it('shows the failed run and its failed step with the failed icon, and the finished step with the tick', async () => {
		const { container, getAllByRole } = render(WorkflowRunEntry, { run, loadRun: async () => detail });
		expect(container.querySelector('[data-testid="run-step-item"]')).toBeNull();
		await fireEvent.click(container.querySelector('button[aria-expanded]') as HTMLElement);
		await waitFor(() => expect(container.querySelectorAll('[data-testid="run-step-item"]').length).toBe(2));
		const icons = getAllByRole('img').map((i) => i.getAttribute('data-icon'));
		expect(icons).toContain('failed');
		const items = [...container.querySelectorAll('[data-testid="run-step-item"]')];
		expect(items[0].querySelector('[data-icon]')?.getAttribute('data-icon')).toBe('done');
		expect(items[1].querySelector('[data-icon]')?.getAttribute('data-icon')).toBe('failed');
		expect(container.querySelector('[data-status="failed"]')).not.toBeNull();
	});
});

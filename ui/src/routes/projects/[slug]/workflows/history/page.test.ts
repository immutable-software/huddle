import { describe, it, expect } from 'vitest';
import { projectWorkflowHistoryHref } from '$lib/routing';

describe('projectWorkflowHistoryHref (IMM-3332)', () => {
	it('keeps every filter and the cursor in the query', () => {
		expect(projectWorkflowHistoryHref({ slug: 'r d', organization_slug: 'acme' }, { workflow: 'w', states: ['failed', 'running'], startedBy: 'a b', before: 'c' })).toBe(
			'/projects/r%20d/workflows/history?workflow=w&state=failed&state=running&by=a%20b&before=c&org=acme'
		);
	});
});

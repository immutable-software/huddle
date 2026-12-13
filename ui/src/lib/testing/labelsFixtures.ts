import { vi } from 'vitest';
import { ApiError } from '$lib/api';
import type { Label, LabelsClient } from '$lib/api/labels';

/** A project's label, as GET .../labels returns it. */
export const label = (o: Partial<Label> = {}): Label => ({ id: 'l-1', name: 'bug', color: 'amber', project_id: 'p-1', ...o });

/** A labels client whose calls all succeed, as mocks to assert on; no network. */
export function fakeLabelsApi(o: Partial<LabelsClient> = {}) {
	const defaults = {
		list: vi.fn(async () => [] as Label[]),
		create: vi.fn(async (projectID: string, body: { name: string; color: string }) => label({ id: 'l-new', project_id: projectID, ...body })),
		patch: vi.fn(async (projectID: string, id: string, body: { name?: string; color?: string }) => label({ id, project_id: projectID, ...body })),
		remove: vi.fn(async () => {}),
		attach: vi.fn(async () => {}),
		detach: vi.fn(async () => {}),
		attachMany: vi.fn(async (_p: string, _l: string, ids: readonly string[]) => ids.length)
	};
	// The mocks stay typed as mocks for assertions; an override replaces one of them.
	return { ...defaults, ...o } as typeof defaults;
}

/** The refusal of the server, as the client throws it. */
export const refused = (status = 403) => new ApiError(status, 'PUT /labels', { title: 'Forbidden', status } as never);

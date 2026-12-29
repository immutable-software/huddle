import { ApiError, createApiClient, type ApiClient } from './index';
import type { components, paths } from './openapi';

/**
 * A session's progress gauge (IMM-3204, UI IMM-3672): the objective's title, `done` of `total` (null for a percentage
 * gauge), the fill as a whole `percent` and `label`, the value in words ("9 of 17" or "53%"). The agent sets and clears
 * it; the server says it changed with a `progress_changed` notice.
 */
export type SessionProgress = components['schemas']['SessionProgress'];

const PROGRESS_PATH = '/api/v1/projects/{projectID}/sessions/{sessionID}/progress' satisfies keyof paths;

/** GET .../sessions/{sessionID}/progress: the gauge, or null when none is set. */
export async function getSessionProgress(client: ApiClient = createApiClient(), projectID: string, sessionID: string): Promise<SessionProgress | null> {
	const { data, error, response } = await client.GET(PROGRESS_PATH, { params: { path: { projectID, sessionID } } });
	if (!response.ok || !data) throw new ApiError(response.status, `GET ${PROGRESS_PATH}`, error && typeof error === 'object' ? (error as ConstructorParameters<typeof ApiError>[2]) : undefined);
	return data.progress ?? null;
}

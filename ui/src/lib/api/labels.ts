import { ApiError, createApiClient, type ApiClient } from './index';
import type { components, paths } from './openapi';

/**
 * A project's labels (IMM-3301, the UI of IMM-3302): names and colours the project gives its sessions. The routes:
 *
 *   GET, POST        /api/v1/projects/{projectID}/labels
 *   PATCH, DELETE    .../labels/{labelID}
 *   PUT, DELETE      .../labels/{labelID}/sessions/{sessionID}
 *   POST             .../labels/{labelID}/sessions   (bulk, 1 to 200 sessions)
 *
 * The colour is a name of the tone palette, mapped to a `--tone-*` token by the chips; never a hex value.
 */
export const LABEL_COLORS = ['gray', 'blue', 'green', 'amber', 'red', 'orange', 'purple', 'teal', 'pink'] as const;
export type LabelColor = (typeof LABEL_COLORS)[number];

export type Label = components['schemas']['Label'];
/** A label as a session row carries it: id, name and colour. */
export type SessionLabel = components['schemas']['SessionLabel'];

export const LABELS_PATH = '/api/v1/projects/{projectID}/labels' satisfies keyof paths;
export const LABEL_PATH = '/api/v1/projects/{projectID}/labels/{labelID}' satisfies keyof paths;
export const LABEL_SESSIONS_PATH = '/api/v1/projects/{projectID}/labels/{labelID}/sessions' satisfies keyof paths;
export const LABEL_SESSION_PATH = '/api/v1/projects/{projectID}/labels/{labelID}/sessions/{sessionID}' satisfies keyof paths;

/** The most sessions one bulk attach takes. */
export const LABEL_BULK_MAX = 200;

type Problem = ConstructorParameters<typeof ApiError>[2];
const problemOf = (error: unknown): Problem => (error && typeof error === 'object' ? (error as Problem) : undefined);

export interface LabelsClient {
	list(projectID: string, opts?: { signal?: AbortSignal }): Promise<Label[]>;
	create(projectID: string, body: { name: string; color: LabelColor }): Promise<Label>;
	patch(projectID: string, labelID: string, body: { name?: string; color?: LabelColor }): Promise<Label>;
	remove(projectID: string, labelID: string): Promise<void>;
	attach(projectID: string, labelID: string, sessionID: string): Promise<void>;
	detach(projectID: string, labelID: string, sessionID: string): Promise<void>;
	/** Puts the label on up to 200 sessions of the project, all or none; the count that did not carry it yet. */
	attachMany(projectID: string, labelID: string, sessionIDs: readonly string[]): Promise<number>;
}

export function labelsClient(client?: ApiClient): LabelsClient {
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	const c = (client ?? createApiClient()) as any;
	const fail = (what: string, where: string, response: Response, error: unknown) => new ApiError(response.status, `${what} ${where}`, problemOf(error));
	const at = (projectID: string) => `/api/v1/projects/${projectID}/labels`;
	return {
		async list(projectID, opts = {}) {
			const { data, error, response } = await c.GET(LABELS_PATH, { params: { path: { projectID } }, ...(opts.signal ? { signal: opts.signal } : {}) });
			if (!response.ok || !data) throw fail('GET', at(projectID), response, error);
			return (data.labels ?? []) as Label[];
		},
		async create(projectID, body) {
			const { data, error, response } = await c.POST(LABELS_PATH, { params: { path: { projectID } }, body });
			if (!response.ok || !data) throw fail('POST', at(projectID), response, error);
			return data.label as Label;
		},
		async patch(projectID, labelID, body) {
			const { data, error, response } = await c.PATCH(LABEL_PATH, { params: { path: { projectID, labelID } }, body });
			if (!response.ok || !data) throw fail('PATCH', `${at(projectID)}/${labelID}`, response, error);
			return data.label as Label;
		},
		async remove(projectID, labelID) {
			const { error, response } = await c.DELETE(LABEL_PATH, { params: { path: { projectID, labelID } } });
			if (!response.ok) throw fail('DELETE', `${at(projectID)}/${labelID}`, response, error);
		},
		async attach(projectID, labelID, sessionID) {
			const { error, response } = await c.PUT(LABEL_SESSION_PATH, { params: { path: { projectID, labelID, sessionID } } });
			if (!response.ok) throw fail('PUT', `${at(projectID)}/${labelID}/sessions/${sessionID}`, response, error);
		},
		async detach(projectID, labelID, sessionID) {
			const { error, response } = await c.DELETE(LABEL_SESSION_PATH, { params: { path: { projectID, labelID, sessionID } } });
			if (!response.ok) throw fail('DELETE', `${at(projectID)}/${labelID}/sessions/${sessionID}`, response, error);
		},
		async attachMany(projectID, labelID, sessionIDs) {
			const { data, error, response } = await c.POST(LABEL_SESSIONS_PATH, { params: { path: { projectID, labelID } }, body: { session_ids: [...sessionIDs] } });
			if (!response.ok || !data) throw fail('POST', `${at(projectID)}/${labelID}/sessions`, response, error);
			return (data.attached ?? 0) as number;
		}
	};
}

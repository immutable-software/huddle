import { ApiError, createApiClient, problemText, type ApiClient, type PermissionMode } from './index';
import type { components, paths } from './openapi';

/**
 * A project's runs of its organization's workflows (IMM-3034, epic IMM-3032):
 * the client the run view (IMM-3036) will call. These are PROJECT routes:
 * starting and cancelling need `Workflows: Run` in the project, listing and
 * reading `Workflows: Read`, and everyone who may read sees every run. A
 * started run is `pending` until the engine (IMM-3035) picks it up. The routes:
 *
 *   GET, POST   /api/v1/projects/{projectID}/workflow-runs
 *   GET         /api/v1/projects/{projectID}/workflow-runs/{runID}
 *   POST        /api/v1/projects/{projectID}/workflow-runs/{runID}/cancel
 *   POST        /api/v1/projects/{projectID}/workflow-runs/{runID}/steps/{executionID}/answer   (an approval gate, IMM-3179)
 */
export type WorkflowRun = components['schemas']['WorkflowRun'];
export type WorkflowRunDetail = components['schemas']['WorkflowRunDetail'];
export type WorkflowRunStep = components['schemas']['WorkflowRunStep'];
/** A workflow as the project's Run form needs it: name and declared inputs, no steps. */
export type ProjectWorkflow = components['schemas']['ProjectWorkflow'];

export const PROJECT_WORKFLOWS_PATH = '/api/v1/projects/{projectID}/workflows' satisfies keyof paths;

export const WORKFLOW_RUNS_PATH = '/api/v1/projects/{projectID}/workflow-runs' satisfies keyof paths;
export const WORKFLOW_RUN_PATH = '/api/v1/projects/{projectID}/workflow-runs/{runID}' satisfies keyof paths;
export const WORKFLOW_GATE_ANSWER_PATH = '/api/v1/projects/{projectID}/workflow-runs/{runID}/steps/{executionID}/answer' satisfies keyof paths;
export const WORKFLOW_RUN_CANCEL_PATH = '/api/v1/projects/{projectID}/workflow-runs/{runID}/cancel' satisfies keyof paths;

/** A row of the organization's run list (IMM-3304): the run and its current step, without the steps. */
export type OrganizationWorkflowRun = components['schemas']['OrganizationWorkflowRun'];
export const ORGANIZATION_WORKFLOW_RUNS_PATH = '/api/v1/workflow-runs' satisfies keyof paths;

type Problem = ConstructorParameters<typeof ApiError>[2];
const problemOf = (error: unknown): Problem => (error && typeof error === 'object' ? (error as Problem) : undefined);

export interface WorkflowRunsRegistry {
	/** The workflows the project can run (its organization's), by name: reached by a project member, unlike the organization's own list. */
	workflows(): Promise<ProjectWorkflow[]>;
	/** Newest first; `workflowID` narrows it to one workflow. */
	list(opts?: { workflowID?: string; status?: WorkflowRun['status'] | WorkflowRun['status'][]; startedBy?: string; limit?: number; before?: string }): Promise<WorkflowRun[]>;
	/** One page and the cursor of the next (absent on the last page); pass it back as `before`. */
	page(opts?: { workflowID?: string; status?: WorkflowRun['status'] | WorkflowRun['status'][]; startedBy?: string; limit?: number; before?: string }): Promise<{ runs: WorkflowRun[]; nextBefore?: string }>;
	get(runID: string): Promise<WorkflowRunDetail>;
	/**
	 * `inputs` is a value for each declared input, by name. IMM-3236: `opts.permissionMode` is the mode every step
	 * session starts in, sent only when given (absent is the project's default); accept_edits and auto need
	 * PermissionRules: Create (403 otherwise).
	 */
	start(workflowID: string, inputs?: Record<string, string>, opts?: { permissionMode?: PermissionMode }): Promise<WorkflowRunDetail>;
	cancel(runID: string): Promise<WorkflowRunDetail>;
	/** Answers a waiting approval gate (IMM-3179): `answerID` is one of the gate's answers; `output` holds a value for each field it declares. The first answer wins (a second is a 409). */
	answerGate(runID: string, executionID: string, body: { answer_id: string; comment?: string; output?: Record<string, unknown> }): Promise<WorkflowRunDetail>;
}

/** The operations over one project's workflow runs. */
export function workflowRunsRegistry(projectID: string, client?: ApiClient): WorkflowRunsRegistry {
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	const c = (client ?? createApiClient()) as any;
	const where = `/api/v1/projects/${projectID}/workflow-runs`;
	const fail = (what: string, response: Response, error: unknown) => new ApiError(response.status, `${what} ${where}`, problemOf(error));
	const ids = (runID?: string) => ({ path: { projectID, ...(runID ? { runID } : {}) } });
	return {
		async workflows() {
			const { data, error, response } = await c.GET(PROJECT_WORKFLOWS_PATH, { params: ids() });
			if (!response.ok || !data) throw new ApiError(response.status, `GET /api/v1/projects/${projectID}/workflows`, problemOf(error));
			return (data.workflows ?? []) as ProjectWorkflow[];
		},
		async page(opts = {}) {
			const query = {
				...(opts.workflowID ? { workflow_id: opts.workflowID } : {}),
				...(opts.status && [opts.status].flat().length > 0 ? { status: [opts.status].flat() } : {}),
				...(opts.startedBy ? { started_by: opts.startedBy } : {}),
				...(opts.limit ? { limit: opts.limit } : {}),
				...(opts.before ? { before: opts.before } : {})
			};
			const { data, error, response } = await c.GET(WORKFLOW_RUNS_PATH, { params: { ...ids(), query } });
			if (!response.ok || !data) throw fail('GET', response, error);
			return { runs: (data.runs ?? []) as WorkflowRun[], nextBefore: data.next_before || undefined };
		},
		async list(opts = {}) {
			return (await this.page(opts)).runs;
		},
		async get(runID) {
			const { data, error, response } = await c.GET(WORKFLOW_RUN_PATH, { params: ids(runID) });
			if (!response.ok || !data) throw fail('GET', response, error);
			return data.run as WorkflowRunDetail;
		},
		async start(workflowID, inputs, opts = {}) {
			const body = { workflow_id: workflowID, ...(inputs ? { inputs } : {}), ...(opts.permissionMode ? { permission_mode: opts.permissionMode } : {}) };
			const { data, error, response } = await c.POST(WORKFLOW_RUNS_PATH, { params: ids(), body });
			if (!response.ok || !data) throw fail('POST', response, error);
			return data.run as WorkflowRunDetail;
		},
		async answerGate(runID, executionID, body) {
			const { data, error, response } = await c.POST(WORKFLOW_GATE_ANSWER_PATH, { params: { path: { projectID, runID, executionID } }, body });
			if (!response.ok || !data) throw fail('POST', response, error);
			return data.run as WorkflowRunDetail;
		},
		async cancel(runID) {
			const { data, error, response } = await c.POST(WORKFLOW_RUN_CANCEL_PATH, { params: ids(runID) });
			if (!response.ok || !data) throw fail('POST', response, error);
			return data.run as WorkflowRunDetail;
		}
	};
}

/**
 * One page of the organization's runs the caller may read, most recent activity first (IMM-3304,
 * GET /api/v1/workflow-runs). `organization` is an id or slug; `nextCursor` (absent on the last page)
 * is passed back as `cursor`. A row's steps come from `workflowRunsRegistry(project_id).get(run_id)`
 * when it expands.
 */
export async function listOrganizationWorkflowRuns(
	organization: string,
	opts: { project?: string; state?: OrganizationWorkflowRun['state']; limit?: number; cursor?: string; hidden?: boolean; archived?: boolean } = {},
	client?: ApiClient
): Promise<{ runs: OrganizationWorkflowRun[]; nextCursor?: string }> {
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	const c = (client ?? createApiClient()) as any;
	const query = {
		organization,
		...(opts.project ? { project: opts.project } : {}),
		...(opts.state ? { state: opts.state } : {}),
		...(opts.limit ? { limit: opts.limit } : {}),
		...(opts.cursor ? { cursor: opts.cursor } : {}),
		...(opts.hidden ? { hidden: true } : {}),
		...(opts.archived ? { archived: true } : {})
	};
	const { data, error, response } = await c.GET(ORGANIZATION_WORKFLOW_RUNS_PATH, { params: { query } });
	if (!response.ok || !data) throw new ApiError(response.status, `GET ${ORGANIZATION_WORKFLOW_RUNS_PATH}`, problemOf(error));
	return { runs: (data.runs ?? []) as OrganizationWorkflowRun[], nextCursor: data.next_cursor || undefined };
}

/**
 * Plain words for a failed run call, by status. A 422 carries the server's own
 * text (a missing input, or the warning that stops the workflow), shown as
 * text only. `what` is the verb for a 403.
 */
export function workflowRunErrorText(e: unknown, what = 'start'): string {
	if (e instanceof ApiError) {
		const detail = problemText(e.problem);
		if (e.status === 422 && what === 'answer') return detail !== '' ? `That answer was not accepted: ${detail}` : 'That answer was not accepted.';
		if (e.status === 422) return detail !== '' ? `That run was not started: ${detail}` : 'That run was not started: the server refused it.';
		if (e.status === 409) return what === 'answer' ? 'Someone else has already answered this, or the run has ended.' : 'That run has already ended.';
		if (e.status === 403) return `You do not have permission to ${what} workflow runs in this project.`;
		if (e.status === 404) return 'That workflow or run is gone.';
		if (detail !== '') return detail;
		return `The server refused that (${e.status}). Please try again.`;
	}
	return 'Something went wrong. Please try again.';
}

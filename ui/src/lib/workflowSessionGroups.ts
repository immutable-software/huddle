import { projectWorkflowsHref } from './routing';
import type { components } from './api/openapi';
import type { OrganizationWorkflowRun } from './api/workflowRuns';

/** The run a workflow step session belongs to, as the sessions lists return it (IMM-3173). */
export type SessionRun = components['schemas']['SessionWorkflowRun'];

/** One entry of a sessions list: an ordinary session, or a workflow run's step sessions under one line. */
export type SessionEntry<T> = { kind: 'session'; row: T } | { kind: 'run'; run: SessionRun; rows: T[] };

const STATUS_TEXT: Record<string, string> = {
	pending: 'Pending',
	running: 'Running',
	waiting: 'Waiting for approval',
	finished: 'Finished',
	failed: 'Failed',
	cancelled: 'Cancelled'
};

/** The text of a run's status, or the status itself when it is one this client does not know. */
export function runStatusText(status: string): string {
	return STATUS_TEXT[status] ?? status;
}

/** The line over a run's step sessions: `<workflow name> - <status>`. */
export function runHeading(run: SessionRun): string {
	return `${run.workflow_name} - ${runStatusText(run.status)}`;
}

/** The link to a run's page (the project's Workflows tab, which opens the run). */
export function runHref(run: SessionRun, project: { slug: string; organization_slug?: string }): string {
	return projectWorkflowsHref(project, { run: run.run_id });
}

/**
 * The order of a run tree's step sessions under one line (IMM-3181): by when each step started, since `seq` counts per
 * run; a row without a time (an older server) falls back to `seq`.
 */
function byStart(a: SessionRun | undefined, b: SessionRun | undefined): number {
	// Parsed, not compared as text: RFC 3339 times with and without a fraction do not sort as strings.
	const x = a?.at ? Date.parse(a.at) : NaN;
	const y = b?.at ? Date.parse(b.at) : NaN;
	if (!Number.isNaN(x) && !Number.isNaN(y) && x !== y) return x - y;
	return (a?.seq ?? 0) - (b?.seq ?? 0);
}

/**
 * Group a list's workflow step sessions by run (IMM-3173). A run's line takes the place of the first of its sessions in
 * `rows`, wherever the others are, and its steps follow in the order they started. A child run's steps (IMM-3181) group under the TOP run's line: the server sends the top run as `run_id`, with `step_run_id` naming the child. An ordinary session, and a step session
 * the caller may not read the run of (the server leaves `workflow_run` out), stays a plain row in its place. The run's
 * status is the one the server sent with the row, so a refresh of the list updates the line.
 */
export function groupByRun<T extends { workflow_run?: SessionRun }>(rows: readonly T[]): SessionEntry<T>[] {
	const out: SessionEntry<T>[] = [];
	const at = new Map<string, Extract<SessionEntry<T>, { kind: 'run' }>>();
	for (const row of rows) {
		const run = row.workflow_run;
		if (!run) {
			out.push({ kind: 'session', row });
			continue;
		}
		const have = at.get(run.run_id);
		if (have) {
			have.rows.push(row);
			continue;
		}
		const entry: Extract<SessionEntry<T>, { kind: 'run' }> = { kind: 'run', run, rows: [row] };
		at.set(run.run_id, entry);
		out.push(entry);
	}
	for (const entry of at.values()) entry.rows.sort((a, b) => byStart(a.workflow_run, b.workflow_run));
	return out;
}

/** One entry of the side menu's list (IMM-3309): an ordinary session, or a workflow run from the organization's run list. */
export type ListEntry<T> = { kind: 'session'; row: T } | { kind: 'run'; run: OrganizationWorkflowRun };

/**
 * The list's rows with the organization's workflow runs among them (IMM-3309). A run is one entry: the step sessions of
 * a run in `runs` are left out here, since they are the run's steps when it expands. A step session whose run is not in
 * `runs` (the list has not answered, or the run is of another organization) stays a plain row. Each run goes before the
 * first session last active before it, so a run sits by its last activity in a list ordered by recency; the runs keep
 * their own order (the server's, most recent first). With another sort the runs still follow their activity.
 */
export function mergeRuns<T extends { updated_at: string; workflow_run?: SessionRun }>(rows: readonly T[], runs: readonly OrganizationWorkflowRun[]): ListEntry<T>[] {
	const ids = new Set(runs.map((r) => r.run_id));
	const sessions = rows.filter((r) => !r.workflow_run || !ids.has(r.workflow_run.run_id));
	const out: ListEntry<T>[] = [];
	let next = 0;
	const time = (v: string) => Date.parse(v) || 0;
	for (const row of sessions) {
		while (next < runs.length && time(runs[next].last_activity_at) >= time(row.updated_at)) out.push({ kind: 'run', run: runs[next++] });
		out.push({ kind: 'session', row });
	}
	while (next < runs.length) out.push({ kind: 'run', run: runs[next++] });
	return out;
}

/** The runs a search and the project filter let through: by workflow or step name (the project is the caller's `project` id or slug). */
export function filterRuns(runs: readonly OrganizationWorkflowRun[], f: { search: string; project: string; pinnedOnly?: boolean }): OrganizationWorkflowRun[] {
	const words = f.search.toLocaleLowerCase().split(/\s+/).filter((w) => w !== '');
	return runs.filter((r) => {
		if (f.project && r.project_id !== f.project && r.project_slug !== f.project) return false;
		// Hide unpinned (IMM-3363).
		if (f.pinnedOnly && !r.pinned) return false;
		const text = `${r.workflow_name}\n${r.step_name ?? ''}\n${r.project_slug}`.toLocaleLowerCase();
		return words.every((w) => text.includes(w));
	});
}

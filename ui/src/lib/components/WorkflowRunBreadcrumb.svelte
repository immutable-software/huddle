<script lang="ts" module>
	import type { WorkflowRunDetail } from '$lib/api/workflowRuns';

	export interface Level {
		id: string;
		/** The workflow of this run. */
		workflow: string;
		/** What the trail calls it: the top run's workflow, below it the step opened to get here (and the item, in a for-each). */
		label: string;
		status: string;
	}

	/** The step this run is of, as its parent read it: the step's name, and the item's number when it is a for-each's. */
	export function stepLabel(parent: Pick<WorkflowRunDetail, 'steps' | 'children'>, run: { id: string; workflow_name: string }): string {
		const child = (parent.children ?? []).find((c) => c.id === run.id);
		const exec = child && (parent.steps ?? []).find((s) => s.id === child.parent_step_execution_id);
		if (!child || !exec) return run.workflow_name;
		return child.item !== undefined ? `${exec.step_name}, item ${child.item_index + 1}` : exec.step_name;
	}
</script>

<script lang="ts">
	import { workflowRunsRegistry } from '$lib/api/workflowRuns';

	/**
	 * Where a child run sits (IMM-3181, IMM-3557): the runs above it, outermost first, ending at this run, as the trail
	 * `Runs > Epic flow > Implement pass 2 > Review loop` (every level but the last a link back up) and a bar naming this
	 * run's workflow, its state, the step it is a run of, and "Back to <parent>". The run read names only its parent, so
	 * the levels are read through their parents (a tree is at most 5 deep); a run that cannot be read (gone, or not
	 * permitted) ends the trail there. A top run shows neither. `up` reports the parent's address, for Escape.
	 */
	let {
		projectID,
		run,
		back,
		runHref,
		up = $bindable('')
	}: { projectID: string; run: Pick<WorkflowRunDetail, 'id' | 'workflow_name' | 'status' | 'parent_run_id'>; back?: string; runHref: (runID: string) => string; up?: string } = $props();

	// Keyed on the parent's id alone: the page re-reads the run every few seconds, and a new object with the same
	// parent must not refetch the trail.
	const parentID = $derived(run.parent_run_id);
	let above: WorkflowRunDetail[] = $state([]);
	$effect(() => {
		const start = parentID;
		above = [];
		if (!start) return;
		const reg = workflowRunsRegistry(projectID);
		let live = true;
		void (async () => {
			const found: WorkflowRunDetail[] = [];
			let next: string | undefined = start;
			for (let n = 0; next && n < 6; n++) {
				// A repeated id would be a cycle (and a duplicate key below): stop there.
				if (found.some((u) => u.id === next)) break;
				try {
					const r: WorkflowRunDetail = await reg.get(next);
					found.unshift(r);
					next = r.parent_run_id;
				} catch {
					break;
				}
			}
			if (live) above = found;
		})();
		return () => (live = false);
	});

	/** Each level's label comes from the level above it. */
	const levels = $derived.by(() => {
		const out: Level[] = above.map((r, i) => ({ id: r.id, workflow: r.workflow_name, status: r.status, label: i === 0 ? r.workflow_name : stepLabel(above[i - 1], r) }));
		const parent = above[above.length - 1];
		out.push({ id: run.id, workflow: run.workflow_name, status: run.status, label: parent ? stepLabel(parent, run) : run.workflow_name });
		return out;
	});
	const here = $derived(levels[levels.length - 1]);
	const parent = $derived(levels.length > 1 ? levels[levels.length - 2] : undefined);
	$effect(() => {
		up = run.parent_run_id ? runHref(run.parent_run_id) : '';
	});
</script>

{#if run.parent_run_id}
	<nav aria-label="Run ancestry" data-testid="run-breadcrumb">
		<ol>
			{#if back}<li><a href={back}>Runs</a></li>{/if}
			{#each levels.slice(0, -1) as c, i (c.id)}
				<li><a href={runHref(c.id)} data-testid={i === 0 ? 'breadcrumb-top' : undefined}>{c.label}</a></li>
			{/each}
			<li aria-current="page">{here.label}</li>
		</ol>
	</nav>
	<div class="level" data-testid="run-level">
		<span class="name">{run.workflow_name}</span>
		<span class="state" data-status={run.status}>{run.status === 'waiting' ? 'Waiting for an answer' : run.status.charAt(0).toUpperCase() + run.status.slice(1)}</span>
		{#if above.length > 0}<span class="of">run of {here.label}</span>{/if}
		<a class="up" href={runHref(run.parent_run_id)} data-testid="back-to-parent">↑ Back to {parent?.label ?? 'the run above'}</a>
	</div>
{/if}

<style>
	ol {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs, 0.25rem);
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li:not(:last-child)::after {
		content: '>';
		margin-left: var(--space-xs, 0.25rem);
		color: var(--ink-dim);
	}
	li {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		overflow-wrap: anywhere;
	}
	a {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
	}
	.level {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs, 0.25rem) var(--space-s, 0.5rem);
		padding: 0 var(--space-s, 0.5rem);
		border-block: 1px solid var(--divider);
		background: color-mix(in srgb, var(--accent) 7%, var(--page));
		font-size: var(--text-s);
	}
	.name {
		font-weight: var(--font-semibold, 600);
	}
	.state[data-status='failed'] {
		color: var(--red);
	}
	.state[data-status='finished'] {
		color: var(--tone-green);
	}
	.of {
		color: var(--ink-dim);
	}
	.up {
		margin-left: auto;
	}
</style>

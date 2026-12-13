<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { workflowRunErrorText, workflowRunsRegistry, type ProjectWorkflow, type WorkflowRun } from '$lib/api/workflowRuns';
	import { projectWorkflowHistoryHref, projectWorkflowsHref } from '$lib/routing';
	import RunStateIcon, { RUN_STATUS_LABEL, type RunStatus } from '$lib/components/RunStateIcon.svelte';

	/**
	 * A project's workflow run history (IMM-3332): a table of runs, newest first, a page at a time. The filters and the
	 * page cursor live in the address (`workflow`, `state` (several), `by`, `before`), so a link or a reload keeps them.
	 * The server narrows by workflow and by one status; several states and the starter are narrowed here, on the page
	 * the server returned (a page may hold fewer rows than asked for).
	 */
	let {
		project,
		canRun = false,
		workflow = '',
		states = [],
		startedBy = '',
		before = ''
	}: {
		project: { id: string; slug: string; organization_slug?: string };
		canRun?: boolean;
		workflow?: string;
		states?: string[];
		startedBy?: string;
		before?: string;
	} = $props();

	const STATUSES = ['pending', 'running', 'waiting', 'finished', 'failed', 'cancelled'] as const;
	let workflows: ProjectWorkflow[] = $state([]);
	let runs: WorkflowRun[] = $state([]);
	let next: string | undefined = $state();
	let loading = $state(true);
	let error: string | null = $state(null);
	let token = 0;
	let by = $state('');
	$effect(() => {
		by = startedBy;
	});

	const shown = $derived(
		runs.filter((r) => (states.length === 0 || states.includes(r.status)) && (!startedBy || r.started_by.toLowerCase().includes(startedBy.toLowerCase())))
	);

	async function load() {
		const mine = ++token;
		loading = true;
		error = null;
		try {
			const p = await workflowRunsRegistry(project.id).page({
				...(workflow ? { workflowID: workflow } : {}),
				...(states.length === 1 ? { status: states[0] as WorkflowRun['status'] } : {}),
				...(before ? { before } : {})
			});
			if (mine !== token) return;
			runs = p.runs;
			next = p.nextBefore;
		} catch (e) {
			if (mine !== token) return;
			error = workflowRunErrorText(e, 'see');
		} finally {
			if (mine === token) loading = false;
		}
	}

	// Reload whenever the address's filters or cursor change.
	$effect(() => {
		void [workflow, states.join(','), before];
		void load();
	});

	onMount(async () => {
		if (!canRun) return;
		try {
			workflows = await workflowRunsRegistry(project.id).workflows();
		} catch {
			// The select then offers only "All workflows"; the runs still list.
		}
	});

	const go = (at: { workflow?: string; states?: string[]; startedBy?: string; before?: string }) => void goto(projectWorkflowHistoryHref(project, at));
	const toggle = (s: string, on: boolean) => go({ workflow, states: STATUSES.filter((x) => (x === s ? on : states.includes(x))), startedBy });

	const when = (t?: string) => (t ? new Date(t).toLocaleString() : '');
	function took(r: WorkflowRun): string {
		if (!r.finished_at) return r.status === 'pending' ? '' : 'running';
		const s = Math.max(0, Math.round((Date.parse(r.finished_at) - Date.parse(r.created_at)) / 1000));
		if (s < 60) return `${s}s`;
		if (s < 3600) return `${Math.floor(s / 60)}m ${s % 60}s`;
		return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
	}
</script>

<section class="history" aria-labelledby="history-heading">
	<h2 id="history-heading">History</h2>
	<p><a href={projectWorkflowsHref(project)}>Back to Workflows</a></p>
	<form class="filters" onsubmit={(e) => (e.preventDefault(), go({ workflow, states, startedBy: by }))}>
		<label class="field">Workflow
			<select value={workflow} onchange={(e) => go({ workflow: e.currentTarget.value, states, startedBy })}>
				<option value="">All workflows</option>
				{#each workflows as w (w.id)}<option value={w.id} selected={w.id === workflow}>{w.name}</option>{/each}
			</select>
		</label>
		<fieldset class="field">
			<legend>State</legend>
			<span class="checks">
				{#each STATUSES as s (s)}
					<label class="check"><input type="checkbox" checked={states.includes(s)} onchange={(e) => toggle(s, e.currentTarget.checked)} />{RUN_STATUS_LABEL[s]}</label>
				{/each}
			</span>
		</fieldset>
		<label class="field">Started by
			<input type="search" bind:value={by} onchange={() => go({ workflow, states, startedBy: by })} />
		</label>
	</form>
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	{#if loading}
		<p role="status">Loading runs…</p>
	{:else if shown.length === 0 && !error}
		<p>No runs match.</p>
	{:else if shown.length > 0}
		<div class="scroll">
			<table aria-label="Workflow runs">
				<thead>
					<tr><th scope="col">Workflow</th><th scope="col">State</th><th scope="col">Started by</th><th scope="col">Started</th><th scope="col">Duration</th><th scope="col"><span class="sr-only">Open</span></th></tr>
				</thead>
				<tbody>
					{#each shown as r (r.id)}
						<tr data-testid="history-row">
							<td><a href={projectWorkflowsHref(project, { run: r.id })}>{r.workflow_name}</a></td>
							<td><span class="state"><RunStateIcon status={r.status as RunStatus} />{RUN_STATUS_LABEL[r.status as RunStatus]}</span></td>
							<td>{r.started_by}</td>
							<td>{when(r.created_at)}</td>
							<td>{took(r)}</td>
							<td><a href={projectWorkflowsHref(project, { run: r.id })} aria-label="Open run {r.workflow_name}">Open</a></td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
	{#if next && !loading}
		<p><a class="button" href={projectWorkflowHistoryHref(project, { workflow, states, startedBy, before: next })}>Older runs</a></p>
	{/if}
</section>

<style>
	.history {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}
	h2,
	p {
		margin: 0;
	}
	.filters {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-s, 0.5rem);
		align-items: end;
	}
	.field {
		display: grid;
		gap: var(--space-xs, 0.25rem);
		min-width: 0;
		margin: 0;
		padding: 0;
		border: 0;
	}
	.field select,
	.field input[type='search'] {
		min-height: 44px;
	}
	.checks {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs, 0.25rem) var(--space-s, 0.5rem);
	}
	.check {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs, 0.25rem);
		min-height: 44px;
	}
	.scroll {
		overflow-x: auto;
		max-width: 100%;
	}
	table {
		border-collapse: collapse;
		width: 100%;
	}
	th,
	td {
		text-align: left;
		padding: var(--space-xs, 0.25rem) var(--space-s, 0.5rem);
		border-bottom: var(--edge-width) solid var(--border);
		white-space: nowrap;
	}
	.state {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs, 0.25rem);
	}
	.button {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
		min-width: 44px;
	}
	.error {
		color: var(--tone-red);
		overflow-wrap: anywhere;
	}
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
</style>

<script lang="ts">
	import { userDirectory } from '$lib/userDirectory.svelte';
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { workflowRunErrorText, workflowRunsRegistry, type ProjectWorkflow, type WorkflowRun } from '$lib/api/workflowRuns';
	import { createApiClient, listProjectMembers, listUsers } from '$lib/api';
	import { projectWorkflowHistoryHref, projectWorkflowsHref } from '$lib/routing';
	import SettingsTable, { type SettingsColumn } from '$lib/components/settings/SettingsTable.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import RunStateIcon, { RUN_STATUS_LABEL, type RunStatus } from '$lib/components/RunStateIcon.svelte';

	/**
	 * A project's workflow run history (IMM-3332): a table of runs, newest first, a page at a time. The filters and the
	 * page cursor live in the address (`workflow`, `state` (several), `by`, `before`), so a link or a reload keeps them.
	 * The server narrows by workflow, by any of several states and by starter (the person's exact id), so a page is
	 * full and older runs can be found. "Started by" is a select of the project's people (named through the users
	 * directory); it is a text field of the exact id when the people cannot be read.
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

	const runColumns: SettingsColumn<WorkflowRun>[] = [
		{ key: 'workflow', label: 'Workflow' },
		{ key: 'state', label: 'State' },
		{ key: 'step', label: 'Step' },
		{ key: 'by', label: 'Started by' },
		{ key: 'started', label: 'Started' },
		{ key: 'duration', label: 'Duration' }
	];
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
	// The project's people as [id, name]; empty when they cannot be read (the field is then text).
	let people: [string, string][] = $state([]);
	const names = $derived(new Map(people));
	const options = $derived(startedBy && !people.some(([id]) => id === startedBy) ? [...people, [startedBy, startedBy] as [string, string]] : people);

	async function load() {
		const mine = ++token;
		loading = true;
		error = null;
		try {
			const p = await workflowRunsRegistry(project.id).page({
				...(workflow ? { workflowID: workflow } : {}),
				...(states.length > 0 ? { status: states as WorkflowRun['status'][] } : {}),
				...(startedBy ? { startedBy } : {}),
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
		void [workflow, states.join(','), startedBy, before];
		void load();
	});

	onMount(async () => {
		void loadPeople();
		if (!canRun) return;
		try {
			workflows = await workflowRunsRegistry(project.id).workflows();
		} catch {
			// The select then offers only "All workflows"; the runs still list.
		}
	});

	async function loadPeople() {
		try {
			const client = createApiClient();
			const ids = await listProjectMembers(client, project.id);
			const names = new Map<string, string>();
			try {
				for (let i = 0; i < ids.length; i += 200) for (const u of await listUsers(client, ids.slice(i, i + 200))) names.set(u.subject, u.name || u.email || 'a former member');
			} catch {
				// A neutral label stands in for names (never the id).
			}
			people = ids.map((id) => [id, names.get(id) ?? 'a former member'] as [string, string]).sort((a, b) => a[1].localeCompare(b[1]));
		} catch {
			// The field stays a text field of the exact id.
		}
	}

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
	<p><SettingsAction glyph="back" label="Back to Workflows" href={projectWorkflowsHref(project)} /></p>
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
			{#if people.length > 0}
				<select value={startedBy} onchange={(e) => go({ workflow, states, startedBy: e.currentTarget.value })}>
					<option value="">Anyone</option>
					{#each options as [id, name] (id)}<option value={id} selected={id === startedBy}>{name}</option>{/each}
				</select>
			{:else}
				<input type="search" bind:value={by} onchange={() => go({ workflow, states, startedBy: by.trim() })} />
			{/if}
		</label>
	</form>
	{#if loading}
		<p role="status">Loading runs…</p>
	{:else}
		<SettingsTable
			label="Workflow runs"
			items={runs}
			key={(r) => r.id}
			columns={runColumns}
			rowTestId="history-row"
			empty="No runs match."
			{error}
		>
			{#snippet cell(r, c)}
				{#if c.key === 'workflow'}<a href={projectWorkflowsHref(project, { run: r.id })}>{r.workflow_name}</a>
				{:else if c.key === 'state'}<span class="state"><RunStateIcon status={r.status as RunStatus} />{RUN_STATUS_LABEL[r.status as RunStatus]}</span>
				{:else if c.key === 'step'}{r.step_name ?? ''}{#if r.step_name && r.step_status}<span class="sub"> ({RUN_STATUS_LABEL[r.step_status as RunStatus] ?? r.step_status})</span>{/if}
				{:else if c.key === 'by'}{userDirectory.person(r.started_by)}
				{:else if c.key === 'started'}{when(r.created_at)}
				{:else}{took(r)}{/if}
			{/snippet}
			{#snippet actions(r)}
				<SettingsAction glyph="open" label="Open" ariaLabel="Open run {r.workflow_name}" href={projectWorkflowsHref(project, { run: r.id })} />
			{/snippet}
		</SettingsTable>
	{/if}
	{#if next && !loading}
		<p><SettingsAction glyph="open" label="Older runs" href={projectWorkflowHistoryHref(project, { workflow, states, startedBy, before: next })} /></p>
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
		min-height: var(--control-h);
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
		min-height: var(--control-h);
	}
	.state {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs, 0.25rem);
	}
	.sub {
		color: var(--text-dim, inherit);
	}
</style>

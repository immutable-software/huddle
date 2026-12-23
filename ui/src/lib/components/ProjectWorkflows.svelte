<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { ApiError } from '$lib/api';
	import { workflowRunErrorText, workflowRunsRegistry, type ProjectWorkflow, type WorkflowRunDetail } from '$lib/api/workflowRuns';
	import { projectWorkflowHistoryHref, projectWorkflowsHref } from '$lib/routing';
	import SettingsTable, { type SettingsColumn } from '$lib/components/settings/SettingsTable.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import WorkflowRunForm from '$lib/components/WorkflowRunForm.svelte';
	import WorkflowRunsList from '$lib/components/WorkflowRunsList.svelte';
	import WorkflowRunView from '$lib/components/WorkflowRunView.svelte';

	/**
	 * A project's Workflows tab (IMM-3036): the organization's workflows with a Run button (for a caller who may run
	 * them), the project's runs, and one run's view when `run` names it. Every refusal is the server's to make.
	 * IMM-3236: `canReadMode` and `canChooseMode` go to the run form's Permission mode choice.
	 */
	let {
		project,
		run = '',
		canRun = false,
		canRead = false,
		canReadMode = false,
		canChooseMode = false
	}: {
		project: { id: string; organization_id: string; slug: string; organization_slug?: string };
		run?: string;
		canRun?: boolean;
		canRead?: boolean;
		canReadMode?: boolean;
		canChooseMode?: boolean;
	} = $props();

	const wfColumns: SettingsColumn<ProjectWorkflow>[] = [
		{ key: 'name', label: 'Name' },
		{ key: 'description', label: 'Description' },
		{ key: 'inputs', label: 'Inputs' }
	];
	let workflows: ProjectWorkflow[] = $state([]);
	let loadError: string | null = $state(null);
	let loaded = $state(false);
	let running: ProjectWorkflow | null = $state(null);
	let reload = $state(0);

	onMount(async () => {
		if (!canRun) return;
		try {
			workflows = await workflowRunsRegistry(project.id).workflows();
		} catch (e) {
			loadError = e instanceof ApiError && e.status === 403 ? 'You cannot list this project’s workflows.' : workflowRunErrorText(e, 'see');
		} finally {
			loaded = true;
		}
	});

	function started(r: WorkflowRunDetail) {
		running = null;
		reload++;
		void goto(projectWorkflowsHref(project, { run: r.id }));
	}
</script>

<div class="stack">
	{#if !canRead && !canRun}
		<p role="alert">Workflow runs need a Contributor role or above in this project.</p>
	{:else if run}
		<WorkflowRunView projectID={project.id} runID={run} {canRun} back={projectWorkflowsHref(project)} runHref={(id) => projectWorkflowsHref(project, { run: id })} editorHref={project.organization_slug ? (id) => `/orgs/${project.organization_slug}/workflows/${id}/editor` : undefined} />
	{:else}
		{#if canRun}
			<section class="available" aria-labelledby="workflows-heading">
				<h2 id="workflows-heading">Workflows</h2>
				{#if loadError}
					<p class="error" role="alert">{loadError}</p>
				{:else if !loaded}
					<p role="status">Loading workflows…</p>
				{:else}
					<SettingsTable
						label="Workflows"
						items={workflows}
						key={(w) => w.id}
						columns={wfColumns}
						empty="The organization has no workflows yet."
					>
						{#snippet cell(w, c)}
							{#if c.key === 'name'}<span class="name">{w.name}</span>
							{:else if c.key === 'description'}{w.description}
							{:else}{(w.inputs ?? []).length}{/if}
						{/snippet}
						{#snippet actions(w)}
							<SettingsAction glyph="run" label="Run..." ariaLabel="Run... {w.name}" onclick={() => (running = w)} />
							{#if canRead}<SettingsAction glyph="open" label="History" ariaLabel="History of {w.name}" href={projectWorkflowHistoryHref(project, { workflow: w.id })} />{/if}
						{/snippet}
					</SettingsTable>
				{/if}
			</section>
		{/if}
		{#if canRead}
			<WorkflowRunsList projectID={project.id} {project} {reload} />
		{/if}
	{/if}
</div>

{#if running}
	<WorkflowRunForm projectID={project.id} workflow={running} {canReadMode} {canChooseMode} onstarted={started} oncancel={() => (running = null)} />
{/if}

<style>
	.stack,
	.available {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}
	h2,
	p {
		margin: 0;
	}
	.error {
		color: var(--tone-red);
		overflow-wrap: anywhere;
	}
</style>

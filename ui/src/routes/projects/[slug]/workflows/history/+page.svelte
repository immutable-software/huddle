<script lang="ts">
	import { page } from '$app/state';
	import { projectAccess } from '$lib/api';
	import WorkflowRunHistory from '$lib/components/WorkflowRunHistory.svelte';
	import { getProjectContext } from '$lib/components/projectContext';

	/** A project's workflow run history (IMM-3332), filters and page cursor from the address. For a caller who may read runs; the API decides. */
	const ctx = getProjectContext();
	const project = $derived(ctx.project);
	const access = $derived(projectAccess(ctx.me));
	const canRun = $derived(access.canRunWorkflows(project.id, project.organization_id));
	const canRead = $derived(access.canReadWorkflowRuns(project.id, project.organization_id));
	const q = $derived(page.url.searchParams);
</script>

{#if canRead}
	<WorkflowRunHistory
		{project}
		{canRun}
		workflow={q.get('workflow') ?? ''}
		states={q.getAll('state')}
		startedBy={q.get('by') ?? ''}
		before={q.get('before') ?? ''}
	/>
{:else}
	<p role="alert">You do not have permission to view the workflow runs of this project.</p>
{/if}

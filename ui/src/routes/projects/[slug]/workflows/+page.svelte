<script lang="ts">
	import { page } from '$app/state';
	import { projectAccess } from '$lib/api';
	import ProjectWorkflows from '$lib/components/ProjectWorkflows.svelte';
	import { getProjectContext } from '$lib/components/projectContext';

	/**
	 * A project's Workflows page (IMM-3036, IMM-3310), `?run=<id>` for one run's view. For a caller who may run workflows
	 * or read their runs here; the API decides. IMM-3236: the run form's Permission mode choice: the default is named
	 * with PermissionRules: Read, Auto needs Create.
	 */
	const ctx = getProjectContext();
	const project = $derived(ctx.project);
	const access = $derived(projectAccess(ctx.me));
	const canRun = $derived(access.canRunWorkflows(project.id, project.organization_id));
	const canRead = $derived(access.canReadWorkflowRuns(project.id, project.organization_id));
</script>

{#if canRun || canRead}
	<ProjectWorkflows
		{project}
		run={page.url.searchParams.get('run') ?? ''}
		{canRun}
		{canRead}
		canReadMode={access.canReadPermissionRules(project.id, project.organization_id)}
		canChooseMode={access.canCreatePermissionRules(project.id, project.organization_id)}
	/>
{:else}
	<p role="alert">You do not have permission to view the workflows of this project.</p>
{/if}

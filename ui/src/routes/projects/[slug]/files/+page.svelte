<script lang="ts">
	import { page } from '$app/state';
	import { projectAccess } from '$lib/api';
	import ProjectFiles from '$lib/components/ProjectFiles.svelte';
	import { getProjectContext } from '$lib/components/projectContext';

	/**
	 * A project's Files page (IMM-2779, IMM-3310), `?volume=<name>&path=<folder>&file=<path>`. Shown to a caller with ProjectFiles: Read
	 * (`/me` decides what to show, IMM-2760; the API still decides) and needs nothing else: no session is read to show it.
	 */
	const ctx = getProjectContext();
	const project = $derived(ctx.project);
	const mayReadFiles = $derived(projectAccess(ctx.me).canReadFiles(project.id, project.organization_id));
</script>

{#if mayReadFiles}
	<ProjectFiles
		projectID={project.id}
		slug={project.slug}
		organization={project.organization_slug}
		path={page.url.searchParams.get('path') ?? ''}
		file={page.url.searchParams.get('file') ?? ''}
		volume={page.url.searchParams.get('volume') ?? ''}
	/>
{:else}
	<p role="alert">You do not have permission to view the files of this project.</p>
{/if}

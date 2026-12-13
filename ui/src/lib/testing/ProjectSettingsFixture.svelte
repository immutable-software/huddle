<script lang="ts">
	import type { Me, Project } from '$lib/api';
	import ProjectSettingsHost from '$lib/components/ProjectSettingsHost.svelte';
	import { setProjectContext } from '$lib/components/projectContext';

	// A settings page of a project (IMM-3310) with the project layout's context around it, as the layout gives it.
	let { project, me, page, reload }: { project: Project; me: Me | null; page: string; reload: () => Promise<void> } = $props();

	setProjectContext({
		get project() {
			return project;
		},
		get me() {
			return me;
		},
		reload: () => reload()
	});
</script>

<ProjectSettingsHost {page} />

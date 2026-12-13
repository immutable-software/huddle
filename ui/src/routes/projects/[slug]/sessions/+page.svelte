<script lang="ts">
	import ProjectSessions from '$lib/components/ProjectSessions.svelte';
	import { getProjectContext } from '$lib/components/projectContext';

	/** A project's Sessions page (IMM-2553, IMM-3310): every session of the project, active and closed. */
	const ctx = getProjectContext();
</script>

<ProjectSessions project={ctx.project} />

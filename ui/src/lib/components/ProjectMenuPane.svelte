<script lang="ts">
	import type { Me, Project } from '$lib/api';
	import LeftPane from './LeftPane.svelte';
	import SectionMenu from './SectionMenu.svelte';
	import { projectSectionItems } from './projectMenu';
	import { organizationHref, type ProjectSectionKey } from '$lib/routing';

	/**
	 * A project's side menu in the left pane (IMM-3310): Back to the organization that owns it, the project's name
	 * as the heading, then its pages, the open one marked. Every project page mounts it from the project layout.
	 */
	let { project, me, current }: { project: Pick<Project, 'id' | 'organization_id' | 'slug' | 'organization_slug' | 'name'>; me: Me | null; current: ProjectSectionKey | null } = $props();

	const items = $derived(projectSectionItems(project, me, current));
</script>

<LeftPane level="section" label="Project"><SectionMenu title={project.name} label="Project sections" backHref={organizationHref({ slug: project.organization_slug })} {items} /></LeftPane>

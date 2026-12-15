<script lang="ts">
	import { onMount } from 'svelte';
	import { projectSectionHref } from '$lib/routing';
	import { getOrgContext } from '$lib/components/orgContext';
	import SettingsTable from '$lib/components/settings/SettingsTable.svelte';
	import { getOrganizationProjectLimit, projectAccess, type ProjectLimit } from '$lib/api';

	/** The Projects tab (IMM-2365): the projects of the organization the caller can see. */
	const ctx = getOrgContext();
	// Shown only where the caller may create a project here (IMM-2558). The API still decides.
	const canCreate = $derived(projectAccess(ctx.me).canCreateIn(ctx.org.id));

	// How many projects the organization has against its limit (IMM-2849). The count is the whole organization's,
	// not the list below (which is only what the caller may read). A caller who may not read it simply sees no line.
	let limit = $state<ProjectLimit | null>(null);
	const atLimit = $derived(limit !== null && limit.project_count >= limit.project_limit);

	onMount(async () => {
		try {
			limit = await getOrganizationProjectLimit(undefined, ctx.org.id);
		} catch {
			limit = null;
		}
	});
</script>

<section aria-label="Projects">
	{#if limit}
		<p class="limit" class:full={atLimit} data-testid="project-limit">
			{limit.project_count} of {limit.project_limit} projects{#if atLimit}. New projects are refused until one is deleted or the install Admin raises the limit.{/if}
		</p>
	{/if}
	{#if canCreate}
		<div><a class="button primary" href={`/projects?new=${encodeURIComponent(ctx.org.id)}`}>+ New Project</a></div>
	{/if}
	<SettingsTable label="Projects in {ctx.org.name}" items={ctx.projects} key={(p) => p.id} empty="No projects you can see in this organization.">
		{#snippet row(p)}
			<a class="name" href={projectSectionHref(p, 'general')}>{p.name}</a>
			<span class="mono">{p.slug}</span>
		{/snippet}
	</SettingsTable>
</section>

<style>
	.limit {
		margin: 0 0 var(--space-s);
		color: var(--ink-dim);
		overflow-wrap: anywhere;
	}

	.limit.full {
		color: var(--ink);
		font-weight: var(--font-semibold);
	}
</style>

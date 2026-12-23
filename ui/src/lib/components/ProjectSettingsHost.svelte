<script lang="ts">
	import { onMount } from 'svelte';
	import { goto, beforeNavigate } from '$app/navigation';
	import { page as route } from '$app/state';
	import {
		patchProject,
		listOrganizationProviders,
		listOrganizationProviderModels,
		isGlobalAdmin,
		providerAccess,
		organizationAccess,
		projectAccess,
		problemText,
		ApiError,
		type Provider,
		type CreateProjectInput,
		type PatchProjectInput
	} from '$lib/api';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import ProjectSettings from './ProjectSettings.svelte';
	import { getProjectContext } from './projectContext';
	import { parseMcpCallback } from '$lib/mcpCallback';
	import { projectMenuItems } from './projectMenu';
	import { organizationHref, projectSectionHref } from '$lib/routing';

	/**
	 * One settings page of a project (IMM-3310): what the /projects edit view did around the tabs, for one page.
	 * Loads the organization's providers for the form, saves the form, and asks before a page with an unsaved
	 * change is left. The project and the caller come from the project layout (projectContext).
	 */
	let { page }: { page: string } = $props();

	const ctx = getProjectContext();
	const project = $derived(ctx.project);
	const access = $derived(projectAccess(ctx.me));
	const providerPerms = $derived(providerAccess(ctx.me));
	/** The first page this caller can open, offered when the address names one they cannot. */
	const firstPage = $derived(projectMenuItems(project, ctx.me)[0] ?? null);
	const orgPerms = $derived(organizationAccess(ctx.me));
	// The MCP OAuth callback's result, while it is in the URL (IMM-2677); the page takes it out once shown.
	const mcpCallback = $derived(parseMcpCallback(route.url.searchParams));

	let providers: Provider[] = $state([]);
	let providersStatus = $state<'loading' | 'ready' | 'failed' | 'forbidden'>('loading');
	let busy = $state(false);
	let actionError: string | null = $state(null);
	let dirty = $state(false);
	/** Bumped after a save: the form is built again from the saved project, so it is no longer unsaved. */
	let saved = $state(0);
	let pendingLeave: string | null = $state(null);

	function describe(e: unknown): string {
		if (e instanceof ApiError) {
			if (e.status === 409) return 'A project with that name or slug already exists.';
			const text = problemText(e.problem);
			if (text !== '') return e.status === 403 ? `You do not have permission to do that: ${text}` : text;
			if (e.status === 403) return 'You do not have permission to do that.';
			return `The server refused that (${e.status}). Please try again.`;
		}
		return 'Something went wrong. Please try again.';
	}

	// Only the form pages offer providers; a failure leaves them read-only rather than blocking the form.
	onMount(async () => {
		if (page !== 'general' && page !== 'providers') return;
		const orgID = project.organization_id;
		if (!providerPerms.canRead(orgID)) {
			providersStatus = 'forbidden';
			return;
		}
		try {
			providers = await listOrganizationProviders(undefined, orgID);
			providersStatus = 'ready';
		} catch (e) {
			providersStatus = e instanceof ApiError && e.status === 403 ? 'forbidden' : 'failed';
		}
	});

	async function submit(payload: CreateProjectInput | PatchProjectInput) {
		busy = true;
		actionError = null;
		try {
			await patchProject(undefined, project.id, payload as PatchProjectInput);
		} catch (e) {
			actionError = describe(e);
			busy = false;
			return;
		}
		// The change is saved: a failed refresh is its own notice, and the form is no longer unsaved.
		dirty = false;
		try {
			await ctx.reload();
		} catch {
			actionError = 'Saved, but could not refresh the project. Reload the page to see it.';
		} finally {
			saved++;
			busy = false;
		}
	}

	function leave(href: string) {
		pendingLeave = null;
		dirty = false;
		void goto(href);
	}

	// Leaving the page with a change unsaved (a menu link, Back): stop and ask.
	// Another site, and a reload or closing the tab ('leave'), are the browser's own prompt below, not this dialog.
	beforeNavigate(({ cancel, to, type }) => {
		if (!dirty || !to || type === 'leave') return;
		if (to.url.origin !== route.url.origin) return;
		if (to.url.pathname === route.url.pathname) return;
		cancel();
		pendingLeave = to.url.href;
	});

	// A reload or closing the tab with a change unsaved.
	$effect(() => {
		if (!dirty) return;
		const warn = (e: BeforeUnloadEvent) => e.preventDefault();
		window.addEventListener('beforeunload', warn);
		return () => window.removeEventListener('beforeunload', warn);
	});
</script>

{#if actionError}
	<p class="error" role="alert">{actionError}</p>
{/if}
{#key saved}
	<ProjectSettings
		{project}
		{page}
		{providers}
		{providersStatus}
		loadModels={(id) => listOrganizationProviderModels(undefined, project.organization_id, id)}
		{busy}
		onSubmit={submit}
		onDirtyChange={(d) => (dirty = d)}
		onDefaultSaved={() => void ctx.reload()}
		canEdit={access.canEdit(project.id, project.organization_id)}
		canEditEgress={access.canEditEgress(project.id, project.organization_id)}
		isGlobalAdmin={isGlobalAdmin(ctx.me)}
		canEditImages={access.canManageImages(project.id, project.organization_id)}
		canManageMcp={access.canManageMcp(project.id, project.organization_id)}
		canManageSkills={access.canManageSkills(project.id, project.organization_id)}
		canManageProfiles={access.canManageProfiles(project.id, project.organization_id)}
		canManageIntegrations={access.canManageIntegrations(project.id, project.organization_id)}
		orgSecretsHref={orgPerms.canRename(project.organization_id) ? `${organizationHref({ slug: project.organization_slug })}/secrets` : null}
		orgEmailHref={orgPerms.canManageEmail(project.organization_id) ? `${organizationHref({ slug: project.organization_slug })}/email` : null}
		firstHref={firstPage ? projectSectionHref(project, firstPage.key) : null}
		firstLabel={firstPage?.label ?? ''}
		{mcpCallback}
		onMcpCallbackHandled={() => void goto(projectSectionHref(project, 'mcp'), { replaceState: true })}
	/>
{/key}

{#if pendingLeave}
	<ConfirmDialog
		title="Discard unsaved changes?"
		cancelLabel="Keep editing"
		confirmLabel="Discard changes"
		busyLabel="Discarding…"
		oncancel={() => (pendingLeave = null)}
		onconfirm={() => leave(pendingLeave ?? '/projects')}
	>
		<p>This project has changes that are not saved. Leaving now loses them.</p>
	</ConfirmDialog>
{/if}

<style>
	.error {
		color: var(--red);
	}
</style>

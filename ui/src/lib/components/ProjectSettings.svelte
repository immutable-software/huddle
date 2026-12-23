<script lang="ts">
	import type { Project, Provider, CreateProjectInput, PatchProjectInput } from '$lib/api';
	import ProjectForm from './ProjectForm.svelte';
	import ProjectDefault from './ProjectDefault.svelte';
	import ProjectImages from './ProjectImages.svelte';
	import ProjectInstructions from './ProjectInstructions.svelte';
	import PersonalMcpSwitch from './PersonalMcpSwitch.svelte';
	import ProjectPermissionRules from './ProjectPermissionRules.svelte';
	import DefaultPermissionMode from './DefaultPermissionMode.svelte';
	import ProjectNetwork from './ProjectNetwork.svelte';
	import ProjectMcpServers from './ProjectMcpServers.svelte';
	import ProjectSkills from './ProjectSkills.svelte';
	import ProjectProfiles from './ProjectProfiles.svelte';
	import ProjectIntegrations from './ProjectIntegrations.svelte';
	import type { McpCallback } from '$lib/mcpCallback';
	import ProjectSecrets from './ProjectSecrets.svelte';
	import ProjectTokens from './ProjectTokens.svelte';
	import TokenRotateAction from './TokenRotateAction.svelte';
	import { PROJECT_SETTINGS_TABS, parseTab } from './settingsTabs';

	/**
	 * One settings page of a project, the panel that was a tab of the edit page (IMM-2459, IMM-3310). The route
	 * names the page (`page`); this renders that panel only, with no tab strip.
	 *
	 * One Save for the form pages (General, Providers): they are one PATCH of
	 * name and allowed_providers, and splitting it would change what is sent.
	 * Providers also holds the Default model section (the old Default model tab).
	 * The other pages already act on their own (save a default, mint or revoke
	 * a token, delete a rule), so each keeps its own buttons.
	 *
	 * To add a page (Network, Secrets): an entry in PROJECT_SETTINGS_TABS with
	 * kind 'own', a panel block below, and a route and menu entry.
	 */
	let {
		project,
		page,
		providers = [],
		providersStatus = 'ready',
		loadModels,
		onSubmit,
		busy = false,
		onDirtyChange,
		onDefaultSaved,
		canEdit = true,
		canEditEgress = false,
		isGlobalAdmin = false,
		canEditImages = false,
		canManageMcp = false,
		canManageSkills = false,
		canManageProfiles = false,
		canManageIntegrations = false,
		orgEmailHref = null,
		orgSecretsHref = null,
		mcpCallback = null,
		onMcpCallbackHandled,
		firstHref = null,
		firstLabel = ''
	}: {
		project: Project;
		// Which settings page is showing (a key of PROJECT_SETTINGS_TABS).
		page: string | null;
		providers?: Provider[];
		providersStatus?: 'loading' | 'ready' | 'failed' | 'forbidden';
		loadModels?: (providerID: string) => Promise<string[]>;
		onSubmit: (payload: CreateProjectInput | PatchProjectInput) => void;
		busy?: boolean;
		onDirtyChange?: (dirty: boolean) => void;
		onDefaultSaved?: () => void;
		// Whether the caller may use the self-saving sections (Projects: Patch).
		canEdit?: boolean;
		// Whether the caller may change the egress allow-list (ProjectEgress: Create, Delete).
		canEditEgress?: boolean;
		// Whether the caller is the global Admin, who sees the Protected namespaces section (IMM-2915).
		isGlobalAdmin?: boolean;
		// Whether the caller may allow, remove and set the default image (ProjectImages: Create, Patch, Delete).
		canEditImages?: boolean;
		// Whether the caller may register, connect and remove MCP servers (ProjectMCPServers: Create, Patch, Delete).
		canManageMcp?: boolean;
		// Whether the caller may upload, replace and delete skills and switch inherited ones off (ProjectSkills: Create, Patch, Delete).
		canManageSkills?: boolean;
		// Whether the caller may add, edit and delete profiles and switch inherited ones off (ProjectProfiles: Create, Patch, Delete).
		canManageProfiles?: boolean;
		// Whether the caller may link and unlink integration resources (ProjectIntegrations: Create, Delete).
		canManageIntegrations?: boolean;
		// The organization's Email tab, when the caller may manage the organization (the MCP tab's Huddle Mail row links to it).
		orgEmailHref?: string | null;
		// The organization's Secrets page, for a caller who may manage it (IMM-3574).
		orgSecretsHref?: string | null;
		// What the MCP OAuth callback sent the browser back with, if anything.
		mcpCallback?: McpCallback | null;
		onMcpCallbackHandled?: () => void;
		// The first page the caller can open, linked when the address names a settings page they cannot use.
		firstHref?: string | null;
		firstLabel?: string;
	} = $props();

	const active = $derived(parseTab(page));
	// Without Projects: Patch only the member pages show (Images, read-only below a
	// Project Manager): the form pages' Save would be refused, so they are not offered.
	const shown = $derived(canEdit || PROJECT_SETTINGS_TABS.find((t) => t.key === active)?.kind === 'member' ? active : null);

	function dirtyChanged(d: boolean) {
		onDirtyChange?.(d);
	}
</script>

<div class="panels">
	{#if shown === null}
		<p role="alert">
			You do not have permission to view this page of the project.
			{#if firstHref}<a href={firstHref}>Go to {firstLabel}</a>{/if}
		</p>
	{/if}
	{#if shown === 'general' || shown === 'providers'}
		<ProjectForm
			mode="edit"
			existing={project}
			{providers}
			{providersStatus}
			{loadModels}
			{busy}
			{onSubmit}
			tab={shown}
			onDirtyChange={dirtyChanged}
		/>
	{/if}

	{#key project.id}
		{#if shown === 'providers'}
			<ProjectDefault projectID={project.id} current={project.default} onSaved={() => onDefaultSaved?.()} />
		{:else if shown === 'images'}
			<ProjectImages projectID={project.id} canEdit={canEditImages} />
		{:else if shown === 'mcp'}
			<ProjectMcpServers
				projectID={project.id}
				{project}
				canManage={canManageMcp}
				canLinkSecrets={canEdit}
				{orgEmailHref}
				callback={mcpCallback}
				onCallbackHandled={onMcpCallbackHandled}
				heading={false}
				showIntro={false}
			/>
			{#if canEdit}
				<PersonalMcpSwitch scope="project" id={project.id} />
			{/if}
		{:else if shown === 'skills'}
			<ProjectSkills projectID={project.id} canManage={canManageSkills} heading={false} />
		{:else if shown === 'profiles'}
			<ProjectProfiles projectID={project.id} canManage={canManageProfiles} heading={false} showIntro={false} />
		{:else if shown === 'integrations'}
			<ProjectIntegrations projectID={project.id} canManage={canManageIntegrations} heading={false} />
		{:else if shown === 'instructions'}
			<ProjectInstructions projectID={project.id} />
		{:else if shown === 'tokens'}
			<ProjectTokens projectID={project.id} slug={project.slug} active heading={false}>
				{#snippet rowActions(t, actions)}
					<TokenRotateAction token={t} rotate={actions.rotate} busy={actions.busy} />
				{/snippet}
			</ProjectTokens>
		{:else if shown === 'permissions'}
			<DefaultPermissionMode scope={{ tier: 'project', id: project.id }} showIntro={false} />
			<ProjectPermissionRules projectID={project.id} />
		{:else if shown === 'secrets'}
			<ProjectSecrets projectID={project.id} heading={false} {orgSecretsHref} />
		{:else if shown === 'network'}
			<ProjectNetwork projectID={project.id} canEdit={canEditEgress} {isGlobalAdmin} heading={false} />
		{/if}
	{/key}
</div>

<style>
	.panels {
		display: grid;
		gap: var(--space-m);
		min-width: 0;
		margin-top: var(--space-m);
	}
</style>

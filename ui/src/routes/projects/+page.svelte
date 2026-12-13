<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		listProjects,
		listOrganizations,
		createOrganizationProject,
		deleteProject,
		leaveProject,
		listOrganizationProviders,
		listOrganizationProviderModels,
		getMe,
		projectAccess,
		isGlobalAdmin,
		providerAccess,
		organizationAccess,
		problemText,
		ApiError,
		type Organization,
		type Project,
		type Provider,
		type CreateProjectInput,
		type PatchProjectInput,
		type ProjectAccess,
		type OrganizationAccess,
		type ProviderAccess
	} from '$lib/api';
	import ProjectForm from '$lib/components/ProjectForm.svelte';
	import ProjectsMenuPane from '$lib/components/ProjectsMenuPane.svelte';
	import { ORG_PARAM, isMultiOrg, organizationHref, projectPageHref, projectSectionHref, projectSectionOfTab, type ProjectSectionKey } from '$lib/routing';
	import OrgFilter from '$lib/components/OrgFilter.svelte';
	import { orgSelection } from '$lib/orgSelection.svelte';
	import { orgFilter, ALL_ORGANIZATIONS } from '$lib/orgFilter.svelte';

	let view: 'list' | 'add' = $state('list');
	let toDelete: Project | null = $state(null);
	// The project the caller is asked to confirm leaving (IMM-2764).
	let toLeave: Project | null = $state(null);
	// The edit page moved to /projects/<slug>/<page> (IMM-3310): an old ?edit=<project id>[&tab=<tab>] link, which
	// the MCP sign-in callback also uses, goes to the page the tab names (General without one). The add form is not
	// addressable (nothing exists yet to link to).
	const editParam = $derived(page.url.searchParams.get('edit'));
	// ?new=<organization id> opens the add form on that organization (IMM-2558:
	// the organization page's + New Project). Ignored unless the caller may create there.
	const newParam = $derived(page.url.searchParams.get('new'));

	let projects: Project[] = $state([]);
	// The organizations the caller is bound in, and whether the instance has
	// more than one (/me). With several, the list is grouped by organization
	// (and can be narrowed to one), and project links carry the organization
	// (src/lib/routing.ts).
	let organizations: Organization[] = $state([]);
	let multiOrg = $state(false);
	// The view filter (IMM-2793): the same one the New session page uses, with the same persistence (orgFilter.svelte.ts).
	// It starts at the organization the user is working in (the main menu's) and can be widened to All. It is a view
	// only: it never changes the working organization. Without a working organization (not loaded yet) every one shows.
	const scope = $derived(orgFilter.scope(orgSelection.userID, orgSelection.selectedID, orgSelection.organizations.map((o) => o.id)));
	const working = $derived(orgSelection.selected);
	const groups = $derived(
		// Grouped only once the organizations are in: without them nothing would be listed.
		(multiOrg && organizations.length > 0 ? organizations.filter((o) => scope === null || scope === ALL_ORGANIZATIONS || o.id === scope) : [null]).map((o) => ({
			org: o,
			projects: o ? projects.filter((p) => p.organization_id === o.id) : projects
		}))
	);
	// Where the caller may add a project.
	const creatable = $derived(organizations.filter((o) => access.canCreateIn(o.id)));
	let loading = $state(true);
	let listError: string | null = $state(null);
	let actionError: string | null = $state(null);
	let busy = $state(false);
	// The providers a project may choose from: its organization's (IMM-2243),
	// fetched for the form, and only for a caller with Providers: Read there
	// (anyone else would get a 403).
	let providers: Provider[] = $state([]);
	// The organization whose providers the open form offers: the chosen one when adding.
	let formOrg = $state('');
	// /me has answered (or failed), so the providers can be decided.
	let accessReady = $state(false);
	let providerPerms = $state<ProviderAccess>(providerAccess(null));
	// Whether the caller may manage an organization (its Email tab is theirs to open).
	let orgPerms = $state<OrganizationAccess>(organizationAccess(null));
	// Bumped per fetch, so an answer for an organization the form has left is dropped.
	let providersRun = 0;
	// Where that fetch stands. The form makes the providers section
	// read-only unless it is `ready`, and then never sends allowed_providers.
	let providersStatus = $state<'loading' | 'ready' | 'failed' | 'forbidden'>('loading');
	// What /me says the caller may do with projects, for hiding the buttons
	// the API would refuse. Until /me answers (or if it fails) the write
	// actions stay hidden; the API still enforces everything, so the 403
	// handling below is the real boundary.
	let access = $state<ProjectAccess>(projectAccess(null));
	// The global Admin sees the Protected namespaces section of the Network tab (IMM-2915); hiding only, the API refuses everyone else.
	let globalAdmin = $state(false);

	// The API's own explanation (the problem body's detail and field errors)
	// when it gave one; otherwise a plain sentence, never the raw operation.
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

	async function load() {
		loading = true;
		listError = null;
		try {
			[projects, organizations] = await Promise.all([
				listProjects(),
				// Without the organizations the list still works, ungrouped.
				listOrganizations().catch(() => [] as Organization[])
			]);
		} catch (e) {
			projects = [];
			listError =
				e instanceof ApiError && e.status === 403
					? 'You do not have permission to view projects.'
					: 'Could not load projects. Please try again.';
		} finally {
			loading = false;
		}
	}

	// A failure leaves the providers read-only rather than blocking the form.
	async function loadProviders(orgID: string) {
		const run = ++providersRun;
		providers = [];
		if (orgID === '' || !providerPerms.canRead(orgID)) {
			providersStatus = 'forbidden';
			return;
		}
		providersStatus = 'loading';
		try {
			const list = await listOrganizationProviders(undefined, orgID);
			if (run !== providersRun) return;
			providers = list;
			providersStatus = 'ready';
		} catch (e) {
			if (run !== providersRun) return;
			providersStatus = e instanceof ApiError && e.status === 403 ? 'forbidden' : 'failed';
		}
	}

	// Hiding only: the API is the authority (a stale /me lands on 403 below).
	// The providers are fetched only once /me says the caller may read them in
	// the form's organization.
	async function loadAccess() {
		try {
			const me = await getMe();
			access = projectAccess(me);
			globalAdmin = isGlobalAdmin(me);
			providerPerms = providerAccess(me);
			orgPerms = organizationAccess(me);
			multiOrg = isMultiOrg(me);
		} catch {
			access = projectAccess(null);
			globalAdmin = false;
			providerPerms = providerAccess(null);
			orgPerms = organizationAccess(null);
		}
		accessReady = true;
	}

	$effect(() => {
		if (view === 'list' || !accessReady) return;
		const org = formOrg;
		untrack(() => loadProviders(org));
	});

	onMount(() => {
		load();
		loadAccess();
	});

	function startAdd(organizationID?: string) {
		view = 'add';
		formOrg = organizationID ?? creatable[0]?.id ?? '';
		actionError = null;
	}

	function findProject(idOrSlug: string): Project | undefined {
		return projects.find((x) => x.id === idOrSlug || x.slug === idOrSlug);
	}

	function startEdit(p: Project) {
		goto(projectSectionHref(p, 'general'));
	}

	// An old ?edit= link: go to the page of the project it names, keeping the rest of the query (the MCP sign-in result).
	$effect(() => {
		const id = editParam;
		if (loading || !id) return;
		untrack(() => {
			const p = findProject(id);
			if (!p) return;
			const rest = new URLSearchParams(page.url.searchParams);
			const section: ProjectSectionKey = projectSectionOfTab(rest.get('tab'), 'general');
			rest.delete('edit');
			rest.delete('tab');
			rest.delete(ORG_PARAM);
			const base = projectSectionHref(p, section);
			const extra = rest.toString();
			void goto(extra ? `${base}${base.includes('?') ? '&' : '?'}${extra}` : base, { replaceState: true });
		});
	});

	// ?new= opens the add form once the organizations and the caller's access are in.
	$effect(() => {
		const id = newParam;
		if (loading || !accessReady || !id) return;
		untrack(() => {
			if (view !== 'add' && creatable.some((o) => o.id === id)) startAdd(id);
		});
	});

	function backToList() {
		leave('/projects');
	}

	function leave(href: string) {
		if (view === 'add') {
			view = 'list';
			actionError = null;
		}
		goto(href);
	}

	async function submit(payload: CreateProjectInput | PatchProjectInput) {
		busy = true;
		actionError = null;
		try {
			{
				// POST /orgs/{org}/projects needs Projects: Create only in that
				// organization, so an Organization Manager can use it too.
				const { organization, ...body } = payload as CreateProjectInput;
				// There is no organization-less create: a signed-in user with none
				// creates one first (the first-run empty state).
				if (!organization) {
					actionError = 'Create an organization first.';
					return;
				}
				await createOrganizationProject(undefined, organization, body);
			}
			await load();
			leave('/projects');
		} catch (e) {
			actionError = describe(e);
		} finally {
			busy = false;
		}
	}

	async function confirmRemove() {
		const target = toDelete;
		if (!target) return;
		busy = true;
		actionError = null;
		try {
			await deleteProject(undefined, target.id);
			toDelete = null;
			await load();
		} catch (e) {
			actionError = describe(e);
			toDelete = null;
		} finally {
			busy = false;
		}
	}

	async function confirmLeave() {
		const target = toLeave;
		if (!target) return;
		busy = true;
		actionError = null;
		try {
			await leaveProject(undefined, target.id);
			toLeave = null;
			// The binding is gone: the buttons it allowed, and the project itself
			// when it was the only way in, must go with it.
			const me = await getMe().catch(() => null);
			access = projectAccess(me);
			globalAdmin = isGlobalAdmin(me);
			await load();
		} catch (e) {
			toLeave = null;
			if (e instanceof ApiError && e.status === 404) {
				actionError = 'You no longer have a role in this project.';
				await load();
			} else {
				actionError = describe(e);
			}
		} finally {
			busy = false;
		}
	}

	/** One line about what the project may use. */
	function providerSummary(p: Project): string {
		if (p.allowed_providers === null) return 'All providers';
		if (p.allowed_providers.length === 0) return 'No providers';
		return `${p.allowed_providers.length} provider${p.allowed_providers.length === 1 ? '' : 's'}`;
	}
</script>

<ProjectsMenuPane />

<div class="stack">
	<header>
		<h1>Projects</h1>
		<p class="lede">Add, edit and remove projects, and the providers each may use.</p>
	</header>

	{#if view === 'list'}
		{#if actionError}
			<p class="error" role="alert">{actionError}</p>
		{/if}
		<div class="list-head">
			{#if access.canCreate}
				<button type="button" class="button primary" onclick={() => startAdd()} disabled={loading}>Add project</button>
			{/if}
		</div>
		{#if loading}
			<p role="status">Loading projects…</p>
		{:else if listError}
			<p class="error" role="alert">{listError}</p>
		{:else if projects.length === 0}
			<p class="empty">No projects yet. Add one to get started.</p>
		{:else}
			{#if multiOrg && organizations.length > 0}
				<div class="filter">
					{#if working}<p class="scope">Working in: <strong>{working.name}</strong></p>{/if}
					<div class="showing">
						<span class="scope">Showing:</span>
						<OrgFilter
							{organizations}
							value={scope ?? ALL_ORGANIZATIONS}
							onchange={(v) => orgFilter.choose(orgSelection.userID, orgSelection.selectedID, v)}
						/>
					</div>
				</div>
			{/if}
			{#each groups as g (g.org?.id ?? '')}
				{#if g.org}
					<h2 class="group-head"><a href={organizationHref(g.org)}>{g.org.name}</a></h2>
				{/if}
				{#if g.projects.length === 0}
					<p class="empty">No projects in this organization.</p>
				{:else}
					<ul class="projects" aria-label={g.org ? `Projects in ${g.org.name}` : 'Projects'}>
						{#each g.projects as p (p.id)}
							<li class="project">
								<div class="project-main">
									<a class="project-name" href={projectPageHref(p)}>{p.name}</a>
									<span class="project-slug">{p.slug}</span>
									<span class="project-providers">{providerSummary(p)}</span>
								</div>
								<div class="project-actions">
									{#if access.canEdit(p.id, p.organization_id)}
										<button type="button" class="button" onclick={() => startEdit(p)}>Edit</button>
									{:else if access.canManageImages(p.id, p.organization_id)}
										<!-- A Project Manager edits no project field but chooses its images (IMM-2484). -->
										<button type="button" class="button" onclick={() => goto(projectSectionHref(p, 'images'))} aria-label={`Images of ${p.name}`}>Images</button>
									{/if}
									{#if access.canLeave(p.id)}
										<button type="button" class="button" aria-label={`Leave ${p.name}`} onclick={() => (toLeave = p)}>Leave project</button>
									{/if}
									{#if access.canDelete(p.id, p.organization_id)}
										<button type="button" class="button danger" onclick={() => (toDelete = p)}>Delete</button>
									{/if}
								</div>
							</li>
						{/each}
					</ul>
				{/if}
			{/each}
		{/if}
	{:else}
		<h2>Add a project</h2>
		{#if actionError}
			<p class="error" role="alert">{actionError}</p>
		{/if}
		{#if view === 'add'}
			<ProjectForm
				mode="add"
				providers={providers}
				providersStatus={providersStatus}
				loadModels={(id) => listOrganizationProviderModels(undefined, formOrg, id)}
				onOrganizationChange={(id) => (formOrg = id)}
				busy={busy}
				organizations={creatable}
				preselectedOrganization={formOrg}
				onSubmit={submit}
			/>
		{/if}
		<button type="button" class="button" onclick={backToList} disabled={busy}>Back to projects</button>
	{/if}

	{#if toLeave}
		<ConfirmDialog
			title="Leave “{toLeave.name}”?"
			confirmLabel="Leave"
			busyLabel="Leaving…"
			{busy}
			oncancel={() => (toLeave = null)}
			onconfirm={confirmLeave}
		>
			<p>You lose your role in this project. Its sessions, including yours, stay, and someone with the right to can add you again.</p>
		</ConfirmDialog>
	{/if}

	{#if toDelete}
		<ConfirmDialog
			title="Remove “{toDelete.name}”?"
			confirmLabel="Remove"
			busyLabel="Removing…"
			{busy}
			oncancel={() => (toDelete = null)}
			onconfirm={confirmRemove}
		>
			<p>Its role bindings are deleted and it cannot be recovered. Its providers are not touched.</p>
		</ConfirmDialog>
	{/if}
</div>

<style>
	.stack {
		display: grid;
		gap: var(--space-xl);
	}

	.list-head {
		display: flex;
		justify-content: flex-end;
	}

	.lede {
		margin: var(--space-xs) 0 0;
		color: var(--ink-dim);
	}

	.empty {
		color: var(--ink-dim);
	}

	.error {
		color: var(--red);
	}

	.filter {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs);
	}

	.group-head {
		margin: var(--space-m) 0 0;
		font-size: 1.1rem;
	}

	.projects {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--space-xs);
		max-width: 44rem;
	}

	.project {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-m);
		padding: var(--space-s) var(--space-m);
		border: var(--edge-width) solid var(--border);
		box-shadow: var(--shadow-card);
		border-radius: var(--radius-m);
		background: var(--surface);
	}

	/* Name, then slug, then meta. Flex rather than a grid of columns: an item
	   that does not fit on the line takes a line of its own at full width, so
	   a long slug wraps at its hyphens instead of becoming a narrow column. */
	.project-main {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0 var(--space-s);
		min-width: 0;
		flex: 1 1 12rem;
	}

	.project-main > * {
		min-width: 0;
		max-width: 100%;
	}

	a.project-name {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
	}

	.project-name,
	.group-head,
	h2 {
		font-weight: var(--font-semibold);
		overflow-wrap: anywhere;
	}

	.project-slug {
		color: var(--ink-dim);
		font-family: var(--font-mono);
		overflow-wrap: anywhere;
	}

	.stack,
	.stack > *,
	.project,
	.filter {
		min-width: 0;
	}

	.filter {
		display: grid;
		gap: 0.25rem;
	}

	.scope {
		margin: 0;
	}

	.showing {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		min-width: 0;
	}

	.project-providers {
		flex-basis: 100%;
		font-size: var(--text-s);
		color: var(--ink-dim);
	}

	.project-actions {
		display: inline-flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
	}

	/* Below about 520px the actions go under the text rather than beside it,
	   so the text has the card's full width. */
	@media (max-width: 520px) {
		.project {
			flex-direction: column;
			align-items: stretch;
		}

		.project-main {
			flex: 0 0 auto;
		}
	}
</style>
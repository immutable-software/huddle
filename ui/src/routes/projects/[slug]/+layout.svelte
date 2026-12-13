<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { ApiError, SIGN_IN_PATH, getMe, getProject, listProjects, projectAccess, type Me, type Project } from '$lib/api';
	import BarTitle from '$lib/components/BarTitle.svelte';
	import { narrow } from '$lib/narrow.svelte';
	import Breadcrumb from '$lib/components/Breadcrumb.svelte';
	import ProjectMenuPane from '$lib/components/ProjectMenuPane.svelte';
	import { setProjectContext } from '$lib/components/projectContext';
	import { orgSelection } from '$lib/orgSelection.svelte';
	import { rememberSignInReturn } from '$lib/signInReturn';
	import { ORG_PARAM, isMultiOrg, isProjectID, organizationHref, projectEditHref, resolveProjectSlug, PROJECT_SEGMENTS, type ProjectSectionKey } from '$lib/routing';

	/**
	 * A project's pages (IMM-2779, IMM-3310): `/projects/<slug>/<page>`, each its own route under this layout, with the
	 * project's side menu (ProjectMenuPane). The slug is resolved in the selected organization; a slug only one other
	 * organization has switches to it. An old `/projects/<id>/...` link redirects to the slug. The layout loads the
	 * project and the caller once and hands them to the page through context; the page below decides what it may show.
	 */
	let { children }: { children: Snippet } = $props();
	const slug = $derived(page.params.slug ?? '');
	/** On a phone the project's name sits in the shell's bar (IMM-3066) and the page's h1 stays for screen readers only. */
	const phone = $derived(narrow.current);
	let project: Project | null = $state(null);
	let me: Me | null = $state(null);
	/** The page open, from the path: the segment after the slug. */
	const current = $derived.by((): ProjectSectionKey | null => {
		const seg = page.url.pathname.split('/').filter(Boolean)[2] ?? '';
		return (Object.keys(PROJECT_SEGMENTS) as ProjectSectionKey[]).find((k) => PROJECT_SEGMENTS[k] === seg) ?? null;
	});

	let loading = $state(true);
	let error: string | null = $state(null);
	/** A signed-out visitor (a shared link opened before signing in) comes back to this address after sign-in. */
	function signIn() {
		rememberSignInReturn(page.url.pathname + page.url.search);
	}

	const notFound = 'No such project, or you cannot see it.';
	/** The link whose `org` has been applied: a later change of the menu's organization is the person's, and wins over the link's. */
	let applied = '';
	/** The newest load's number: a load that finds it changed was overtaken (another slug or organization) and drops its result. */
	/** Set while the layout hands over to another address: the project on screen is not shown under it. */
	let leaving = $state(false);
	let seq = 0;
	/** What the newest load was started for, so the effect starts another only when the slug, link or organization differs. */
	let startedKey = '';
	const keyOf = (ref: string) => `${ref}|${orgSelection.selectedID ?? ''}|${page.url.search}`;

	async function load(ref: string) {
		const mine = ++seq;
		startedKey = keyOf(ref);
		// A project was on screen: this load follows the person's change of organization, not a link (IMM-2796).
		const hadProject = project !== null;
		loading = true;
		leaving = false;
		error = null;
		// The same project stays mounted through a reload (an unsaved edit in it must survive an organization switch);
		// another project's page is not left on screen under this address.
		if (project && project.slug !== ref) project = null;
		try {
			// A generated link names the project's organization (slugs repeat across organizations): select it when it is
			// one of the caller's. A link without it resolves in the selected organization.
			const linked = page.url.searchParams.get(ORG_PARAM);
			const key = `${ref}${page.url.search}`;
			if (linked && applied !== key) orgSelection.selectBySlug(linked);
			applied = key;
			// Selecting the link's organization changes the key this load answers for; it is not a new request.
			startedKey = keyOf(ref);
			const [all, who] = await Promise.all([listProjects(), getMe().catch(() => null)]);
			if (mine !== seq) return;
			const hit = resolveProjectSlug(all, ref, orgSelection.selected?.id ?? null);
			if (hit.kind === 'not-found' && isProjectID(ref)) {
				// An old link: the id works in any organization, and no project has it as a slug (a slug wins). Select the
				// project's organization, then go to the slug, keeping the tab and folder.
				const p = await getProject(undefined, ref);
				if (mine !== seq) return;
				orgSelection.selectBySlug(p.organization_slug);
				const rest = page.url.search.replace(/([?&])org=[^&]*&?/, '$1').replace(/[?&]$/, '');
				const org = `${ORG_PARAM}=${encodeURIComponent(p.organization_slug)}`;
				const restPath = page.url.pathname.split('/').filter(Boolean).slice(2).join('/');
				leaving = true;
				await goto(`/projects/${encodeURIComponent(p.slug)}${restPath ? `/${restPath}` : ''}${rest === '' ? '?' : rest + '&'}${org}`, { replaceState: true });
				return;
			}
			if (hit.kind === 'not-found') {
				project = null;
				error = notFound;
				return;
			}
			// The person switched organization while a project was on screen and the chosen one has no such slug: their choice
			// stands and they land on the project list. Switching back to the project's organization would be a ping-pong.
			if (hadProject && hit.kind === 'switch') {
				leaving = true;
				await goto('/projects', { replaceState: true });
				return;
			}
			// A project of another organization: the menu's organization becomes its (IMM-2599 does the same for a session).
			if (hit.kind === 'switch' || orgSelection.selected === null) orgSelection.selectBySlug(hit.project.organization_slug);
			startedKey = keyOf(ref);
			me = who;
			project = hit.project;
		} catch (e) {
			if (mine !== seq) return;
			project = null;
			error =
				e instanceof ApiError && (e.status === 404 || e.status === 403)
					? e.status === 403
						? 'You do not have permission to view this project.'
						: notFound
					: 'Could not load the project. Please try again.';
		} finally {
			if (mine === seq) loading = false;
		}
	}

	/** A page changed the project (a saved name or default): read it again, without the loading state. */
	async function reload() {
		const id = project?.id;
		if (!id) return;
		const fresh = (await listProjects()).find((p) => p.id === id);
		if (fresh) project = fresh;
	}

	// Only read while a page is on screen, which is only when the project is loaded.
	setProjectContext({
		get project() {
			return project as Project;
		},
		get me() {
			return me;
		},
		reload
	});

	// Load once the organizations are known (the selected one decides which project a slug names), again for another
	// slug or link, and again when the menu's organization changes.
	$effect(() => {
		const ref = slug;
		page.url.search;
		const selected = orgSelection.selectedID;
		if (!orgSelection.loaded && !orgSelection.failed) return;
		// A project already on screen from the selected organization stays as it is, and so does a load already running
		// for this slug, link and organization. A load for anything else overtakes the running one.
		untrack(() => {
			if (project?.organization_id === selected && project.slug === ref) return;
			if (startedKey === keyOf(ref)) return;
			void load(ref);
		});
	});
</script>

<div class="stack">
	{#if orgSelection.noUser === 'signed-out'}
		<!-- IMM-3078: the shell found nobody signed in, so the load would wait for organizations that never come. -->
		<p role="status">You are not signed in.</p>
		<!-- A full page load: sign-in is a server redirect, not an app route. The link is remembered so the home page sends the visitor back to it. -->
		<a class="button" href={SIGN_IN_PATH} data-sveltekit-reload onclick={signIn}>Sign in with Google</a>
	{:else if orgSelection.noUser === 'me-failed'}
		<p class="error" role="alert">Could not reach Huddle. Try again.</p>
		<button class="button" type="button" onclick={() => location.reload()}>Retry</button>
	{:else if leaving || (loading && !project)}
		<p role="status">Loading the project…</p>
	{:else if error}
		<p class="error" role="alert">{error}</p>
		<Breadcrumb items={[{ label: 'Projects', href: '/projects' }, { label: 'Project' }]} />
	{:else if project}
		<ProjectMenuPane {project} {me} {current} />
		<!-- IMM-2797: the one breadcrumb: the organization when there are several, the projects list, this project. -->
		<Breadcrumb
			items={[
				...(isMultiOrg(me) ? [{ label: orgSelection.organizations.find((o) => o.slug === project?.organization_slug)?.name ?? project.organization_slug, href: organizationHref({ slug: project.organization_slug }) }] : []),
				{ label: 'Projects', href: '/projects' },
				{ label: project.name }
			]} />
		{#if phone}
			<BarTitle>
				<div class="bar-row">
					<span class="bar-name" data-testid="bar-name">{project?.name ?? ''}</span>
					<!-- IMM-3067: the edit button sits beside the name in the bar on a phone, and is not in the page then. -->
					{#if project && projectAccess(me).canEdit(project.id, project.organization_id)}
						<a class="bar-edit" href={projectEditHref(project)} aria-label="Edit project" title="Edit project">
							<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z" /></svg>
						</a>
					{/if}
				</div>
			</BarTitle>
		{/if}
		<header>
			<h1 class:visually-hidden={phone}>{project.name}</h1>
			<p class="lede">
				<!-- IMM-2703: for a caller who may edit the project; the API still decides. -->
				{#if !phone && projectAccess(me).canEdit(project.id, project.organization_id)}
					<a class="edit-link" href={projectEditHref(project)}>Edit project</a>
				{/if}
			</p>
		</header>
		{#key project.id}
			{@render children()}
		{/key}
	{/if}
</div>

<style>
	.stack {
		display: grid;
		gap: var(--space-l);
		min-width: 0;
	}
	.error,
	.lede {
		color: var(--ink-dim);
	}
	.error {
		color: var(--red);
	}
	.lede {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs) var(--space-m);
	}
	.lede a {
		display: inline-flex;
		align-items: center;
		min-height: var(--touch, 44px);
	}
	h1 {
		overflow-wrap: anywhere;
	}
	.bar-row {
		display: flex;
		align-items: center;
		min-width: 0;
	}
	.bar-edit {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--touch, 44px);
		min-height: var(--touch, 44px);
		color: var(--ink-dim);
	}
	.bar-name {
		flex: 1 1 0;
		min-width: 0;
		display: block;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		font-weight: var(--font-semibold);
	}
</style>

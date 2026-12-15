<script lang="ts">
	import {
		integrationErrorText,
		linkLinearProjects,
		listLinearProjects,
		listLinearTeams,
		unlinkIntegrationResource,
		type LinearBulkLinkResult,
		type LinearOrgProject,
		type LinearTeam
	} from '$lib/api/integrations';
	import { onMount } from 'svelte';

	/**
	 * The organization's projects and their Linear team links (IMM-3383, epic IMM-3381): one picker per project the caller can
	 * link (pre-selected with the suggested team while the project has no link), saved together with one PUT, plus a
	 * "Link all projects to team" shortcut. Links are only added here; a link is removed through the project's own link route.
	 * A project the caller cannot link shows its links read-only.
	 */
	let { orgID, busy = false }: { orgID: string; busy?: boolean } = $props();

	let loading = $state(true);
	let error: string | null = $state(null);
	let teams = $state<LinearTeam[]>([]);
	let truncated = $state(false);
	let projects = $state<LinearOrgProject[]>([]);
	/** project id -> chosen team id ('' for none) */
	let picks = $state<Record<string, string>>({});
	let allTeam = $state('');
	let saving = $state(false);
	let actionError: string | null = $state(null);
	let results = $state<LinearBulkLinkResult[] | null>(null);

	const linkable = $derived(projects.filter((p) => p.can_link));
	const changed = $derived(linkable.filter((p) => picks[p.project_id]));
	const nameOf = (id: string) => projects.find((p) => p.project_id === id)?.name ?? id;
	const teamLabel = (id: string) => {
		const t = teams.find((x) => x.id === id);
		return t ? `${t.key} ${t.name}` : id;
	};

	function suggestions(list: LinearOrgProject[]): Record<string, string> {
		const out: Record<string, string> = {};
		for (const p of list) if (p.can_link && (p.links ?? []).length === 0 && p.suggested_team) out[p.project_id] = p.suggested_team.team_id;
		return out;
	}

	async function load() {
		loading = true;
		error = null;
		try {
			const [t, p] = await Promise.all([listLinearTeams(undefined, orgID), listLinearProjects(undefined, orgID)]);
			teams = t.teams;
			truncated = t.truncated;
			projects = p;
			picks = suggestions(p);
		} catch (e) {
			error = integrationErrorText(e, 'see');
		} finally {
			loading = false;
		}
	}

	onMount(load);

	function linkAll() {
		if (!allTeam) return;
		const next = { ...picks };
		for (const p of linkable) if ((p.links ?? []).length === 0) next[p.project_id] = allTeam;
		picks = next;
		results = null;
	}

	async function save() {
		saving = true;
		actionError = null;
		results = null;
		try {
			const body: Record<string, string[]> = {};
			for (const p of changed) body[p.project_id] = [picks[p.project_id]];
			results = await linkLinearProjects(undefined, orgID, body);
			// Reload only the projects: the links are now what the server holds, and a suggestion no longer repeats a linked team.
			projects = await listLinearProjects(undefined, orgID);
			picks = suggestions(projects);
		} catch (e) {
			actionError = integrationErrorText(e);
		} finally {
			saving = false;
		}
	}

	async function unlink(p: LinearOrgProject, linkID: string) {
		saving = true;
		actionError = null;
		try {
			await unlinkIntegrationResource(undefined, p.project_id, linkID);
			projects = projects.map((x) => (x.project_id === p.project_id ? { ...x, links: (x.links ?? []).filter((l) => l.link_id !== linkID) } : x));
		} catch (e) {
			actionError = integrationErrorText(e, 'remove');
		} finally {
			saving = false;
		}
	}

	const statusText = (r: LinearBulkLinkResult) =>
		r.status === 'linked' ? 'Linked' : r.status === 'unchanged' ? 'Already linked' : r.status === 'refused' ? `Refused: ${r.error ?? 'not allowed'}` : `Failed: ${r.error ?? 'try again'}`;
</script>

<div class="plinks" role="group" aria-label="Linear team links">
	<h3 class="title">Projects</h3>
	{#if loading}
		<p class="meta" role="status">Loading projects…</p>
	{:else if error}
		<p class="error" role="alert">{error}</p>
		<p class="meta">If the connection was refused, use Reconnect above.</p>
	{:else if projects.length === 0}
		<p class="meta" data-testid="no-projects">This organization has no projects yet. Create one, then link it to a Linear team here.</p>
	{:else if teams.length === 0}
		<p class="meta" data-testid="no-teams">The connected Linear workspace has no teams to link.</p>
	{:else}
		<p class="meta">
			Link each project to the Linear team whose issues it works on. Links are only added here; remove one with its remove control.
			{#if truncated}The team list was cut short, so a team may be missing.{/if}
		</p>
		<div class="all">
			<select aria-label="Team for all projects" onchange={(e) => (allTeam = e.currentTarget.value)}>
				<option value="" selected={allTeam === ''}>Choose a team</option>
				{#each teams as t (t.id)}<option value={t.id} selected={allTeam === t.id}>{t.key} {t.name}</option>{/each}
			</select>
			<button type="button" class="button" disabled={busy || saving || !allTeam} onclick={linkAll}>
				<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M10 14l-2 2a3 3 0 01-4-4l3-3a3 3 0 014 0M14 10l2-2a3 3 0 014 4l-3 3a3 3 0 01-4 0" fill="none" stroke="currentColor" stroke-width="2" /></svg>
				<span>Link all projects to {allTeam ? teamLabel(allTeam) : 'team'}</span>
			</button>
		</div>
		<ul class="plist" aria-label="Projects">
			{#each projects as p (p.project_id)}
				<li class="prow" data-project={p.project_id}>
					<strong class="pname">{p.name}</strong>
					<ul class="links" aria-label="{p.name} links">
						{#each p.links ?? [] as l (l.link_id)}
							<li class="link">
								<span class="chip" data-testid="link-chip">{l.label || l.key}</span>
								{#if p.can_link}
									<button type="button" class="button danger" disabled={busy || saving} onclick={() => unlink(p, l.link_id)}>
										<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" fill="none" stroke="currentColor" stroke-width="2" /></svg>
										<span class="sr-only">Remove {l.label || l.key} from {p.name}</span>
									</button>
								{/if}
							</li>
						{/each}
					</ul>
					{#if p.can_link}
						<select aria-label="Team for {p.name}" onchange={(e) => ((picks[p.project_id] = e.currentTarget.value), (results = null))}>
							<option value="" selected={!picks[p.project_id]}>{(p.links ?? []).length > 0 ? 'Add a team' : 'No team'}</option>
							{#each teams.filter((t) => !(p.links ?? []).some((l) => l.team_id === t.id)) as t (t.id)}
								<option value={t.id} selected={picks[p.project_id] === t.id}>{t.key} {t.name}{p.suggested_team?.team_id === t.id ? ' (suggested)' : ''}</option>
							{/each}
						</select>
					{:else}
						<span class="meta" data-testid="read-only">Read-only: you cannot manage integrations in this project.</span>
					{/if}
				</li>
			{/each}
		</ul>
		{#if actionError}<p class="error" role="alert">{actionError}</p>{/if}
		{#if results}
			<ul class="results" aria-label="Save results">
				{#each results as r (r.project_id)}
					<li class:error={r.status === 'refused' || r.status === 'failed'}>{nameOf(r.project_id)}: {statusText(r)}</li>
				{/each}
			</ul>
		{/if}
		<div class="actions">
			<button type="button" class="button primary" disabled={busy || saving || changed.length === 0} onclick={save}>
				<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M5 12l5 5 9-10" fill="none" stroke="currentColor" stroke-width="2" /></svg>
				<span>{saving ? 'Saving…' : 'Save team links'}</span>
			</button>
		</div>
	{/if}
</div>

<style>
	.plinks,
	.all,
	.actions,
	.links,
	.link {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs, 0.25rem);
	}
	.plinks {
		display: grid;
		justify-items: start;
	}
	.title {
		margin: 0;
		font-size: inherit;
	}
	.plist,
	.results,
	.links {
		list-style: none;
		margin: 0;
		padding: 0;
	}
	.plist,
	.results {
		display: grid;
		gap: var(--space-xs, 0.25rem);
		width: 100%;
	}
	.prow {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}
	.pname {
		overflow-wrap: anywhere;
	}
	.chip {
		display: inline-flex;
		padding: 0.1rem 0.5rem;
		border: 1px solid currentColor;
		border-radius: 999px;
		white-space: nowrap;
	}
	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: 0.85rem;
	}
	.error {
		margin: 0;
		color: var(--tone-red);
	}
	select {
		min-height: var(--control-h);
	}
	.plinks :global(.button) {
		min-height: var(--control-h);
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
	}
</style>

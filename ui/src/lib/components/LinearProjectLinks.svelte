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
	import SettingsTable from '$lib/components/settings/SettingsTable.svelte';
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';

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
	let saveError: string | null = $state(null);
	let unlinkError: string | null = $state(null);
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
		saveError = null;
		unlinkError = null;
		results = null;
		try {
			const body: Record<string, string[]> = {};
			for (const p of changed) body[p.project_id] = [picks[p.project_id]];
			results = await linkLinearProjects(undefined, orgID, body);
			// Reload only the projects: the links are now what the server holds, and a suggestion no longer repeats a linked team.
			projects = await listLinearProjects(undefined, orgID);
			picks = suggestions(projects);
		} catch (e) {
			saveError = integrationErrorText(e);
		} finally {
			saving = false;
		}
	}

	async function unlink(p: LinearOrgProject, linkID: string) {
		saving = true;
		unlinkError = null;
		try {
			await unlinkIntegrationResource(undefined, p.project_id, linkID);
			projects = projects.map((x) => (x.project_id === p.project_id ? { ...x, links: (x.links ?? []).filter((l) => l.link_id !== linkID) } : x));
		} catch (e) {
			unlinkError = integrationErrorText(e, 'remove');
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
			<SettingsAction glyph="add" label="Link all projects to {allTeam ? teamLabel(allTeam) : 'team'}" disabled={busy || saving || !allTeam} onclick={linkAll} />
		</div>
		<SettingsForm
			label="Team links"
			onsubmit={save}
			busy={saving}
			busyLabel="Saving…"
			submitLabel="Save team links"
			submitDisabled={busy || changed.length === 0}
			error={saveError}
		>
			<SettingsTable label="Projects" items={projects} key={(p) => p.project_id} actionError={unlinkError} empty="No projects.">
				{#snippet row(p)}
					<strong class="name" data-project={p.project_id}>{p.name}</strong>
					<ul class="links" aria-label="{p.name} links">
						{#each p.links ?? [] as l (l.link_id)}
							<li class="link">
								<span class="chip" data-testid="link-chip">{l.label || l.key}</span>
								{#if p.can_link}
									<SettingsAction glyph="remove" label="Remove" variant="danger" ariaLabel="Remove {l.label || l.key} from {p.name}" disabled={busy || saving} onclick={() => unlink(p, l.link_id)} />
								{/if}
							</li>
						{/each}
					</ul>
				{/snippet}
				{#snippet actions(p)}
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
				{/snippet}
			</SettingsTable>
		</SettingsForm>
		{#if results}
			<ul class="results" aria-label="Save results">
				{#each results as r (r.project_id)}
					<li class:error={r.status === 'refused' || r.status === 'failed'}>{nameOf(r.project_id)}: {statusText(r)}</li>
				{/each}
			</ul>
		{/if}
	{/if}
</div>

<style>
	.plinks {
		display: grid;
		gap: var(--space-xs);
		justify-items: start;
		min-width: 0;
	}
	.all,
	.links,
	.link {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs);
	}
	.title {
		margin: 0;
		font-size: inherit;
	}
	.results,
	.links {
		list-style: none;
		margin: 0;
		padding: 0;
	}
	.results {
		display: grid;
		gap: var(--space-xs);
		width: 100%;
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
		font-size: var(--text-s);
	}
	.error {
		margin: 0;
		color: var(--red);
	}
	select {
		min-height: var(--control-h);
	}
	.plinks :global(.settings-form) {
		max-width: none;
		width: 100%;
	}
</style>

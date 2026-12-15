<script lang="ts">
	import { onMount } from 'svelte';
	import {
		ApiError,
		listDirectoryOrganizationMembers,
		listDirectoryOrganizations,
		listDirectoryProjectMembers,
		listDirectoryProjects,
		listDirectorySessionParticipants,
		listDirectorySessions,
		problemText,
		type DirectoryMember,
		type DirectoryOrganization,
		type DirectoryParticipant,
		type DirectoryProject,
		type DirectorySession
	} from '$lib/api';
	import SettingsTable, { type SettingsColumn, type SortDir } from './settings/SettingsTable.svelte';
	import SettingsField from './settings/SettingsField.svelte';
	import SettingsAction from './settings/SettingsAction.svelte';
	import { organizationHref } from '$lib/routing';
	import { sessionHref } from '$lib/sessions';

	/**
	 * The Admin's Directory (IMM-2931): every organization, project and session, and the people in each, for the
	 * global Admin who holds no role in any of them. Three tabs, each a sortable table; a row expands to show its
	 * members or participants. Read-only and metadata only: a name, a count, a state, a time. Names are not unique
	 * (every personal organization is "Personal"), so rows are keyed and sorted by id as the tiebreak. Each list is
	 * paged by the server (the sort here orders the rows already loaded); every list the server answers is audited.
	 * Links go to the organization, project or session page, where the Admin's normal access rules apply.
	 */
	type Kind = 'organizations' | 'projects' | 'sessions';
	type Row = DirectoryOrganization | DirectoryProject | DirectorySession;
	type Person = { key: string; name: string; role: string; state: string };
	type Column = { key: string; label: string; value: (r: never) => string | number };

	const KINDS: { kind: Kind; label: string }[] = [
		{ kind: 'organizations', label: 'Organizations' },
		{ kind: 'projects', label: 'Projects' },
		{ kind: 'sessions', label: 'Sessions' }
	];
	const STATES = ['running', 'idle', 'failed', 'interrupted', 'stopped'] as const;

	const COLUMNS: Record<Kind, Column[]> = {
		organizations: [
			{ key: 'name', label: 'Name', value: (r: DirectoryOrganization) => r.name.toLowerCase() },
			{ key: 'slug', label: 'Slug', value: (r: DirectoryOrganization) => r.slug },
			{ key: 'projects', label: 'Projects', value: (r: DirectoryOrganization) => r.projectCount },
			{ key: 'members', label: 'Members', value: (r: DirectoryOrganization) => r.memberCount },
			{ key: 'created', label: 'Created', value: (r: DirectoryOrganization) => r.createdAt }
		],
		projects: [
			{ key: 'name', label: 'Name', value: (r: DirectoryProject) => r.name.toLowerCase() },
			{ key: 'organization', label: 'Organization', value: (r: DirectoryProject) => r.organizationName.toLowerCase() },
			{ key: 'members', label: 'Members', value: (r: DirectoryProject) => r.memberCount },
			{ key: 'sessions', label: 'Sessions', value: (r: DirectoryProject) => r.sessionCount },
			{ key: 'created', label: 'Created', value: (r: DirectoryProject) => r.createdAt }
		],
		sessions: [
			{ key: 'title', label: 'Title', value: (r: DirectorySession) => r.title.toLowerCase() },
			{ key: 'project', label: 'Project', value: (r: DirectorySession) => r.projectName.toLowerCase() },
			{ key: 'organization', label: 'Organization', value: (r: DirectorySession) => r.organizationName.toLowerCase() },
			{ key: 'state', label: 'State', value: (r: DirectorySession) => r.state },
			{ key: 'by', label: 'Started by', value: (r: DirectorySession) => (r.createdByName || r.createdBy).toLowerCase() },
			{ key: 'activity', label: 'Last activity', value: (r: DirectorySession) => r.lastActivityAt }
		]
	};

	let kind = $state<Kind>('organizations');
	let stateFilter = $state<'' | (typeof STATES)[number]>('');
	let rows: Record<Kind, Row[]> = $state({ organizations: [], projects: [], sessions: [] });
	let next: Record<Kind, string | null> = $state({ organizations: null, projects: null, sessions: null });
	let loaded: Record<Kind, boolean> = $state({ organizations: false, projects: false, sessions: false });
	let loadingKind: Record<Kind, boolean> = $state({ organizations: false, projects: false, sessions: false });
	const loading = $derived(loadingKind[kind]);
	let error: string | null = $state(null);
	/** Re-runs exactly the load that failed: the first page, or Load more. */
	let retry: (() => void) | null = $state(null);
	/** The newest load of each tab wins: an older one that lands later is dropped, and none is ever skipped. */
	const seq: Record<Kind, number> = { organizations: 0, projects: 0, sessions: 0 };
	let sortKey: Record<Kind, string> = $state({ organizations: 'name', projects: 'organization', sessions: 'activity' });
	let sortDir: Record<Kind, 1 | -1> = $state({ organizations: 1, projects: 1, sessions: -1 });

	type People = { items: Person[]; next: string | null; loading: boolean; error: string | null; retryMore: boolean };
	let people: Record<string, People> = $state({});
	let open: Record<string, boolean> = $state({});

	function describe(e: unknown): string {
		if (e instanceof ApiError) {
			const text = problemText(e.problem);
			if (e.status === 403) return text !== '' ? text : 'Only the global Admin can read the directory.';
			if (e.status === 404) return 'That no longer exists.';
			if (text !== '') return text;
			return `The server refused that (${e.status}). Please try again.`;
		}
		return 'Something went wrong. Please try again.';
	}

	async function fetchPage(k: Kind, cursor?: string): Promise<{ rows: Row[]; nextCursor: string | null }> {
		if (k === 'organizations') return listDirectoryOrganizations(undefined, cursor);
		if (k === 'projects') return listDirectoryProjects(undefined, cursor);
		return listDirectorySessions(undefined, cursor, stateFilter === '' ? {} : { state: stateFilter });
	}

	/** Load the first page of a tab, or the next one (appended). Only the newest load of a tab lands. */
	async function load(k: Kind, more = false) {
		const id = ++seq[k];
		loadingKind[k] = true;
		if (k === kind) {
			error = null;
			retry = null;
		}
		try {
			const page = await fetchPage(k, more ? (next[k] ?? undefined) : undefined);
			if (id !== seq[k]) return;
			rows[k] = more ? [...rows[k], ...page.rows] : page.rows;
			next[k] = page.nextCursor;
			loaded[k] = true;
		} catch (e) {
			if (id !== seq[k]) return;
			if (k === kind) {
				error = describe(e);
				retry = () => load(k, more);
			}
		} finally {
			if (id === seq[k]) loadingKind[k] = false;
		}
	}

	onMount(() => load('organizations'));

	function select(k: Kind) {
		kind = k;
		error = null;
		retry = null;
		if (!loaded[k]) load(k);
	}

	async function filterState(ev: Event) {
		stateFilter = (ev.currentTarget as HTMLSelectElement).value as typeof stateFilter;
		loaded.sessions = false;
		rows.sessions = [];
		next.sessions = null;
		await load('sessions');
	}

	function sortBy(key: string, dir: SortDir) {
		sortKey[kind] = key;
		sortDir[kind] = dir === 'ascending' ? 1 : -1;
	}

	// Sorted on the chosen column, then by id, so rows that tie (two "Personal" organizations) keep a stable order.
	const sorted = $derived.by(() => {
		const col = COLUMNS[kind].find((c) => c.key === sortKey[kind]) ?? COLUMNS[kind][0];
		const dir = sortDir[kind];
		return [...rows[kind]].sort((a, b) => {
			const x = col.value(a as never);
			const y = col.value(b as never);
			if (x < y) return -dir;
			if (x > y) return dir;
			return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
		});
	});

	function day(iso: string): string {
		return iso.slice(0, 10);
	}

	function ago(iso: string): string {
		return iso.slice(0, 16).replace('T', ' ');
	}

	function member(m: DirectoryMember): Person {
		return { key: `${m.user}/${m.role}`, name: m.name || m.user, role: m.role, state: '' };
	}

	function participant(p: DirectoryParticipant): Person {
		return { key: p.user, name: p.name || p.user, role: p.role, state: p.state };
	}

	async function loadPeople(k: Kind, id: string, more: boolean) {
		const key = `${k}:${id}`;
		const cur = people[key] ?? { items: [], next: null, loading: false, error: null, retryMore: false };
		if (cur.loading) return;
		people[key] = { ...cur, loading: true, error: null, retryMore: false };
		try {
			const cursor = more ? (cur.next ?? undefined) : undefined;
			let items: Person[];
			let nextCursor: string | null;
			if (k === 'organizations') {
				const p = await listDirectoryOrganizationMembers(undefined, id, cursor);
				items = p.rows.map(member);
				nextCursor = p.nextCursor;
			} else if (k === 'projects') {
				const p = await listDirectoryProjectMembers(undefined, id, cursor);
				items = p.rows.map(member);
				nextCursor = p.nextCursor;
			} else {
				const p = await listDirectorySessionParticipants(undefined, id, cursor);
				items = p.rows.map(participant);
				nextCursor = p.nextCursor;
			}
			people[key] = { items: more ? [...cur.items, ...items] : items, next: nextCursor, loading: false, error: null, retryMore: false };
		} catch (e) {
			people[key] = { ...cur, loading: false, error: describe(e), retryMore: more };
		}
	}

	function toggle(k: Kind, id: string) {
		const key = `${k}:${id}`;
		open[key] = !open[key];
		if (open[key] && !people[key]) loadPeople(k, id, false);
	}

	const what = $derived(kind === 'sessions' ? 'participants' : 'members');
	// The page sorts (with the id tiebreak), so the table only needs sortable headers: onsort hands the order back here.
	const columns = $derived<SettingsColumn<Row>[]>(
		COLUMNS[kind].map((c) => ({ key: c.key, label: c.label, compare: () => 0 }))
	);
	const dirName = $derived<SortDir>(sortDir[kind] === 1 ? 'ascending' : 'descending');
	const tableLabel = $derived(KINDS.find((k) => k.kind === kind)?.label ?? '');
	const showTable = $derived(!(loading && rows[kind].length === 0) && (loaded[kind] || !!error || rows[kind].length > 0));
	const emptyText = $derived(`There are no ${kind}${kind === 'sessions' && stateFilter !== '' ? ` in the ${stateFilter} state` : ''}.`);
	const rowName = (r: Row) => ('name' in r ? r.name : r.title || r.id);
</script>

<div class="directory">
	<p class="lede">Every organization, project and session on the instance and who is in each. Read-only: names, counts, states and times, never what was said. Each list you open is recorded in the audit.</p>

	<div class="kinds" role="tablist" aria-label="Directory sections">
		{#each KINDS as k (k.kind)}
			<button type="button" role="tab" id="dir-tab-{k.kind}" aria-selected={kind === k.kind} aria-controls="dir-panel" onclick={() => select(k.kind)}>{k.label}</button>
		{/each}
	</div>

	<div id="dir-panel" role="tabpanel" aria-labelledby="dir-tab-{kind}" class="panel">
		{#if kind === 'sessions'}
			<SettingsField id="dir-state" label="State">
				{#snippet children(describedby)}
					<select id="dir-state" value={stateFilter} onchange={filterState} aria-describedby={describedby}>
						<option value="">Any</option>
						{#each STATES as s (s)}<option value={s}>{s}</option>{/each}
					</select>
				{/snippet}
			</SettingsField>
		{/if}

		{#if loading && rows[kind].length === 0}
			<p role="status">Loading {kind}…</p>
		{/if}
		{#if showTable}
			<SettingsTable
				label={tableLabel}
				items={rows[kind].length > 0 ? sorted : []}
				key={(r) => r.id}
				{columns}
				{cell}
				actions={toggleAction}
				actionsLabel={`Show ${what}`}
				empty={emptyText}
				error={rows[kind].length === 0 ? error : null}
				actionError={rows[kind].length > 0 ? error : null}
				sortKey={sortKey[kind]}
				sortDir={dirName}
				onsort={sortBy}
				detail={peopleDetail}
				detailOpen={(r) => !!open[`${kind}:${r.id}`]}
				detailId={(r) => `people-${r.id}`}
			/>
			{#if error && retry}<div><SettingsAction glyph="resend" label="Retry" onclick={() => retry?.()} /></div>{/if}
			{#if next[kind]}
				<div><SettingsAction glyph="add" label="Load more {kind}" disabled={loading} onclick={() => load(kind, true)} /></div>
			{/if}
		{/if}
	</div>
</div>

{#snippet cell(r: Row, c: SettingsColumn<Row>)}
	{#if 'slug' in r}
		{#if c.key === 'name'}<a href={organizationHref(r)}>{r.name}</a>
		{:else if c.key === 'slug'}<span class="mono">{r.slug}</span>
		{:else if c.key === 'projects'}{r.projectCount}
		{:else if c.key === 'members'}{r.memberCount}
		{:else}{day(r.createdAt)}{/if}
	{:else if 'sessionCount' in r}
		{#if c.key === 'name'}<a href="/projects/{r.id}">{r.name}</a>
		{:else if c.key === 'organization'}<a href={organizationHref({ slug: r.organizationSlug })}>{r.organizationName}</a>
		{:else if c.key === 'members'}{r.memberCount}
		{:else if c.key === 'sessions'}{r.sessionCount}
		{:else}{day(r.createdAt)}{/if}
	{:else}
		{#if c.key === 'title'}<a href={sessionHref(r.id)}>{r.title || 'Untitled session'}</a>
		{:else if c.key === 'project'}<a href="/projects/{r.projectId}">{r.projectName}</a>
		{:else if c.key === 'organization'}<a href={organizationHref({ slug: r.organizationSlug })}>{r.organizationName}</a>
		{:else if c.key === 'state'}<span class="badge" class:bad={r.state === 'failed'}>{r.state}</span>
		{:else if c.key === 'by'}{r.createdByName || r.createdBy}
		{:else}{ago(r.lastActivityAt)}{/if}
	{/if}
{/snippet}

{#snippet toggleAction(r: Row)}
	{@const k = `${kind}:${r.id}`}
	<button type="button" class="button toggle" aria-expanded={!!open[k]} aria-controls="people-{r.id}" aria-label="{open[k] ? 'Hide' : 'Show'} {what} of {rowName(r)}" onclick={() => toggle(kind, r.id)}>
		<span aria-hidden="true">{open[k] ? '▾' : '▸'}</span>
	</button>
{/snippet}

{#snippet peopleDetail(r: Row)}
	{@const k = `${kind}:${r.id}`}
	{@const pk = people[k]}
	{#if !pk || (pk.loading && pk.items.length === 0 && !pk.error)}
		<p role="status">Loading {what}…</p>
	{:else}
		<SettingsTable
			label="{what} of {rowName(r)}"
			items={pk.items}
			key={(p) => p.key}
			empty="No {what}."
			error={pk.items.length === 0 ? pk.error : null}
			actionError={pk.items.length > 0 ? pk.error : null}
		>
			{#snippet row(p)}
				<span class="name">{p.name}</span>
				<span class="meta">{p.role}{p.state ? `, ${p.state}` : ''}</span>
			{/snippet}
		</SettingsTable>
		<div class="people-actions">
			{#if pk.error}<SettingsAction glyph="resend" label="Retry" onclick={() => loadPeople(kind, r.id, pk.retryMore)} />{/if}
			{#if pk.next}<SettingsAction glyph="add" label="Load more {what}" disabled={pk.loading} onclick={() => loadPeople(kind, r.id, true)} />{/if}
		</div>
	{/if}
{/snippet}

<style>
	.directory,
	.panel {
		display: grid;
		gap: var(--space-m);
		min-width: 0;
	}

	.lede {
		color: var(--ink-dim);
		margin: 0;
	}

	.kinds {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
		border-bottom: 1px solid var(--border);
	}

	.kinds button {
		font: inherit;
		color: inherit;
		background: none;
		border: 0;
		border-bottom: 3px solid transparent;
		padding: var(--space-xs) var(--space-m);
		min-height: var(--control-h);
		cursor: pointer;
	}

	.kinds button[aria-selected='true'] {
		border-bottom-color: var(--tone-blue);
		font-weight: var(--font-semibold);
	}

	.kinds button:focus-visible {
		outline: 2px solid var(--tone-blue);
		outline-offset: 2px;
	}

	.mono {
		font-family: var(--font-mono);
		color: var(--ink-dim);
	}

	.badge {
		font-size: var(--text-s);
		padding: 0 var(--space-xs);
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-s);
	}

	.badge.bad {
		color: var(--red);
		border-color: var(--red);
	}

	.people-actions {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
	}

	.people-actions:empty {
		display: none;
	}
</style>

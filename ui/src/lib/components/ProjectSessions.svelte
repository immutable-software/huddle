<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { canCreateSession, canStopSession, createApiClient, dismissSession, getMe, listSessionPage, listUsers, resumeSession, ApiError, type Session, type SessionStatusFilter, type Me, type Project } from '$lib/api';
	import { statusLabel } from '$lib/components/sessions/sessionState';
	import { resumeFailureText } from '$lib/sessionsController.svelte';
	import { isDismissable, openProjectSession } from '$lib/projectSessions';
	import { failureReason, lastTurnFailedSuffix, newSessionHref, sessionHref } from '$lib/sessions';
	import { dismissFailureText } from '$lib/sessionsController.svelte';

	/**
	 * A project's sessions, active and closed (IMM-2553), in one table (IMM-3331): a row per session on one line, a
	 * header with a filter per column (status, owner, title or branch text), and server-side pages by cursor. The
	 * filters and the page are in the URL, so a link to a closed session's search can be shared. Opening one goes to
	 * the Sessions page. It loads only when the tab is shown, so a reader who may not see sessions still has the
	 * Files tab.
	 */
	let { project }: { project: Project } = $props();
	const projectID = $derived(project.id);

	const PAGE_SIZE = 25;
	// The six stored statuses; the closed ones are stopped, failed and interrupted.
	const STATUSES: SessionStatusFilter[] = ['running', 'queued', 'idle', 'stopped', 'failed', 'interrupted'];

	function fromUrl() {
		const p = new URLSearchParams(typeof window === 'undefined' ? '' : window.location.search);
		return {
			statuses: (p.get('status') ?? '').split(',').filter((x): x is SessionStatusFilter => (STATUSES as string[]).includes(x)),
			owner: p.get('owner') ?? '',
			q: p.get('q') ?? '',
			cursor: p.get('cursor') ?? ''
		};
	}
	const initial = fromUrl();

	let me: Me | null = $state(null);
	let rows: Session[] = $state([]);
	let statuses: SessionStatusFilter[] = $state(initial.statuses);
	let owner = $state(initial.owner);
	let q = $state(initial.q);
	let cursor = $state(initial.cursor);
	// The cursors of the pages before this one, for Previous.
	let trail: string[] = $state([]);
	let nextCursor: string | undefined = $state();
	let owners: string[] = $state([]);
	let names: Record<string, string> = $state({});
	let loading = $state(true);
	let error: string | null = $state(null);
	let opening: string | null = $state(null);
	let openErrors: Record<string, string> = $state({});
	let seq = 0;

	function failure(e: unknown): string {
		if (e instanceof ApiError && e.status === 404) return 'No such project, or you cannot see it.';
		if (e instanceof ApiError && e.status === 403) return 'You do not have permission to view this project.';
		return 'Could not load the sessions. Please try again.';
	}

	const filtered = $derived(statuses.length > 0 || owner !== '' || q.trim() !== '');

	function syncUrl() {
		const p = new URLSearchParams();
		if (statuses.length) p.set('status', statuses.join(','));
		if (owner) p.set('owner', owner);
		if (q.trim()) p.set('q', q.trim());
		if (cursor) p.set('cursor', cursor);
		const base = typeof window === 'undefined' ? '' : window.location.pathname;
		const org = typeof window === 'undefined' ? null : new URLSearchParams(window.location.search).get('org');
		if (org) p.set('org', org);
		const all = p.toString();
		goto(`${base}${all ? `?${all}` : ''}`, { replaceState: true, keepFocus: true, noScroll: true });
	}

	async function load() {
		const mine = ++seq;
		loading = true;
		error = null;
		try {
			const page = await listSessionPage(undefined, projectID, {
				limit: PAGE_SIZE,
				...(cursor ? { cursor } : {}),
				...(statuses.length ? { statuses } : {}),
				...(owner ? { owner } : {}),
				...(q.trim() ? { q: q.trim() } : {})
			});
			if (mine !== seq) return;
			rows = page.sessions;
			nextCursor = page.next_cursor;
			const seen = new Set(owners);
			for (const r of page.sessions) if (r.created_by) seen.add(r.created_by);
			owners = [...seen];
			void resolveNames(owners);
		} catch (e) {
			if (mine === seq) error = failure(e);
		} finally {
			if (mine === seq) loading = false;
		}
	}

	// People's names for the Owner column and filter; a failed lookup leaves the ids.
	async function resolveNames(ids: string[]) {
		const want = ids.filter((id) => !id.startsWith('token:') && names[id] === undefined);
		if (want.length === 0) return;
		try {
			const users = await listUsers(undefined, want.slice(0, 200));
			names = { ...names, ...Object.fromEntries(users.map((u) => [u.subject, u.name])) };
		} catch {
			/* the ids stand in */
		}
	}
	const who = (id: string) => (names[id] ? names[id] : id);

	onMount(async () => {
		// A failed /me leaves the rows enabled: the API decides, and says 403 on the row.
		getMe()
			.then((who) => (me = who))
			.catch(() => null);
		await load();
	});

	// A changed filter starts again from the first page.
	function refilter() {
		cursor = '';
		trail = [];
		syncUrl();
		void load();
	}
	function toggleStatus(s: SessionStatusFilter) {
		statuses = statuses.includes(s) ? statuses.filter((x) => x !== s) : [...statuses, s];
		refilter();
	}
	function clearFilters() {
		statuses = [];
		owner = '';
		q = '';
		refilter();
	}
	function next() {
		if (!nextCursor) return;
		trail = [...trail, cursor];
		cursor = nextCursor;
		syncUrl();
		void load();
	}
	function previous() {
		cursor = trail[trail.length - 1] ?? '';
		trail = trail.slice(0, -1);
		syncUrl();
		void load();
	}

	async function open(c: Session) {
		opening = c.id;
		openErrors = Object.fromEntries(Object.entries(openErrors).filter(([id]) => id !== c.id));
		try {
			await openProjectSession(c, {
				// The one resume path of the Sessions page's History list (IMM-2552).
				resume: () => resumeSession(createApiClient({ organization: project.organization_slug }), projectID, c.id),
				goto: (href) => goto(href)
			});
		} catch (e) {
			// A 409 (failed, single-reply) says why on its row; the page stays.
			openErrors = { ...openErrors, [c.id]: resumeFailureText(e) };
		} finally {
			opening = null;
		}
	}

	// Dismiss (IMM-2618) moves a failed or interrupted session to Closed, stored on the server as the dashboard's is.
	// It needs what Stop needs; unknown /me leaves it offered and the API decides.
	let dismissing: string[] = $state([]);
	let dismissErrors: Record<string, string> = $state({});
	const mayDismiss = $derived.by(() => {
		const p: Project = project;
		return me === null || canStopSession(me, p.id, p.organization_id);
	});
	async function dismiss(c: Session): Promise<boolean> {
		if (dismissing.includes(c.id)) return false;
		dismissing = [...dismissing, c.id];
		dismissErrors = Object.fromEntries(Object.entries(dismissErrors).filter(([id]) => id !== c.id));
		try {
			await dismissSession(createApiClient({ organization: project.organization_slug }), projectID, c.id);
			rows = rows.map((r) => (r.id === c.id ? { ...r, dismissed: true } : r));
			return true;
		} catch (e) {
			dismissErrors = { ...dismissErrors, [c.id]: dismissFailureText(e) };
			return false;
		} finally {
			dismissing = dismissing.filter((id) => id !== c.id);
		}
	}

	// Resuming a closed session needs AgentMessages: Create, which a reader of the project may lack (IMM-2554, the
	// #300 review): those rows are disabled rather than failing with a 403 on click. Unknown (/me failed): enabled.
	const mayResume = $derived.by(() => {
		const p: Project = project;
		return me === null || canCreateSession(me, p.id, p.organization_id);
	});
	// A failed or interrupted session opens whoever may resume (it opens read-only or resumes with a message, IMM-2618);
	// only a stopped one is resumed by opening it.
	const canOpen = (c: Session) => c.status !== 'stopped' || mayResume;
	const stateText = (c: Session) => {
		if (c.status === 'failed') {
			// The server's end_reason says it outright (IMM-2619); the first error is the fallback.
			const why = c.summary?.end_reason === ('out_of_memory' as string) ? 'out of memory' : failureReason(c.summary?.errors?.[0]);
			return why ? `Failed: ${why}` : 'Failed';
		}
		if (c.starting === true) return 'Starting';
		// IMM-2867: an idle session whose last turn failed says so, in the words the Sessions list uses.
		return statusLabel(c.status) + lastTurnFailedSuffix(c);
	};

	const label = (c: Session) => (c.title.trim() !== '' ? c.title : 'Untitled session');
</script>

<div class="stack">
	{#if !error && mayResume}
		<!-- IMM-2795: starts a session here: the form opens with this project preselected. -->
		<a class="button new" href={newSessionHref(projectID)}>New session</a>
	{/if}
	{#if error}
		<p class="error" role="alert">{error}</p>
	{:else}
		<div class="scroller" data-testid="sessions-scroller">
			<table class="sessions" aria-label="Sessions" aria-busy={loading}>
				<thead>
					<tr>
						<th scope="col">Title</th>
						<th scope="col">Status</th>
						<th scope="col">Owner</th>
						<th scope="col">Participants</th>
						<th scope="col">Branch / PR</th>
						<th scope="col">Last activity</th>
						<th scope="col">Created</th>
						<th scope="col"><span class="visually-hidden">Actions</span></th>
					</tr>
					<tr class="filters">
						<td>
							<input type="search" aria-label="Filter by title or branch" placeholder="Title or branch" bind:value={q} onchange={refilter} />
						</td>
						<td>
							<details class="multi">
								<summary aria-label="Filter by status">{statuses.length ? `${statuses.length} selected` : 'Any status'}</summary>
								<div class="menu" role="group" aria-label="Status">
									{#each STATUSES as s (s)}
										<label><input type="checkbox" checked={statuses.includes(s)} onchange={() => toggleStatus(s)} /> {statusLabel(s)}</label>
									{/each}
								</div>
							</details>
						</td>
						<td>
							<select
								aria-label="Filter by owner"
								value={owner}
								onchange={(e) => {
									owner = e.currentTarget.value;
									refilter();
								}}>
								<option value="">Anyone</option>
								{#each [...new Set([...(me ? [me.id] : []), ...owners, ...(owner ? [owner] : [])])] as o (o)}
									<option value={o}>{o === me?.id ? `${who(o)} (you)` : who(o)}</option>
								{/each}
							</select>
						</td>
						<td></td>
						<td></td>
						<td></td>
						<td></td>
						<td>
							{#if filtered}<button type="button" class="link" onclick={clearFilters}>Clear</button>{/if}
						</td>
					</tr>
				</thead>
				<tbody>
					{#if loading && rows.length === 0}
						<tr><td colspan="8"><span role="status">Loading sessions…</span></td></tr>
					{:else if rows.length === 0}
						<tr>
							<td colspan="8" class="empty">{filtered ? 'No sessions match these filters.' : 'This project has no sessions yet.'}</td>
						</tr>
					{/if}
					{#each rows as c (c.id)}
						<tr data-session={c.id}>
							<td class="cell title">
								<a
									href={sessionHref(c.id)}
									title={canOpen(c) ? label(c) : `${label(c)} (you cannot resume sessions here)`}
									aria-disabled={opening !== null || !canOpen(c)}
									onclick={(e) => {
										e.preventDefault();
										if (opening === null && canOpen(c)) void open(c);
									}}>{opening === c.id ? 'Opening…' : label(c)}</a>
								{#if c.workflow_run?.step_workflow_name}<span class="dim" data-testid="row-child-workflow"> {c.workflow_run.step_workflow_name}: {c.workflow_run.step_name}</span>{/if}
							</td>
							<td class="cell" title={stateText(c)}><span class="badge" data-status={c.status}>{stateText(c)}</span></td>
							<td class="cell" title={c.created_by}>{who(c.created_by)}</td>
							<td class="cell num">{c.participant_ids?.length ?? 1}</td>
							<td class="cell" title={[c.branch, c.pull_request?.url].filter(Boolean).join(' ')}>
								{#if c.pull_request?.url}<a href={c.pull_request.url} target="_blank" rel="noreferrer">PR #{c.pull_request.number}</a>{' '}{/if}{c.branch ?? ''}
							</td>
							<td class="cell" title={new Date(c.updated_at).toLocaleString()}>{new Date(c.updated_at).toLocaleString()}</td>
							<td class="cell" title={c.created_at ? new Date(c.created_at).toLocaleString() : ''}>{c.created_at ? new Date(c.created_at).toLocaleString() : ''}</td>
							<td class="cell">
								{#if isDismissable(c.status) && c.dismissed !== true && mayDismiss}
									<button type="button" class="button dismiss" disabled={dismissing.includes(c.id)} aria-label="Dismiss {label(c)}" title="Mark as handled" onclick={() => dismiss(c)}>
										{dismissing.includes(c.id) ? 'Dismissing…' : 'Dismiss'}
									</button>
								{/if}
							</td>
						</tr>
						{#if dismissErrors[c.id] || openErrors[c.id]}
							<tr><td colspan="8" class="error"><span role="alert">{dismissErrors[c.id] ?? openErrors[c.id]}</span></td></tr>
						{/if}
					{/each}
				</tbody>
			</table>
		</div>
		<nav class="pager" aria-label="Sessions pages">
			<button type="button" class="button" onclick={previous} disabled={loading || (trail.length === 0 && cursor === '')}>Previous</button>
			<span class="dim">{rows.length} {rows.length === 1 ? 'session' : 'sessions'} on this page</span>
			<button type="button" class="button" onclick={next} disabled={loading || !nextCursor}>Next</button>
		</nav>
	{/if}
</div>

<style>
	.stack {
		display: grid;
		gap: var(--space-m);
	}
	.new {
		justify-self: start;
	}
	.error {
		color: var(--red);
	}
	.dim,
	.empty {
		color: var(--ink-dim);
	}
	/* At a phone's width the table scrolls inside this box, never the page. */
	.scroller {
		max-width: 100%;
		overflow-x: auto;
		border: var(--edge-width) solid var(--border);
		border-radius: var(--radius-m);
	}
	.sessions {
		border-collapse: collapse;
		width: 100%;
		min-width: 60rem;
		table-layout: fixed;
		font-size: var(--text-s);
	}
	th,
	td {
		text-align: left;
		padding: var(--space-xs) var(--space-s);
		border-bottom: 1px solid var(--divider);
		vertical-align: middle;
	}
	th {
		font-weight: var(--font-semibold);
		background: var(--surface);
	}
	/* One line per row (IMM-3331): every cell truncates; the full text is its title. */
	.cell {
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.title {
		font-weight: var(--font-semibold);
	}
	.num {
		text-align: right;
	}
	.filters td {
		overflow: visible;
		background: var(--surface);
	}
	.filters input[type='search'],
	.filters select {
		width: 100%;
		min-height: var(--touch);
		font: inherit;
		color: inherit;
		background: var(--surface-raised);
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-s);
	}
	.multi {
		position: relative;
	}
	.multi summary {
		cursor: pointer;
		min-height: var(--touch);
		display: flex;
		align-items: center;
	}
	.menu {
		position: absolute;
		z-index: 2;
		display: grid;
		padding: var(--space-s);
		background: var(--surface-raised);
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-s);
		box-shadow: var(--shadow-card);
	}
	.menu label {
		display: flex;
		gap: var(--space-xs);
		min-height: var(--touch);
		align-items: center;
	}
	.badge {
		padding: 0 var(--space-s);
		border: 1px solid currentColor;
		border-radius: var(--radius-s);
		color: var(--tone-gray);
	}
	.badge[data-status='running'] {
		color: var(--tone-blue);
	}
	.badge[data-status='queued'] {
		color: var(--tone-amber);
	}
	.badge[data-status='idle'] {
		color: var(--tone-green);
	}
	.badge[data-status='failed'] {
		color: var(--tone-red);
	}
	.badge[data-status='interrupted'] {
		color: var(--tone-orange);
	}
	.pager {
		display: flex;
		gap: var(--space-m);
		align-items: center;
	}
	.link {
		font: inherit;
		background: none;
		border: 0;
		color: var(--accent-text);
		cursor: pointer;
		min-height: var(--touch);
	}
	.dismiss {
		font: inherit;
		min-height: var(--touch);
		padding: var(--space-xs) var(--space-s);
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-m);
		background: transparent;
		color: inherit;
		cursor: pointer;
	}
	.dismiss[disabled] {
		opacity: 0.5;
		cursor: not-allowed;
	}
	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
	}
</style>

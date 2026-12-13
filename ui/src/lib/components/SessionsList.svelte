<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { goto } from '$app/navigation';
	import { sessionHref, sessionState, sessionStateText, type DashboardSession } from '$lib/sessions';
	import { followLink } from '$lib/menuAccordion';
	import { formatSince, sessionLabel } from '$lib/activity';
	import { PANE_OPEN } from '$lib/sessionsPaneList.svelte';
	import { userDirectory } from '$lib/userDirectory.svelte';
	import { MenuButton } from '$lib/menuButton.svelte';
	import type { SessionsController } from '$lib/sessionsController.svelte';
	import { createApiClient, deleteSession, dismissSession, renameSession, stopSession, problemText, type SessionInvitation } from '$lib/api';
	import { dropSessionDrafts } from '$lib/drafts';
	import { stoppable } from '$lib/components/sessions/sessionState';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import RowActions from '$lib/components/RowActions.svelte';
	import RowMenu from '$lib/components/RowMenu.svelte';
	import { ROW_ICONS, type RowAction } from '$lib/components/rowActions';
	import DeleteQueued from '$lib/components/DeleteQueued.svelte';
	import SharedGlyph from '$lib/components/SharedGlyph.svelte';
	import RowChips from '$lib/components/RowChips.svelte';
	import LabelsDialog from '$lib/components/LabelsDialog.svelte';
	import type { SessionLabels } from '$lib/sessionLabels.svelte';
	import SessionRow from '$lib/components/SessionRow.svelte';
	import StateIcon from '$lib/components/StateIcon.svelte';
	import { DEFAULT_ROW_FIELDS, type RowField } from '$lib/sessionViewOptions.svelte';
	import type { SessionSelection } from '$lib/sessionSelection.svelte';
	import { groupByRun, runHeading, runHref, type SessionEntry } from '$lib/workflowSessionGroups';
	import { groupByDate } from '$lib/sessionGrouping';

	/**
	 * The sessions list in the left pane (IMM-2939, from the Sessions accordion of IMM-2846): the caller's active
	 * sessions of every organization, each row a link to its session (the URL is the selection); invitations (Join,
	 * Dismiss) above them. It reads the one shared controller, which the listing stream keeps current (IMM-2831), so
	 * nothing here polls. `rows` arrive already sorted by the page, which also selects the first one. A row is two
	 * lines (IMM-2937 defaults, item 6): the name, the time since the last activity and the state, then the
	 * organization, project and model. Arrow keys, Home and End move between the rows through the shared menu helper
	 * (IMM-2808).
	 */
	let {
		controller,
		rows,
		loaded,
		error = null,
		capped = false,
		more,
		notice = '',
		canDelete,
		ondeleted,
		canStop,
		onchanged,
		invites,
		selectedID = '',
		fields = DEFAULT_ROW_FIELDS,
		groupDate = false,
		pinned,
		labels,
		canLabel,
		selection,
		reasonFor,
		empty = 'No active sessions.',
		hrefOf = sessionHref,
		onjoined
	}: {
		/** The shared controller: invitations and answering them. */
		controller: SessionsController;
		/** What to list, in order: the page sorts them (sessionSort) and selects the first. */
		rows: readonly DashboardSession[];
		/** The pane's first read has answered. */
		loaded: boolean;
		/** Why the pane's last read failed, or null. */
		error?: string | null;
		/** The open read came back full, so older open sessions may be left out. */
		capped?: boolean;
		/** More history to read: present when there is some. */
		more?: { loading: boolean; onmore: () => void };
		/** Why a filter in the address was dropped (an organization nothing is called), or ''. */
		notice?: string;
		/** Whether the caller may delete the sessions of a project (IMM-2449): offers Delete queued for it. */
		canDelete?: (projectID: string, organizationID: string) => boolean;
		/** After a Delete queued, so the page reads the list again. */
		ondeleted?: () => void;
		/** Whether the caller may stop the sessions of a project (IMM-3128): offers Stop on a running row. */
		canStop?: (projectID: string, organizationID: string) => boolean;
		/** After a row's Stop, Rename, Delete or Dismiss, so the page reads the list again. */
		onchanged?: () => void;
		/** The invitations to answer here: the same set the shell's badge counts. */
		invites: readonly SessionInvitation[];
		selectedID?: string;
		/** The details line 2 of a row shows (the view options); line 2 is left out when none is on. */
		fields?: readonly RowField[];
		/** Group the rows under TODAY, YESTERDAY, PREVIOUS 7 DAYS and OLDER by last activity (IMM-3130, the view option). */
		groupDate?: boolean;
		/** A pinned row goes to a PINNED group on top when the rows are grouped by date (IMM-3300 gives the pins). */
		pinned?: (r: DashboardSession) => boolean;
		/** The labels store (IMM-3302): the chips of each row, and the Labels... action. */
		labels?: SessionLabels;
		/** Whether the caller may label the sessions of a project: offers Labels... on a row. */
		canLabel?: (projectID: string, organizationID: string) => boolean;
		/** Select items (IMM-2943): when `selection.on`, each row has a checkbox and a click on the row ticks it instead of opening it. */
		selection?: SessionSelection;
		/** Why a row cannot be acted on (its checkbox is off), or null. */
		reasonFor?: (row: DashboardSession) => string | null;
		/** The link of a row: the session's address, with the view's parameters kept by the page. */
		hrefOf?: (id: string) => string;
		/** What an empty list says: the filters' own words when they hid every session. */
		empty?: string;
		/** A Join worked: open the session. */
		onjoined: (id: string) => void;
	} = $props();

	$effect(() => userDirectory.want(invites.map((i) => i.invited_by)));

	// The times on the rows are "5m", "2h": a coarse clock keeps them current without a poll of their own.
	let now = $state(Date.now());
	onMount(() => {
		const t = setInterval(() => (now = Date.now()), 30_000);
		return () => clearInterval(t);
	});

	const keys = new MenuButton({ itemSelector: '[data-acc-item]' });
	let list: HTMLElement | undefined = $state();
	$effect(() => {
		keys.menu = list;
	});

	async function join(i: SessionInvitation) {
		if (await controller.join(i)) onjoined(i.session_id);
	}
	async function decline(i: SessionInvitation) {
		const at = invites.findIndex((x) => x.session_id === i.session_id);
		if (!(await controller.decline(i))) return;
		await tick();
		const joins = list?.querySelectorAll<HTMLElement>('button.join') ?? [];
		(joins[Math.min(at, joins.length - 1)] ?? keys.items()[0])?.focus();
	}
	const uid = $props.id();

	/** Line 2 of a row: the chosen details, in the order organization, project, model, joined with a dot. */
	function details(r: DashboardSession): string {
		const parts: string[] = [];
		if (fields.includes('organization')) parts.push(r.organization.name);
		if (fields.includes('project')) parts.push(r.project.name);
		if (fields.includes('model')) parts.push(sessionLabel(r).model);
		return parts.join(' · ');
	}
	/** The branch chip of a row (IMM-2953), or '': off in the view options, or the session has none. */
	function branchOf(r: DashboardSession): string {
		return fields.includes('branch') ? (r.branch ?? '') : '';
	}
	/** The people in a session: the row's participant ids when it has them, else the one owner. */
	function participantsOf(r: DashboardSession): string[] {
		const ids = (r as { participant_ids?: string[] }).participant_ids;
		return ids?.length ? ids : r.created_by ? [r.created_by] : [];
	}
	const picking = $derived(!!selection?.on);
	// A workflow run's step sessions sit under one line with the run's name and status (IMM-3173).
	const entries = $derived(groupByRun(rows));
	// Grouped by date (IMM-3130): a run's last activity is its newest step's, and a run is pinned when one of its steps is.
	const rowsOf = (e: SessionEntry<DashboardSession>) => (e.kind === 'run' ? e.rows : [e.row]);
	const activityOf = (r: DashboardSession) => Date.parse(r.updated_at);
	const dated = $derived(
		groupDate
			? groupByDate(entries, {
					now,
					at: (e) => Math.max(...rowsOf(e).map(activityOf).filter((t) => !Number.isNaN(t))),
					pinned: (e) => rowsOf(e).some((r) => pinned?.(r) ?? false)
				})
			: []
	);
	// Projects with a queued session among the rows, once each, where the caller may delete (IMM-2449).
	const queuedIn = $derived.by(() => {
		const seen = new Map<string, { id: string; name: string; org: string }>();
		for (const r of rows) if (r.status === 'queued' && canDelete?.(r.project.id, r.organization.id)) seen.set(r.project.id, { id: r.project.id, name: r.project.name, org: r.organization.name });
		return [...seen.values()];
	});

	// The row's actions (IMM-3128): the hover toolbar and the context menu read the same array. Pin and Unpin (IMM-3300)
	// is one more entry here, with `toolbar: true` to show on the toolbar too.
	type Pending = { kind: 'rename' | 'stop' | 'delete'; row: DashboardSession };
	let pending = $state<Pending | null>(null);
	let draft = $state('');
	let busy = $state(false);
	let failure = $state('');
	let renameInput = $state<HTMLInputElement>();
	// The row whose Labels... picker is open (IMM-3302).
	let labelling = $state<DashboardSession | null>(null);

	function rowActions(r: DashboardSession): RowAction[] {
		const out: RowAction[] = [
			{ id: 'open', label: 'Open in new tab', icon: ROW_ICONS.open, toolbar: true, run: () => void window.open(hrefOf(r.id), '_blank', 'noopener,noreferrer') },
			{ id: 'rename', label: 'Rename', icon: ROW_ICONS.rename, toolbar: true, run: () => void ask('rename', r) }
		];
		if (stoppable(r.status, false) && canStop?.(r.project.id, r.organization.id)) out.push({ id: 'stop', label: 'Stop', icon: ROW_ICONS.stop, toolbar: true, run: () => void ask('stop', r) });
		if (canDelete?.(r.project.id, r.organization.id)) out.push({ id: 'delete', label: 'Delete', icon: ROW_ICONS.delete, danger: true, toolbar: true, run: () => void ask('delete', r) });
		if (labels && canLabel?.(r.project.id, r.organization.id)) out.push({ id: 'labels', label: 'Labels...', run: () => void (labelling = r) });
		out.push({ id: 'copy-link', label: 'Copy link', run: () => void navigator.clipboard?.writeText(new URL(hrefOf(r.id), window.location.href).href).catch(() => {}) });
		if (r.status === 'failed' || r.status === 'interrupted') out.push({ id: 'dismiss', label: 'Dismiss', run: () => void dismiss(r) });
		return out;
	}
	async function dismiss(r: DashboardSession) {
		try {
			await dismissSession(createApiClient(), r.project.id, r.id);
			onchanged?.();
		} catch {
			// Still listed; the row's own session page says why.
		}
	}
	async function ask(kind: Pending['kind'], r: DashboardSession) {
		failure = '';
		draft = r.title || '';
		pending = { kind, row: r };
		if (kind === 'rename') {
			// The dialog puts focus on Cancel as it mounts; the field is what a rename starts in.
			await tick();
			await tick();
			renameInput?.focus();
			renameInput?.select();
		}
	}
	async function confirmPending() {
		if (!pending || busy) return;
		const { kind, row } = pending;
		const title = draft.trim();
		if (kind === 'rename' && (title === '' || [...title].length > 200 || /\p{Cc}/u.test(title))) {
			failure = 'A title is 1 to 200 characters, on one line.';
			return;
		}
		busy = true;
		try {
			if (kind === 'rename') await renameSession(createApiClient(), row.project.id, row.id, title);
			else if (kind === 'stop') await stopSession(createApiClient(), row.project.id, row.id);
			else {
				await deleteSession(createApiClient(), row.project.id, row.id);
				dropSessionDrafts(row.id);
			}
			pending = null;
			onchanged?.();
		} catch (e) {
			failure = (e as { problem?: unknown })?.problem ? problemText((e as { problem: never }).problem) || 'It did not work; try again.' : 'Could not reach the server.';
		} finally {
			busy = false;
		}
	}
	function restoreRowFocus() {
		return pending ? list?.querySelector<HTMLElement>(`li[data-id="${pending.row.id}"] [data-acc-item]`) : null;
	}
	function onRowClick(e: MouseEvent, r: DashboardSession) {
		if (picking) {
			// A row ticks in select mode; it never navigates, and a row the caller cannot act on stays off.
			e.preventDefault();
			if (!reasonFor?.(r)) selection!.pick(r.id, !selection!.picked[r.id]);
			return;
		}
		followLink(e, goto, hrefOf(r.id));
	}
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div class="acc" bind:this={list} onkeydown={keys.onMenuKey} role="presentation">
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	{#if notice}<p class="dim" role="status" data-testid="sessions-notice">{notice}</p>{/if}
	{#if invites.length > 0}
		<h3 class="head" id="{uid}-invites">Invitations <span class="count">{invites.length}</span></h3>
		<ul class="rows" aria-labelledby="{uid}-invites">
			{#each invites as i (i.session_id)}
				{@const joining = controller.joiningIDs.includes(i.session_id)}
				{@const declining = controller.declineIDs.includes(i.session_id)}
				{@const name = i.title || 'Untitled'}
				<li data-invitation={i.session_id}>
					<span class="name">{name}</span>
					<span class="line">{i.project.name} · Invited by {userDirectory.author(i.invited_by)}</span>
					<span class="answers">
						<button type="button" class="join" data-acc-item disabled={joining || declining} aria-label={joining ? `Joining ${name}…` : `Join ${name}`} onclick={() => join(i)}>{joining ? 'Joining…' : 'Join'}</button>
						<button type="button" data-acc-item disabled={joining || declining} aria-label={declining ? `Dismissing the invitation to ${name}…` : `Dismiss the invitation to ${name}`} onclick={() => decline(i)}>{declining ? 'Dismissing…' : 'Dismiss'}</button>
					</span>
					{#if controller.invitationErrors[i.session_id]}<span class="error" role="alert">{controller.invitationErrors[i.session_id]}</span>{/if}
				</li>
			{/each}
		</ul>
	{/if}
	{#if queuedIn.length > 0}
		<ul class="queued" aria-label="Queued sessions" data-testid="queued-strip">
			{#each queuedIn as p (p.id)}
				<li><span class="qname">{p.name}</span><DeleteQueued projectID={p.id} projectName={p.name} ondone={ondeleted} /></li>
			{/each}
		</ul>
	{/if}
	{#snippet sessionRow(r: DashboardSession)}
		{@const label = `${r.title || 'Untitled'} - ${r.project.name}`}
		{@const why = picking ? (reasonFor?.(r) ?? null) : null}
		{@const line2 = details(r)}
		{@const branch = branchOf(r)}
		<li data-id={r.id} data-state={sessionState(r)} class:picking>
			{#if picking}
				<label class="pick" title={why ?? undefined}>
					<input type="checkbox" checked={!!selection?.picked[r.id] && !why} disabled={!!why} aria-label="Select {r.title || 'Untitled'}" onchange={(e) => selection!.pick(r.id, e.currentTarget.checked)} />
				</label>
			{/if}
			<RowMenu actions={rowActions(r)} label={r.title || 'Untitled'}>
			<SessionRow name={r.title || 'Untitled'} title={label} href={hrefOf(r.id)} participants={participantsOf(r)} lastMessage={(r as { last_message?: string }).last_message ?? ''} selected={r.id === selectedID} onopen={(e) => onRowClick(e, r)}>
				{#snippet state()}
					<span class="pip" role="img" aria-label={sessionStateText(r)}>{#if sessionState(r) === 'working' || sessionState(r) === 'starting'}<StateIcon state="running" size={12} stroke={3} />{/if}</span>
				{/snippet}
				{#snippet meta()}
					{#if line2 || r.workflow_run?.step_workflow_name}
						<span class="line2">
							{#if line2}<span class="orgname" data-testid="row-details">{line2}</span>{/if}
							{#if r.workflow_run?.step_workflow_name}<span class="orgname" data-testid="row-child-workflow">{r.workflow_run.step_workflow_name}: {r.workflow_run.step_name}</span>{/if}
						</span>
					{/if}
				{/snippet}
				{#snippet chips()}
					<RowChips offset pr={r.pull_request} {branch} labels={labels ? labels.labelsOf(r) : (r.labels ?? [])} />
				{/snippet}
				{#snippet trailing()}
					<span class="when" data-testid="row-time">{formatSince(r.updated_at, now)}</span>
					<SharedGlyph count={r.participant_count} />
				{/snippet}
				{#snippet actions()}
					<RowActions actions={rowActions(r)} label={r.title || 'Untitled'} />
				{/snippet}
			</SessionRow>
			</RowMenu>
			<!-- Outside the row's link: a link may not nest in a link (IMM-2954). -->
			{#if r.parent_session_id}
				{@const parent = rows.find((x) => x.id === r.parent_session_id)}
				<span class="prline subof" data-testid="row-sub-agent-of">sub-agent of <a href={hrefOf(r.parent_session_id)}>{parent ? parent.title || 'Untitled' : 'its parent session'}</a></span>
			{/if}
		</li>
	{/snippet}
	{#snippet entriesOf(items: SessionEntry<DashboardSession>[])}
		{#each items as e (e.kind === 'run' ? `run-${e.run.run_id}` : e.row.id)}
			{#if e.kind === 'run'}
				{@const head = e.rows[0]}
				<li class="run" data-run={e.run.run_id}>
					<a class="runhead" data-acc-item data-testid="run-heading" href={runHref(e.run, { slug: head.project.slug, organization_slug: head.organization.slug })} title="Open the run">{runHeading(e.run)}</a>
					<ul class="steps" aria-label="Steps of {e.run.workflow_name}">
						{#each e.rows as r (r.id)}
							{@render sessionRow(r)}
						{/each}
					</ul>
				</li>
			{:else}
				{@render sessionRow(e.row)}
			{/if}
		{/each}
	{/snippet}
	{#if !loaded}
		<p class="dim" role="status">Loading sessions…</p>
	{:else if rows.length === 0}
		<p class="dim">{empty}</p>
	{:else if groupDate}
		<div class="groups" data-testid="sessions-rows">
			{#each dated as g (g.bucket)}
				<div class="group" data-bucket={g.bucket}>
					<div class="head bucket" id="{uid}-{g.bucket}" role="heading" aria-level="3">{g.label}</div>
					<ul class="rows" aria-labelledby="{uid}-{g.bucket}">
						{@render entriesOf(g.rows)}
					</ul>
				</div>
			{/each}
		</div>
	{:else}
		<ul class="rows" data-testid="sessions-rows">
			{@render entriesOf(entries)}
		</ul>
	{/if}
	{#if more}
		<button type="button" class="more" data-testid="sessions-more" disabled={more.loading} onclick={more.onmore}>{more.loading ? 'Loading…' : 'Show more'}</button>
	{/if}
	{#if capped}<p class="dim" data-testid="sessions-capped">Showing the latest {PANE_OPEN}</p>{/if}
</div>

{#if labelling && labels}
	{@const rowID = labelling.id}
	<LabelsDialog store={labels} rows={[labelling]} projectID={labelling.project.id} projectName={labelling.project.name} canManage restoreFocus={() => list?.querySelector<HTMLElement>(`li[data-id="${rowID}"] [data-acc-item]`)} onclose={() => (labelling = null)} />
{/if}

{#if pending}
	{@const name = pending.row.title || 'Untitled'}
	<ConfirmDialog
		title={pending.kind === 'rename' ? `Rename ${name}` : pending.kind === 'stop' ? `Stop ${name}?` : `Delete ${name}?`}
		confirmLabel={pending.kind === 'rename' ? 'Rename' : pending.kind === 'stop' ? 'Stop' : 'Delete'}
		busyLabel={pending.kind === 'rename' ? 'Renaming…' : pending.kind === 'stop' ? 'Stopping…' : 'Deleting…'}
		danger={pending.kind === 'delete'}
		{busy}
		restoreFocus={restoreRowFocus}
		oncancel={() => (pending = null)}
		onconfirm={confirmPending}
	>
		{#if pending.kind === 'rename'}
			<input class="rename" bind:this={renameInput} bind:value={draft} aria-label="Session title" maxlength="200" onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), void confirmPending())} />
		{:else if pending.kind === 'stop'}
			<p>The session stops. It cannot be resumed.</p>
		{:else}
			<p>Its messages and events are deleted for good. This cannot be undone.</p>
		{/if}
		{#if failure}<p class="error" role="alert">{failure}</p>{/if}
	</ConfirmDialog>
{/if}

<style>
	.acc {
		padding: 0.25rem 0 0.5rem;
	}

	.rows {
		display: grid;
		gap: 0.25rem;
	}

	.queued {
		display: grid;
		gap: 0.25rem;
		margin: 0.25rem 0.75rem;
	}

	.queued li {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
	}

	.qname {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		font-size: var(--text-s, 0.85rem);
		color: var(--ink-dim);
	}

	.more {
		display: block;
		margin: 0.5rem auto;
		min-height: var(--touch, 44px);
		padding: 0 1rem;
		font: inherit;
		color: var(--ink);
		background: none;
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
		cursor: pointer;
	}

	.head {
		margin: 0.25rem 0;
		font-size: 0.75rem;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-dim);
	}

	/* A date group's heading (IMM-3130), over its rows. */
	.bucket {
		margin: 0.5rem 0.75rem 0.25rem;
		font-weight: var(--font-semibold);
	}

	li {
		display: grid;
		gap: 0.1rem;
		min-width: 0;
	}

	/* A workflow run's line and its step sessions beneath it, indented (IMM-3173). */
	.runhead {
		display: block;
		min-height: var(--touch, 44px);
		padding: 0.6rem 0.75rem 0.1rem;
		font-weight: var(--font-semibold);
		color: var(--ink);
		overflow-wrap: anywhere;
	}

	.steps {
		display: grid;
		gap: 0.25rem;
		margin-left: 1rem;
		padding-left: 0.5rem;
		border-left: var(--edge-control) solid var(--border);
	}

	/* The pull request chip (IMM-2954), under the row, in line with its text. */
	.prline {
		display: block;
		min-width: 0;
		padding: 0 0.75rem 0.3rem 1.85rem;
	}

	.subof {
		font-size: var(--text-s, 0.85rem);
		color: var(--ink-dim);
	}

	li.picking .prline {
		grid-column: 2;
	}

	/* Select items: a 44px checkbox target beside the row. */
	li.picking {
		grid-template-columns: auto minmax(0, 1fr);
		align-items: center;
	}

	.pick {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--touch, 44px);
		min-height: var(--touch, 44px);
		padding-left: 0.5rem;
	}

	.pick input {
		width: 1.1rem;
		height: 1.1rem;
	}

	.when {
		flex: none;
		font-size: 0.75rem;
		color: var(--ink-dim);
	}

	.pip {
		flex: none;
		width: 0.6rem;
		height: 0.6rem;
		border-radius: 50%;
		background: var(--tone-gray);
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}

	/* The 12px H is a hair larger than the 9.6px box; it overflows evenly so
	   the pip keeps its footprint and the row does not shift. */
	.pip :global(svg) {
		display: block;
		flex: none;
	}

	li[data-state='needs-input'] .pip {
		background: var(--tone-amber);
	}

	/* Working and starting show the branded H (IMM-2897), which takes its colour
	   from --tone like the rest of the row, so no pip background on those. */
	li[data-state='working'] .pip,
	li[data-state='starting'] .pip {
		background: none;
		--tone: var(--tone-green);
	}

	li[data-state='unread'] .pip {
		background: var(--tone-blue);
	}

	li[data-state='failed'] .pip,
	li[data-state='interrupted'] .pip {
		background: var(--tone-red);
	}

	/* Line 2: the details. The chips (PR, branch, issue, labels) are RowChips, at the row's right edge. */
	.line2 {
		display: flex;
		gap: 0.4rem;
		align-items: center;
		min-width: 0;
	}

	/* Organization, project and model, under the name. */
	.orgname {
		flex: 0 1 auto;
		display: block;
		min-width: 0;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
		font-size: 0.75rem;
		color: var(--ink-dim);
	}

	.line,
	.count {
		font-size: 0.75rem;
		color: var(--ink-dim);
	}

	.name {
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	.line {
		overflow-wrap: anywhere;
	}

	.answers {
		display: flex;
		gap: 0.4rem;
	}

	.answers button {
		min-height: var(--touch, 44px);
		padding: 0 0.8rem;
		font: inherit;
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
		background: transparent;
		color: inherit;
		cursor: pointer;
	}

	.answers button[disabled] {
		opacity: 0.5;
		cursor: not-allowed;
	}

	.rename {
		width: 100%;
		min-height: var(--touch, 44px);
		padding: 0 0.6rem;
		font: inherit;
		color: var(--ink);
		background: var(--surface);
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
	}

	.dim {
		margin: 0.25rem 0.5rem;
		font-size: var(--text-s, 0.85rem);
		color: var(--ink-dim);
	}

	.error {
		margin: 0.25rem 0.5rem;
		color: var(--red);
	}
</style>

<script lang="ts">
	import { onMount, tick, untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { holdsPod, podPip, podPipTip, runningSubAgents, sessionHref, sessionState, sessionStateText, subAgentsTip, type DashboardSession } from '$lib/sessions';
	import { followLink } from '$lib/menuAccordion';
	import { projectWorkflowsHref } from '$lib/routing';
	import { formatSince, sessionLabel } from '$lib/activity';
	import { PANE_OPEN } from '$lib/sessionsPaneList.svelte';
	import { userDirectory } from '$lib/userDirectory.svelte';
	import { shell } from '$lib/shell.svelte';
	import { narrow } from '$lib/narrow.svelte';
	import { MenuButton } from '$lib/menuButton.svelte';
	import type { SessionsController } from '$lib/sessionsController.svelte';
	import { createApiClient, dismissSession, renameSession, setSessionArchived, setSessionHidden, setSessionPinned, setWorkflowRunArchived, setWorkflowRunHidden, setWorkflowRunPinned, releaseSessionPod, stopSession, problemText, type SessionInvitation } from '$lib/api';
	import { stoppable } from '$lib/components/sessions/sessionState';
	import { cancelPrefetch, hoverEnter, hoverLeave, touchEnd, touchMove, touchStart, type PrefetchTarget } from '$lib/components/sessions/sessionPrefetch';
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
	import { mergeRuns, type ListEntry } from '$lib/workflowSessionGroups';
	import type { OrganizationWorkflowRun, WorkflowRunDetail } from '$lib/api/workflowRuns';
	import WorkflowRunEntry from '$lib/components/WorkflowRunEntry.svelte';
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
		canArchive,
		showHidden = false,
		showArchived = false,
		runOrganizationID = '',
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
		runs = [],
		runOrganization = '',
		loadRun,
		runHrefOf,
		selectedRun = '',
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
		/** Whether the caller may archive the sessions and runs of a project (IMM-3327, AgentConversations: Delete): offers Archive. Hide is for everyone. */
		canArchive?: (projectID: string, organizationID: string) => boolean;
		/** The list was read with `hidden=true` (IMM-3327): hidden rows stay, marked, and offer Unhide. */
		showHidden?: boolean;
		/** The list was read with `archived=true` (IMM-3327): archived rows stay, marked, and offer Unarchive. */
		showArchived?: boolean;
		/** The id of the runs' organization, for the Archive right of a run. */
		runOrganizationID?: string;
		/** After a Delete queued, so the page reads the list again. */
		ondeleted?: () => void;
		/** Whether the caller may stop the sessions of a project (IMM-3128): offers Stop on a running row. */
		canStop?: (projectID: string, organizationID: string) => boolean;
		/** After a row's Stop, Rename, Hide, Archive or Dismiss, so the page reads the list again. */
		onchanged?: () => void;
		/** The invitations to answer here: the same set the shell's badge counts. */
		invites: readonly SessionInvitation[];
		selectedID?: string;
		/** The details line 2 of a row shows (the view options); line 2 is left out when none is on. */
		fields?: readonly RowField[];
		/** Group the rows under TODAY, YESTERDAY, PREVIOUS 7 DAYS and OLDER by last activity (IMM-3130, the view option). */
		groupDate?: boolean;
		/** Whether the caller pinned a row (the Activity listing's `pinned`). A pinned row goes to a PINNED group on top, grouped by date or not (IMM-3300). */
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
		/** The workflow runs to list among the sessions (IMM-3309), already narrowed by the filters; a run is one row, its step sessions are its steps. */
		runs?: readonly OrganizationWorkflowRun[];
		/** The slug of the runs' organization, kept in a run's address. */
		runOrganization?: string;
		/** A run's detail with its steps, read when its row first expands. */
		loadRun?: (projectID: string, runID: string) => Promise<WorkflowRunDetail>;
		/** A run's link (IMM-3342): the dashboard opens it in its main pane. Unset, the project's Workflows page. */
		runHrefOf?: (run: OrganizationWorkflowRun) => string;
		/** The id of the run open in the main pane, marked as selected. */
		selectedRun?: string;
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
	// A workflow run is one row among the sessions, its step sessions its steps when it expands (IMM-3309).
	// Hide and Archive (IMM-3327) show at once, keyed `s:<session>` or `r:<run>`, until the rows say the same (see below).
	type Flags = { hidden?: boolean; archived?: boolean };
	let flagOverride = $state<Record<string, Flags>>({});
	let hideNote = $state('');
	let undo = $state<{ text: string; run: () => void } | null>(null);
	const flagsOf = (key: string, r: Flags): Required<Flags> => ({ hidden: flagOverride[key]?.hidden ?? r.hidden ?? false, archived: flagOverride[key]?.archived ?? r.archived ?? false });
	const flagsOfRow = (r: DashboardSession) => flagsOf(`s:${r.id}`, r as Flags);
	const flagsOfRun = (run: OrganizationWorkflowRun) => flagsOf(`r:${run.run_id}`, run);
	/** Whether the list leaves a row with these flags out: hidden or archived, unless the filter asks for those. */
	const leftOut = (f: Required<Flags>) => (f.hidden && !showHidden) || (f.archived && !showArchived);
	const visibleRows = $derived(rows.filter((r) => !leftOut(flagsOfRow(r))));
	const visibleRuns = $derived(runs.filter((r) => !leftOut(flagsOfRun(r))));
	const entries = $derived(mergeRuns(visibleRows, loadRun ? visibleRuns : []));
	// Grouped by date (IMM-3130): a run by its last activity, a session by its own.
	const activityOf = (e: ListEntry<DashboardSession>) => Date.parse(e.kind === 'run' ? e.run.last_activity_at : e.row.updated_at);
	// The pins (IMM-3300). A pin or unpin this list made shows at once, keyed `s:<session>` or `r:<run>`, until the rows
	// say the same (see below).
	let pinOverride = $state<Record<string, boolean>>({});
	let pinNote = $state('');
	const isPinnedRow = (r: DashboardSession) => pinOverride[`s:${r.id}`] ?? (pinned?.(r) ?? false);
	const isPinnedRun = (run: OrganizationWorkflowRun) => pinOverride[`r:${run.run_id}`] ?? (run.pinned ?? false);
	const entryPinned = (e: ListEntry<DashboardSession>) => (e.kind === 'run' ? isPinnedRun(e.run) : isPinnedRow(e.row));
	const dated = $derived(
		groupDate
			? groupByDate(entries, {
					now,
					at: (e) => activityOf(e),
					pinned: entryPinned
				})
			: []
	);
	// Ungrouped, the pinned entries go to a PINNED group on top and the rest keep their order.
	const pinnedTop = $derived(groupDate ? [] : entries.filter(entryPinned));
	const unpinnedRest = $derived(groupDate ? [] : entries.filter((e) => !entryPinned(e)));
	// A pin this list made is dropped once the rows agree with it: the page reads the list again after a pin.
	$effect(() => {
		void rows;
		untrack(() => {
			for (const key of Object.keys(pinOverride)) {
				const want = pinOverride[key];
				const agrees = key.startsWith('s:')
					? (() => {
							const r = rows.find((x) => `s:${x.id}` === key);
							return !r || !!pinned?.(r) === want;
						})()
					: (() => {
							const r = rows.find((x) => x.workflow_run && `r:${x.workflow_run.run_id}` === key);
							return !r || !!r.workflow_run?.pinned === want;
						})();
				if (agrees) delete pinOverride[key];
			}
		});
	});
	// A flag this list made is dropped once the rows agree with it, or no longer hold the row (the page reads again).
	$effect(() => {
		void rows;
		void runs;
		untrack(() => {
			for (const key of Object.keys(flagOverride)) {
				const held: Flags | undefined = key.startsWith('s:') ? rows.find((x) => `s:${x.id}` === key) : runs.find((x) => `r:${x.run_id}` === key);
				const o = flagOverride[key];
				if (!held || ((o.hidden === undefined || !!held.hidden === o.hidden) && (o.archived === undefined || !!held.archived === o.archived))) delete flagOverride[key];
			}
		});
	});
	// Projects with a queued session among the rows, once each, where the caller may delete (IMM-2449).
	const queuedIn = $derived.by(() => {
		const seen = new Map<string, { id: string; name: string; org: string }>();
		for (const r of rows) if (r.status === 'queued' && canDelete?.(r.project.id, r.organization.id)) seen.set(r.project.id, { id: r.project.id, name: r.project.name, org: r.organization.name });
		return [...seen.values()];
	});

	// The row's actions (IMM-3128): the hover toolbar and the context menu read the same array. Pin and Unpin (IMM-3300)
	// is one more entry here. Only Pin is `toolbar: true`; the toolbar's More button opens the menu with the rest (IMM-3338).
	type Pending = { kind: 'rename' | 'stop'; row: DashboardSession };
	// The Archive awaiting its confirm (IMM-3327): a session's or a run's.
	let archiving = $state<{ key: string; name: string; call: (on: boolean) => Promise<void>; focus: string } | null>(null);
	let pending = $state<Pending | null>(null);
	let draft = $state('');
	let busy = $state(false);
	let failure = $state('');
	let renameInput = $state<HTMLInputElement>();
	// The row whose Labels... picker is open (IMM-3302).
	let labelling = $state<DashboardSession | null>(null);

	function rowActions(r: DashboardSession): RowAction[] {
		const out: RowAction[] = [
			{ id: 'open', label: 'Open in new tab', icon: ROW_ICONS.open, run: () => void window.open(hrefOf(r.id), '_blank', 'noopener,noreferrer') },
			{ id: 'rename', label: 'Rename', icon: ROW_ICONS.rename, run: () => void ask('rename', r) },
			pinAction(r)
		];
		if (stoppable(r.status, false) && canStop?.(r.project.id, r.organization.id)) out.push({ id: 'stop', label: 'Stop', icon: ROW_ICONS.stop, run: () => void ask('stop', r) });
		if (holdsPod(r) && canStop?.(r.project.id, r.organization.id)) out.push({ id: 'release', label: 'Release pod', icon: ROW_ICONS.release, run: () => void releasePod(r) });
		out.push(...hideActions(`s:${r.id}`, flagsOfRow(r), r.title || 'Untitled', canArchive?.(r.project.id, r.organization.id) ?? false, (hidden) => setSessionHidden(createApiClient(), r.project.id, r.id, hidden), (archived) => setSessionArchived(createApiClient(), r.project.id, r.id, archived), `li[data-id="${r.id}"] [data-acc-item]`));
		if (labels && canLabel?.(r.project.id, r.organization.id)) out.push({ id: 'labels', label: 'Labels...', run: () => void (labelling = r) });
		out.push({ id: 'copy-link', label: 'Copy link', run: () => void navigator.clipboard?.writeText(new URL(hrefOf(r.id), window.location.href).href).catch(() => {}) });
		if (r.status === 'failed' || r.status === 'interrupted') out.push({ id: 'dismiss', label: 'Dismiss', run: () => void dismiss(r) });
		return out;
	}
	/**
	 * Hide, Archive and their undoing (IMM-3327), for a session or a run. Hide is the caller's own and offered on every
	 * row; Archive is for everyone and only with the right, after a confirm (`focus` is where focus returns). A row already hidden or
	 * archived (shown by the filters) offers Unhide or Unarchive instead.
	 */
	function hideActions(key: string, f: Required<Flags>, name: string, mayArchive: boolean, hide: (on: boolean) => Promise<void>, archive: (on: boolean) => Promise<void>, focus: string): RowAction[] {
		const out: RowAction[] = [{ id: 'hide', label: f.hidden ? 'Unhide' : 'Hide', icon: ROW_ICONS.hide, run: () => void setFlag(key, { hidden: !f.hidden }, name, hide) }];
		if (mayArchive) {
			out.push(f.archived ? { id: 'archive', label: 'Unarchive', icon: ROW_ICONS.archive, run: () => void setFlag(key, { archived: false }, name, archive) } : { id: 'archive', label: 'Archive', icon: ROW_ICONS.archive, run: () => void (archiving = { key, name, call: archive, focus }) });
		}
		return out;
	}
	/**
	 * Shows the new flag at once, calls the server and reads the list again (onchanged). A refusal or a lost connection
	 * puts the row back and says so above the list. A Hide or an Archive that took a row out offers Undo.
	 */
	async function setFlag(key: string, flags: Flags, name: string, call: (on: boolean) => Promise<void>) {
		hideNote = '';
		undo = null;
		const on = flags.hidden ?? flags.archived ?? false;
		const noun = flags.hidden !== undefined ? 'hide' : 'archive';
		const prev = flagOverride[key];
		flagOverride[key] = { ...prev, ...flags };
		try {
			await call(on);
			if (on) {
				const reverse = () => void setFlag(key, flags.hidden !== undefined ? { hidden: false } : { archived: false }, name, call);
				undo = { text: `${noun === 'hide' ? 'Hid' : 'Archived'} ${name}.`, run: reverse };
			}
			onchanged?.();
		} catch (e) {
			if (prev) flagOverride[key] = prev;
			else delete flagOverride[key];
			const why = (e as { problem?: unknown })?.problem ? problemText((e as { problem: never }).problem) || 'It did not work; try again.' : 'Could not reach the server.';
			hideNote = `Could not ${on ? noun : `un${noun}`} ${name}. ${why}`;
		}
	}
	/** Pin or Unpin a session (IMM-3300): the toolbar and the menu show it, the label says what a press does. */
	function pinAction(r: DashboardSession): RowAction {
		const on = isPinnedRow(r);
		return {
			id: 'pin',
			label: on ? 'Unpin' : 'Pin',
			icon: ROW_ICONS.pin,
			toolbar: true,
			run: () => togglePin(`s:${r.id}`, !on, (client) => setSessionPinned(client, r.project.id, r.id, !on))
		};
	}
	/** Pin or Unpin a workflow run (IMM-3300), the run's line's actions. */
	function runActions(run: OrganizationWorkflowRun): RowAction[] {
		const on = isPinnedRun(run);
		return [
			{
				id: 'pin',
				label: on ? 'Unpin' : 'Pin',
				icon: ROW_ICONS.pin,
				toolbar: true,
				run: () => togglePin(`r:${run.run_id}`, !on, (client) => setWorkflowRunPinned(client, run.project_id, run.run_id, !on))
			},
			{ id: 'open', label: 'Open in new tab', icon: ROW_ICONS.open, run: () => void window.open(runLinkOf(run), '_blank', 'noopener,noreferrer') },
			...hideActions(`r:${run.run_id}`, flagsOfRun(run), run.workflow_name, canArchive?.(run.project_id, runOrganizationID) ?? false, (hidden) => setWorkflowRunHidden(createApiClient(), run.project_id, run.run_id, hidden), (archived) => setWorkflowRunArchived(createApiClient(), run.project_id, run.run_id, archived), `li[data-run="${run.run_id}"] [data-acc-item]`),
			{ id: 'copy-link', label: 'Copy link', run: () => void navigator.clipboard?.writeText(new URL(runLinkOf(run), window.location.href).href).catch(() => {}) }
		];
	}
	/** A run's own address (IMM-3342): the page's, else the project's Workflows page. */
	const runLinkOf = (run: OrganizationWorkflowRun) => (runHrefOf ? runHrefOf(run) : projectWorkflowsHref({ slug: run.project_slug, organization_slug: runOrganization || undefined }, { run: run.run_id }));
	/** The run row's > opens the run in the main pane, as a session row does (IMM-3342): a plain click stays in the page. */
	function onRunOpen(e: MouseEvent, run: OrganizationWorkflowRun) {
		if (runHrefOf) followLink(e, goto, runHrefOf(run));
	}
	/**
	 * Shows the pin at once, calls the server and reads the list again (onchanged). A refusal or a lost connection puts the
	 * row back as it was and says so above the list.
	 */
	async function togglePin(key: string, want: boolean, call: (client: ReturnType<typeof createApiClient>) => Promise<void>) {
		pinNote = '';
		pinOverride[key] = want;
		try {
			await call(createApiClient());
			onchanged?.();
		} catch (e) {
			delete pinOverride[key];
			const why = (e as { problem?: unknown })?.problem ? problemText((e as { problem: never }).problem) || 'It did not work; try again.' : 'Could not reach the server.';
			pinNote = `Could not ${want ? 'pin' : 'unpin'} that. ${why}`;
		}
	}
	/** IMM-3640: gives back the pod an idle session holds; the session stays idle and the push shows the pip flip. */
	async function releasePod(r: DashboardSession) {
		hideNote = '';
		try {
			await releaseSessionPod(createApiClient(), r.project.id, r.id);
			onchanged?.();
		} catch {
			hideNote = `Could not release the pod of ${r.title || 'Untitled'}.`;
		}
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
			else await stopSession(createApiClient(), row.project.id, row.id);
			pending = null;
			onchanged?.();
		} catch (e) {
			failure = (e as { problem?: unknown })?.problem ? problemText((e as { problem: never }).problem) || 'It did not work; try again.' : 'Could not reach the server.';
		} finally {
			busy = false;
		}
	}
	async function confirmArchive() {
		if (!archiving) return;
		const { key, name, call } = archiving;
		archiving = null;
		await setFlag(key, { archived: true }, name, call);
	}
	function restoreRowFocus() {
		return pending ? list?.querySelector<HTMLElement>(`li[data-id="${pending.row.id}"] [data-acc-item]`) : null;
	}
	/** Where a row's prefetch loads from (IMM-3681). */
	function prefetchOf(r: DashboardSession): PrefetchTarget {
		return { organization: r.organization.slug, projectID: r.project.id, id: r.id };
	}
	// A mouse or pen rests on a row for a moment before its session loads; a touch loads it at once (a tap follows).
	function onRowHover(e: PointerEvent, r: DashboardSession) {
		if (e.pointerType === 'touch' || picking) return;
		hoverEnter(prefetchOf(r), selectedID);
	}
	function onRowLeave(e: PointerEvent, r: DashboardSession) {
		if (e.pointerType !== 'touch') hoverLeave(r.id);
	}
	// A finger rests on a row for a moment before its session loads (IMM-3691): a scroll that moves it cancels that.
	function onRowTouch(e: TouchEvent, r: DashboardSession) {
		const t = e.touches[0];
		if (!picking && t) touchStart(prefetchOf(r), t.clientX, t.clientY, selectedID);
	}
	function onRowTouchMove(e: TouchEvent) {
		const t = e.touches[0];
		if (t) touchMove(t.clientX, t.clientY);
	}
	function onRowClick(e: MouseEvent, r: DashboardSession) {
		if (picking) {
			// A row ticks in select mode; it never navigates, and a row the caller cannot act on stays off.
			e.preventDefault();
			if (!reasonFor?.(r)) selection!.pick(r.id, !selection!.picked[r.id]);
			return;
		}
		// Opening the row: a prefetch of it still in flight is dropped, so the open read owns the session (IMM-3681).
		cancelPrefetch(r.id);
		// The session already open: the link would load the same page, so it does not navigate. A phone still collapses
		// the menu, as a tap on any other session does (IMM-3434).
		if (r.id === selectedID) {
			followLink(e, () => {
				if (narrow.current) shell.showPane('main');
			}, hrefOf(r.id));
			return;
		}
		followLink(e, goto, hrefOf(r.id));
	}
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div class="acc" bind:this={list} onkeydown={keys.onMenuKey} role="presentation">
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	{#if notice}<p class="dim" role="status" data-testid="sessions-notice">{notice}</p>{/if}
	{#if hideNote}<p class="error" role="alert" data-testid="hide-error">{hideNote}</p>{/if}
	{#if undo}<p class="dim" role="status" data-testid="hide-undo">{undo.text} <button type="button" class="undo" onclick={() => { const u = undo; undo = null; u?.run(); }}>Undo</button></p>{/if}
	{#if pinNote}<p class="error" role="alert" data-testid="pin-error">{pinNote}</p>{/if}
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
		<li data-id={r.id} data-state={sessionState(r)} data-pod={podPip(r) || undefined} class:picking onpointerenter={(e) => onRowHover(e, r)} onpointerleave={(e) => onRowLeave(e, r)} ontouchstart={(e) => onRowTouch(e, r)} ontouchmove={onRowTouchMove} ontouchend={touchEnd} ontouchcancel={touchEnd}>
			{#if picking}
				<label class="pick" title={why ?? undefined}>
					<input type="checkbox" checked={!!selection?.picked[r.id] && !why} disabled={!!why} aria-label="Select {r.title || 'Untitled'}" onchange={(e) => selection!.pick(r.id, e.currentTarget.checked)} />
				</label>
			{/if}
			<RowMenu actions={rowActions(r)} label={r.title || 'Untitled'}>
			<SessionRow name={r.title || 'Untitled'} title={label} href={hrefOf(r.id)} participants={participantsOf(r)} lastMessage={(r as { last_message?: string }).last_message ?? ''} selected={r.id === selectedID} onopen={(e) => onRowClick(e, r)}>
				{#snippet state()}
					<span class="pip" role="img" aria-label={sessionState(r) === 'working' && runningSubAgents(r) > 0 ? `${sessionStateText(r)}, ${subAgentsTip(runningSubAgents(r))}` : podPipTip(r) ? `${sessionStateText(r)}: ${podPipTip(r)}` : sessionStateText(r)} title={podPipTip(r) || undefined}>{#if sessionState(r) === 'working' || sessionState(r) === 'starting'}<StateIcon state="running" size={12} stroke={3} />{/if}{#if sessionState(r) === 'working' && runningSubAgents(r) > 0}<span class="subs" data-testid="row-subagents" title={subAgentsTip(runningSubAgents(r))}>{runningSubAgents(r)}</span>{/if}</span>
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
					<RowChips offset pr={r.pull_request} {branch} issue={r.linked_issue ?? null} labels={labels ? labels.labelsOf(r) : (r.labels ?? [])} />
				{/snippet}
				{#snippet trailing()}
					{#if isPinnedRow(r)}<span class="pinmark" role="img" aria-label="Pinned" data-testid="row-pinned"><svg viewBox="0 0 24 24" width="12" height="12" aria-hidden="true" focusable="false"><path d={ROW_ICONS.pin} /></svg></span>{/if}
					{#if flagsOfRow(r).archived}<span class="flagmark" data-testid="row-flag">Archived</span>{:else if flagsOfRow(r).hidden}<span class="flagmark" data-testid="row-flag">Hidden</span>{/if}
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
	{#snippet entriesOf(items: ListEntry<DashboardSession>[])}
		{#each items as e (e.kind === 'run' ? `run-${e.run.run_id}` : e.row.id)}
			{#if e.kind === 'run'}
				<li class="run" data-run={e.run.run_id}>
					<RowMenu actions={runActions(e.run)} label={e.run.workflow_name}>
						<WorkflowRunEntry run={e.run} organizationSlug={runOrganization} loadRun={loadRun!} sessionHrefOf={hrefOf} {runHrefOf} selected={selectedRun !== '' && e.run.run_id === selectedRun} onopen={(ev) => onRunOpen(ev, e.run)} pinned={isPinnedRun(e.run)} flag={flagsOfRun(e.run).archived ? 'Archived' : flagsOfRun(e.run).hidden ? 'Hidden' : ''}>
							{#snippet actions()}<RowActions actions={runActions(e.run)} label={e.run.workflow_name} />{/snippet}
						</WorkflowRunEntry>
					</RowMenu>
				</li>
			{:else}
				{@render sessionRow(e.row)}
			{/if}
		{/each}
	{/snippet}
	{#if !loaded}
		<p class="dim" role="status">Loading sessions…</p>
	{:else if entries.length === 0}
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
	{:else if pinnedTop.length > 0}
		<div class="groups" data-testid="sessions-rows">
			<div class="group" data-bucket="pinned">
				<div class="head bucket" id="{uid}-pinned" role="heading" aria-level="3">Pinned</div>
				<ul class="rows" aria-labelledby="{uid}-pinned">
					{@render entriesOf(pinnedTop)}
				</ul>
			</div>
			<ul class="rows" data-testid="sessions-unpinned">
				{@render entriesOf(unpinnedRest)}
			</ul>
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
		title={pending.kind === 'rename' ? `Rename ${name}` : `Stop ${name}?`}
		confirmLabel={pending.kind === 'rename' ? 'Rename' : 'Stop'}
		busyLabel={pending.kind === 'rename' ? 'Renaming…' : 'Stopping…'}
		{busy}
		restoreFocus={restoreRowFocus}
		oncancel={() => (pending = null)}
		onconfirm={confirmPending}
	>
		{#if pending.kind === 'rename'}
			<input class="rename" bind:this={renameInput} bind:value={draft} aria-label="Session title" maxlength="200" onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), void confirmPending())} />
		{:else}
			<p>The session stops. It cannot be resumed.</p>
		{/if}
		{#if failure}<p class="error" role="alert">{failure}</p>{/if}
	</ConfirmDialog>
{/if}

{#if archiving}
	{@const focus = archiving.focus}
	<ConfirmDialog title="Archive {archiving.name}?" confirmLabel="Archive" busyLabel="Archiving…" busy={false} restoreFocus={() => list?.querySelector<HTMLElement>(focus) ?? null} oncancel={() => (archiving = null)} onconfirm={confirmArchive}>
		<p>Archive for everyone in the project? It leaves every list until it is unarchived.</p>
	</ConfirmDialog>
{/if}

<style>
	/* Rows run edge to edge of the panel (IMM-3338): no horizontal padding here or on the rows. */
	.acc {
		padding: 0.25rem 0 0.5rem;
	}

	.rows {
		display: grid;
		gap: 0;
		margin: 0;
		padding: 0;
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

	/* The pin mark of a pinned row or run (IMM-3300), in the dim ink beside the name or the time. */
	/* The Hidden or Archived marker of a row the filters brought back (IMM-3327). */
	.flagmark {
		flex: none;
		font-size: 0.7rem;
		color: var(--ink-dim);
	}

	.undo {
		font: inherit;
		color: var(--ink);
		background: none;
		border: 0;
		padding: 0;
		text-decoration: underline;
		cursor: pointer;
	}

	.pinmark {
		display: inline-flex;
		flex: none;
		color: var(--ink-dim);
	}

	.pinmark svg {
		fill: none;
		stroke: currentColor;
		stroke-width: 2;
		stroke-linecap: round;
		stroke-linejoin: round;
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
		background: var(--pip-idle);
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

	/* IMM-3683: the count of working sub-agents beside the pip (the parent is not in it), at the row's small size. */
	/* IMM-3711: the count is a badge on the working pip, taking no layout space, so the avatar stays in line with
	   rows that have none. */
	.pip {
		position: relative;
	}
	.subs {
		position: absolute;
		top: -0.45rem;
		right: -0.55rem;
		min-width: 0.8rem;
		padding: 0 0.15rem;
		border-radius: 0.5rem;
		font-size: 0.6rem;
		font-weight: 600;
		line-height: 0.8rem;
		text-align: center;
		font-variant-numeric: tabular-nums;
		color: var(--page);
		background: var(--ink-dim);
		pointer-events: none;
	}

	li[data-state='idle'] .pip,
	li[data-state='stopped'] .pip {
		background: var(--pip-idle);
	}

	li[data-state='needs-input'] .pip {
		background: var(--pip-needs-input);
	}

	/* Working and starting show the branded H (IMM-2897), which takes its colour
	   from --tone like the rest of the row, so no pip background on those. */
	li[data-state='working'] .pip,
	li[data-state='starting'] .pip {
		background: none;
		--tone: var(--tone-green);
	}

	/* IMM-3640: Ready is a solid dot of its own colour, Asleep a hollow ring. */
	li[data-state='idle'][data-pod='ready'] .pip {
		background: var(--pip-ready);
	}

	li[data-state='idle'][data-pod='asleep'] .pip {
		background: none;
		box-shadow: inset 0 0 0 1.5px var(--pip-asleep);
	}

	li[data-state='unread'] .pip {
		background: var(--pip-unread);
	}

	li[data-state='failed'] .pip,
	li[data-state='interrupted'] .pip {
		background: var(--pip-failed);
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

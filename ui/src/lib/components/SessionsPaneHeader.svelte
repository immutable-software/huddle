<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { CHIPS, STATE_LABELS, UPDATED_WINDOWS, type Chip } from '$lib/activity';
	import type { Tuple, TupleField } from '$lib/activityTuples';
	import { rowReason, type BulkPermissions, type RowOutcome } from '$lib/bulkActions';
	import type { Me } from '$lib/api';
	import { MENU_ICONS } from '$lib/menuIcons';
	import { holdsPod } from '$lib/sessions';
	import { openGoTo } from '$lib/goTo';
	import { isMacPlatform } from '$lib/commandPalette';
	import { MenuButton } from '$lib/menuButton.svelte';
	import { anchorBelow, showInTopLayer } from '$lib/anchorBelow';
	import AvatarPopout from '$lib/components/AvatarPopout.svelte';
	import { SESSION_SORTS, SESSION_SORT_LABELS, type SessionSort } from '$lib/sessionSort';
	import { sessionSort } from '$lib/sessionSortState.svelte';
	import { activeCount, changeOf, filterChoices, tuplesOf, withListFilters, type ListScope, type ListFilters, type OrgChoice } from '$lib/sessionFilters';
	import { ROW_FIELDS, ROW_FIELD_LABELS, sessionViewOptions } from '$lib/sessionViewOptions.svelte';
	import type { SessionSelection } from '$lib/sessionSelection.svelte';
	import type { DashboardSession } from '$lib/sessions';
	import type { RunnableProject } from '$lib/components/RunWorkflowDialog.svelte';
	import NotificationsBell from '$lib/components/NotificationsBell.svelte';
	import NewMenu from '$lib/components/NewMenu.svelte';
	import BulkActions from '$lib/components/BulkActions.svelte';
	import type { SessionLabels } from '$lib/sessionLabels.svelte';
	import TupleFilter, { type ValueOption } from '$lib/components/TupleFilter.svelte';

	/**
	 * The header of the sessions pane (IMM-2943, step F of IMM-2937): `Search...`, the filter button with its panel, the
	 * view options menu, and the + New session button.
	 *
	 * - Search filters the list by name and details as you type. It is the URL's `q` (a replaced history entry per
	 *   keystroke, so Back does not step through letters).
	 * - The filter button shows a glyph and how many filters are in force, with an x that clears them. Clicking the
	 *   glyph or the count shows the panel (the old Sessions page's smart filter, TupleFilter: state, organization,
	 *   project, model, updated), and clicking again hides it. Each change is one history entry in the URL.
	 * - Go to... (IMM-3325) is the compass between + and the gear: the same quick switcher as Ctrl/Cmd-K.
	 * - View options is a down-arrow menu: the sort (in the URL; the choice is also remembered per user as the default),
	 *   the details each row shows on its second line (remembered per user), Group by date (IMM-3130, remembered too), and Select items, which puts a checkbox on
	 *   each row and shows the bar of bulk actions (BulkActions: Stop, Cancel turn and Delete, the per-session actions
	 *   that exist).
	 *
	 * It owns no filter state: the page parses the URL and hands `filters` and `sort` down.
	 */
	let {
		filters,
		sort,
		rows,
		shown,
		orgs,
		projects,
		multiOrg,
		counts,
		selection,
		perms,
		runnable = [],
		labels,
		me = null,
		settingsHref = '/account/appearance',
		onbulkdone,
		onpanelchange
	}: {
		filters: ListFilters;
		/** The sort in force: the URL's, else the viewer's remembered one. */
		sort: SessionSort;
		/** Every listed session, before the search and filters (the panel's choices and counts come from it). */
		rows: readonly DashboardSession[];
		/** The sessions the search and filters let through (what select-all and the bulk actions act on). */
		shown: readonly DashboardSession[];
		orgs: readonly OrgChoice[];
		projects: readonly { id: string; name: string; slug: string; organization_id: string; organization_slug: string }[];
		/** Organization is a filter only where there are several. */
		multiOrg: boolean;
		/** The server's sessions per state under the other filters (IMM-2947), for the state menu; empty before they arrive. */
		counts?: Partial<Record<Chip, number>>;
		selection: SessionSelection;
		perms: BulkPermissions;
		/** The projects where the viewer holds Workflows: Run (IMM-3172). Any, and + is a menu with Run workflow; none, and it is the plain New session link. */
		runnable?: readonly RunnableProject[];
		/** The labels store (IMM-3302): the Labels choice of the filter panel, and Add label among the bulk actions. */
		labels?: SessionLabels;
		/** The signed-in user, for the avatar at the right of the row (the footer's popout, reused). */
		me?: Me | null;
		/** Where the gear leads: the shell footer's target. */
		settingsHref?: string;
		/** After a bulk run, so the page reads the list again. */
		onbulkdone?: () => void;
		/** The filter panel opened or closed: the page reads the per-state counts only while it is open. */
		onpanelchange?: (open: boolean) => void;
	} = $props();

	const uid = $props.id();

	// ---- URL changes ----
	function go(change: Partial<ListFilters>, replace = false) {
		const to = withListFilters(page.url, filters, change);
		if (to === `${page.url.pathname}${page.url.search}`) return;
		void goto(to, { keepFocus: true, noScroll: true, replaceState: replace });
	}

	// ---- Search ----
	let text = $state(untrack(() => filters.search));
	let sent = untrack(() => filters.search);
	// The URL changed under the box (Back, a link): follow it, unless it is the change the box itself just made.
	$effect(() => {
		const s = filters.search;
		untrack(() => {
			if (s !== sent) {
				text = s;
				sent = s;
			}
		});
	});
	function onSearch(v: string) {
		text = v;
		sent = v;
		go({ search: v }, true);
	}

	// ---- Search focus (IMM-3306): the field widens over the row and the buttons step aside until it loses focus ----
	let searching = $state(false);
	function onSearchKey(e: KeyboardEvent) {
		if (e.key !== 'Escape') return;
		e.preventDefault();
		e.stopPropagation();
		cancelSearch(e.currentTarget as HTMLInputElement);
	}
	let searchEl = $state<HTMLInputElement>();
	/** Cancel (IMM-3614): clear the query, blur the field (closing a phone's keyboard) and collapse it to its resting size. */
	function cancelSearch(el: HTMLInputElement | undefined = searchEl) {
		if (text !== '') onSearch('');
		el?.blur();
		searching = false;
	}

	// ---- Filters ----
	const choices = $derived(filterChoices(rows, orgs, projects));

	/** The id an organization or project value stands for: itself when it is an id, else the one thing called that slug. */
	function idOf<T extends { id: string; slug: string }>(value: string, list: readonly T[]): string {
		if (!value || list.some((x) => x.id === value)) return value;
		const hits = list.filter((x) => x.slug === value);
		return hits.length === 1 ? hits[0].id : value;
	}
	const orgID = $derived(idOf(filters.org, choices.orgs));
	const projectID = $derived(idOf(filters.project, choices.projects));
	// A slug a link carried shows as the thing it names: the panel's chips read names, and the choices are ids.
	const tuples = $derived(tuplesOf({ ...filters, org: orgID, project: projectID }));
	const count = $derived(activeCount(filters));
	/** IMM-3640: how many listed sessions are idle and hold a pod. */
	const holding = $derived(rows.filter(holdsPod).length);
	let panelOpen = $state(false);
	const panelFields = $derived<TupleField[]>(multiOrg ? ['state', 'organization', 'project', 'model', 'updated'] : ['state', 'project', 'model', 'updated']);
	$effect(() => {
		const open = panelOpen;
		untrack(() => onpanelchange?.(open));
	});

	function chooseScope(scope: ListScope) {
		go({ scope });
	}

	function valuesFor(field: TupleField): ValueOption[] {
		switch (field) {
			case 'state':
				return [
					{ value: 'live', label: 'Live states' },
					{ value: 'all', label: 'Any state' },
					// The counts are the server's, over every session the scope reads (stopped history included), not the rows held.
					...CHIPS.map((c) => ({ value: c, label: STATE_LABELS[c], hint: counts?.[c] ? String(counts[c]) : undefined })),
					{ value: 'none', label: 'No state' }
				];
			case 'organization':
				return choices.orgs.map((o) => ({ value: o.id, label: o.name }));
			case 'project':
				return choices.projects.filter((p) => !multiOrg || !orgID || p.orgID === orgID).map((p) => ({ value: p.id, label: multiOrg ? `${p.orgName} / ${p.name}` : p.name }));
			case 'model':
				return choices.models.map((m) => ({ value: m, label: m }));
			default:
				return UPDATED_WINDOWS.filter((w) => w.value !== '').map((w) => ({ value: w.value, label: w.label }));
		}
	}

	/** The panel changed a tuple: the filters it now means, to the URL. A new organization clears a project of another one. */
	function changeTuples(next: Tuple[]) {
		const c = changeOf(next);
		const projectOrg = projectID ? choices.projects.find((p) => p.id === projectID)?.orgID : undefined;
		if (c.org && c.org !== orgID && projectOrg && projectOrg !== c.org) c.project = '';
		// A slug the link named stays as written while its tuple still stands for the id it resolved to.
		if (orgID && c.org === orgID) c.org = filters.org;
		if (projectID && c.project === projectID) c.project = filters.project;
		go(c);
	}

	function clearFilters() {
		go({ state: null, org: '', project: '', model: '', updated: '', scope: 'mine', labels: [], hidden: false, archived: false, pinnedOnly: false, holding: false });
		panelOpen = false;
	}

	// ---- Label filter (IMM-3302): the labels of the projects the listed sessions are of, ticked to show only sessions with any ----
	const labelChoices = $derived.by(() => {
		if (!labels) return [];
		const here = new Set(rows.map((r) => r.project.id));
		const names = new Map(rows.map((r) => [r.project.id, r.project.name] as const));
		const all = labels.all.filter((l) => here.has(l.project_id));
		const several = new Set(all.map((l) => l.project_id)).size > 1;
		return all.map((l) => ({ id: l.id, name: l.name, color: l.color, project: several ? (names.get(l.project_id) ?? '') : '' }));
	});
	function toggleLabel(id: string, on: boolean) {
		go({ labels: on ? [...filters.labels.filter((x) => x !== id), id] : filters.labels.filter((x) => x !== id) });
	}

	// ---- View options ----
	// A top-layer popover (IMM-3497 follow-up): the row's clip-path cannot cut it.
	const view = new MenuButton({
		popover: true,
		closeOnScroll: true,
		closeOnResize: true,
		place: (menu, trigger) => {
			showInTopLayer(menu);
			anchorBelow(menu, trigger);
		}
	});
	function chooseSort(s: SessionSort) {
		sessionSort.choose(s);
		go({ sort: s });
	}
	function toggleSelect() {
		view.close(true);
		selection.toggle();
	}

	// ---- Select items ----
	const reasonFor = (s: DashboardSession) => rowReason(perms, s);
	const pickable = $derived(shown.filter((s) => !reasonFor(s)));
	const chosen = $derived(pickable.filter((s) => selection.picked[s.id]));
	const allPicked = $derived(pickable.length > 0 && chosen.length === pickable.length);
	// A pick the filters have since hidden is dropped: a bulk action never reaches a row the list does not show.
	$effect(() => {
		const ids = shown.map((s) => s.id);
		untrack(() => selection.prune(ids));
	});
	/** After a run: the rows it dealt with leave the selection; refused and failed ones stay, to try again. */
	function finished(outcomes: RowOutcome[]) {
		for (const o of outcomes) if (o.kind === 'ok' || o.kind === 'ended') selection.pick(o.id, false);
		onbulkdone?.();
	}
</script>

<div class="head" data-testid="sessions-pane-header">
	<div class="bar" class:searching>
		<label class="search">
			<span class="visually-hidden">Search sessions</span>
			<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true" focusable="false"><circle cx="11" cy="11" r="7" /><path d="M20 20l-3.5-3.5" /></svg>
			<input bind:this={searchEl} type="search" placeholder="Search..." autocomplete="off" value={text} oninput={(e) => onSearch(e.currentTarget.value)} onfocus={() => (searching = true)} onblur={() => (searching = false)} onkeydown={onSearchKey} />
			{#if searching || text !== ''}
				<!-- mousedown is held so the field keeps focus until the click, and the tools do not step back in under the pointer. -->
				<button type="button" class="cancel" aria-label="Cancel search" title="Cancel search" data-testid="search-cancel" onmousedown={(e) => e.preventDefault()} onclick={() => cancelSearch()}>
					<svg viewBox="0 0 10 10" width="10" height="10" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true" focusable="false"><path d="M2 2l6 6M8 2l-6 6" /></svg>
				</button>
			{/if}
		</label>

		<div class="tools" data-testid="header-tools">
		<NewMenu {runnable} initialProject={projectID} />

		<button type="button" class="icon" aria-label="Go to..." aria-haspopup="dialog" aria-keyshortcuts={isMacPlatform() ? 'Meta+K' : 'Control+K'} title={isMacPlatform() ? 'Go to... (Cmd+K)' : 'Go to... (Ctrl+K)'} data-testid="go-to" onclick={() => openGoTo()}>
			<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS['Go to']}</svg>
		</button>

		{#if me}<NotificationsBell />{/if}
		<div class="filter" class:active={count > 0}>
			<button
				type="button"
				class="toggle"
				aria-expanded={panelOpen}
				aria-controls="{uid}-panel"
				aria-label={count === 0 ? 'Filters' : `Filters, ${count} active`}
				title="Filters"
				onclick={() => (panelOpen = !panelOpen)}
			>
				<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M3 5h18l-7 8v6l-4 2v-8z" /></svg>
				{#if count > 0}<span class="n" data-testid="filter-count">{count}</span>{/if}
			</button>
			{#if count > 0}
				<button type="button" class="clear" aria-label="Clear filters" title="Clear filters" onclick={clearFilters}>
					<svg viewBox="0 0 10 10" width="10" height="10" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true"><path d="M2 2l6 6M8 2l-6 6" /></svg>
				</button>
			{/if}
		</div>

		<div class="viewwrap">
			<button
				type="button"
				class="icon"
				bind:this={view.trigger}
				aria-haspopup="menu"
				aria-expanded={view.open}
				aria-controls="{uid}-view"
				aria-label="View options"
				title="Sort and view options"
				onclick={(e) => view.toggle('first', e.currentTarget)}
				onkeydown={(e) => view.onTriggerKey(e)}
			>
				<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M7 4v16M7 20l-3-3M7 20l3-3M17 20V4M17 4l-3 3M17 4l3 3" /></svg>
			</button>
			{#if view.open}
				<div bind:this={view.menu} class="menu" popover="manual" id="{uid}-view" role="menu" tabindex="-1" aria-label="View options" onkeydown={view.onMenuKey}>
					<p class="mh" aria-hidden="true">Sort by</p>
					{#each SESSION_SORTS as s (s)}
						<button type="button" role="menuitemradio" aria-checked={s === sort} onclick={() => chooseSort(s)}><span class="tick" aria-hidden="true">{s === sort ? '✓' : ''}</span>{SESSION_SORT_LABELS[s]}</button>
					{/each}
					<hr />
					<p class="mh" aria-hidden="true">Show on each row</p>
					{#each ROW_FIELDS as f (f)}
						<button type="button" role="menuitemcheckbox" aria-checked={sessionViewOptions.has(f)} onclick={() => sessionViewOptions.toggle(f)}><span class="tick" aria-hidden="true">{sessionViewOptions.has(f) ? '✓' : ''}</span>{ROW_FIELD_LABELS[f]}</button>
					{/each}
					<hr />
					<button type="button" role="menuitemcheckbox" aria-checked={sessionViewOptions.groupByDate()} onclick={() => sessionViewOptions.toggleGroupByDate()}><span class="tick" aria-hidden="true">{sessionViewOptions.groupByDate() ? '✓' : ''}</span>Group by date</button>
					<hr />
					<button type="button" role="menuitemcheckbox" aria-checked={selection.on} onclick={toggleSelect}><span class="tick" aria-hidden="true">{selection.on ? '✓' : ''}</span>Select items</button>
				</div>
			{/if}
		</div>

		<a class="icon" href={settingsHref} aria-label="Settings" title="Settings">
			<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS.Settings}</svg>
		</a>
		{#if me}<AvatarPopout {me} placement="below" />{/if}
		</div>
	</div>

	{#if holding > 0 || filters.holding}
		<!-- IMM-3640: the idle sessions that still hold a harness pod; pressed, the list shows only them. -->
		<div class="podchip"><button type="button" aria-pressed={filters.holding} title="Idle sessions that still hold a harness pod (5Gi each). Press to list them." data-testid="holding-chip" onclick={() => go({ holding: !filters.holding })}>
			<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M12 3l8 4.5v9L12 21l-8-4.5v-9zM12 12l8-4.5M12 12v9M12 12L4 7.5" /></svg>
			{holding} holding {holding === 1 ? 'pod' : 'pods'}
		</button></div>
	{/if}

	{#if panelOpen}
		<div class="panel" id="{uid}-panel" role="group" aria-label="Filters">
			<!-- Scope (IMM-2947): whose sessions the list reads. Mine is the default and is not in the URL. -->
			<div class="scope" role="radiogroup" aria-label="Whose sessions">
				<button type="button" role="radio" aria-checked={filters.scope === 'mine'} onclick={() => chooseScope('mine')}>Mine</button>
				<button type="button" role="radio" aria-checked={filters.scope === 'all'} onclick={() => chooseScope('all')}>Everyone I can see</button>
			</div>
			<TupleFilter {tuples} fields={panelFields} values={valuesFor} onchange={changeTuples} />
			<!-- IMM-3327: Hide and Archive take a row out of the list; these bring them back, with Unhide and Unarchive on their menus. -->
			<div class="showfilter" role="group" aria-label="Hidden, archived and pinned" data-testid="show-filter">
				<label class="lopt"><input type="checkbox" checked={filters.hidden} onchange={(e) => go({ hidden: e.currentTarget.checked })} /><span class="lname">Show hidden</span></label>
				<label class="lopt"><input type="checkbox" checked={filters.archived} onchange={(e) => go({ archived: e.currentTarget.checked })} /><span class="lname">Show archived</span></label>
				<label class="lopt"><input type="checkbox" checked={filters.pinnedOnly} onchange={(e) => go({ pinnedOnly: e.currentTarget.checked })} /><span class="lname">Hide unpinned</span></label>
			</div>
			{#if labelChoices.length > 0 || filters.labels.length > 0}
				<div class="labelfilter" role="group" aria-label="Labels" data-testid="label-filter">
					<p class="mh">Labels</p>
					{#each labelChoices as l (l.id)}
						<label class="lopt">
							<input type="checkbox" checked={filters.labels.includes(l.id)} onchange={(e) => toggleLabel(l.id, e.currentTarget.checked)} />
							<span class="dot" data-tone={l.color} aria-hidden="true"></span>
							<span class="lname">{l.name}</span>
							{#if l.project}<span class="lproj">{l.project}</span>{/if}
						</label>
					{/each}
				</div>
			{/if}
		</div>
	{/if}

	{#if selection.on}
		<div class="bulk" role="group" aria-label="Select sessions">
			<label class="all">
				<input
					type="checkbox"
					checked={allPicked}
					indeterminate={chosen.length > 0 && !allPicked}
					disabled={pickable.length === 0}
					aria-label="Select all {pickable.length} shown sessions"
					onchange={(e) => selection.pickAll(pickable.map((s) => s.id), e.currentTarget.checked)}
				/>
			</label>
			<span class="selected" aria-live="polite" data-testid="selected-count">{chosen.length === 0 ? 'None selected' : `${chosen.length} selected`}</span>
			<BulkActions rows={chosen} {perms} {labels} onfinished={finished} />
			<button type="button" class="done" onclick={() => selection.toggle()}>Done</button>
		</div>
	{/if}
</div>

<style>
	.head {
		position: relative;
		padding: 0.5rem 0.75rem;
		border-bottom: 1px solid var(--divider);
	}

	/* IMM-3497: one row that never wraps; whatever does not fit is cropped at the pane's edge (clipped, nothing paints past
	   the divider). The search gives way first (min-width 0), then the tools are cut from the right, so the order of the
	   tools in the markup is the order they survive in: New, Go to, Notifications, Filters, View options, Settings, Avatar. */
	.bar {
		display: flex;
		flex-wrap: nowrap;
		align-items: center;
		gap: 0.25rem;
		min-width: 0;
		/* A horizontal-only clip: overflow would also cut off the menus that open below the row. */
		clip-path: inset(-100vmax 0 -100vmax 0);
	}

	.podchip {
		margin-top: 0.35rem;
	}

	.podchip button {
		display: inline-flex;
		align-items: center;
		gap: 0.35rem;
		min-height: var(--control-h);
		padding: 0 var(--control-pad-x);
		border: var(--edge-control) solid var(--border);
		border-radius: 999px;
		background: none;
		color: var(--ink);
		font: inherit;
		cursor: pointer;
	}

	.podchip button[aria-pressed='true'] {
		border-color: var(--pip-ready);
		background: var(--surface-2, var(--page));
	}

	.search {
		flex: 1 1 auto;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 0.4rem;
		min-height: var(--control-h);
		padding: 0 var(--control-pad-x);
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
		color: var(--ink-dim);
	}

	.search input {
		flex: 1 1 auto;
		min-width: 0;
		/* The label draws the box: the field adds no height or padding of its own. */
		min-height: calc(var(--control-h) - 2 * var(--edge-control));
		padding: 0;
		font: inherit;
		color: var(--ink);
		background: transparent;
		border: 0;
		outline: none;
	}

	.search .cancel {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: calc(var(--control-h) - 2 * var(--edge-control));
		min-height: calc(var(--control-h) - 2 * var(--edge-control));
		margin-right: calc(-1 * var(--control-pad-x) / 2);
		padding: 0;
		color: var(--ink-dim);
		background: none;
		border: 0;
		border-radius: 0.35rem;
		cursor: pointer;
	}

	.search:focus-within {
		border-color: var(--accent);
	}

	.tools {
		flex: none;
		display: flex;
		align-items: center;
		gap: 0.25rem;
		max-width: 20rem;
		opacity: 1;
		transition:
			max-width 0.2s ease-in-out,
			opacity 0.15s ease-in-out,
			visibility 0s linear 0s;
	}

	/* The search has focus: the buttons shrink away and leave the tab order (visibility), the field takes the row. */
	.searching .tools {
		max-width: 0;
		overflow: hidden;
		opacity: 0;
		visibility: hidden;
		transition:
			max-width 0.2s ease-in-out,
			opacity 0.15s ease-in-out,
			visibility 0s linear 0.2s;
	}

	.searching .search {
		border-color: var(--accent);
	}

	@media (prefers-reduced-motion: reduce) {
		.tools,
		.searching .tools {
			transition: none;
		}
	}

	.filter {
		flex: none;
		display: inline-flex;
		align-items: center;
		border-radius: 0.35rem;
	}

	.filter.active {
		background: var(--selected);
		box-shadow: inset 0 0 0 var(--edge-control) var(--accent);
	}

	.toggle,
	.clear,
	.icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 0.25rem;
		min-width: var(--control-h);
		min-height: var(--control-h);
		padding: 0;
		font: inherit;
		color: var(--ink-dim);
		background: none;
		border: 0;
		border-radius: 0.35rem;
		cursor: pointer;
	}

	.toggle .n {
		font-size: 0.8rem;
		font-weight: 700;
		color: var(--ink);
	}

	.toggle:has(.n) {
		padding: 0 0 0 0.5rem;
		min-width: 0;
	}

	.clear {
		min-width: var(--control-h);
	}

	.viewwrap {
		position: relative;
		flex: none;
	}

	.menu {
		position: fixed;
		inset: auto;
		margin: 0;
		display: grid;
		min-width: 13rem;
		padding: 0.25rem;
		color: var(--ink);
		background: var(--page);
		border: 1px solid var(--border);
		border-radius: 0.5rem;
		box-shadow: 0 6px 20px var(--shadow);
	}

	.menu:not(:popover-open) {
		display: none;
	}

	.menu button {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		min-height: var(--row-h);
		padding: var(--row-pad-y) var(--row-pad-x);
		font: inherit;
		text-align: left;
		color: inherit;
		background: none;
		border: 0;
		border-radius: 0.35rem;
		cursor: pointer;
	}

	.menu button:hover,
	.menu button:focus-visible {
		background: var(--selected);
	}

	.menu hr {
		width: 100%;
		margin: 0.25rem 0;
		border: 0;
		border-top: 1px solid var(--divider);
	}

	.mh {
		margin: 0.25rem 0.6rem;
		font-size: 0.75rem;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-dim);
	}

	.tick {
		display: inline-block;
		width: 1rem;
		color: var(--accent-text, var(--accent));
	}

	.panel {
		position: relative;
		margin-top: 0.5rem;
	}

	/* The panel's chips and Add filter are one compact control high, as everything in the pane is (IMM-3352). */
	.panel :global(.tuple button),
	.panel :global(.add) {
		min-height: var(--control-h);
	}

	/* The label filter (IMM-3302): one tickable line per label, one compact row each (IMM-3352). */
	.labelfilter,
	.showfilter {
		display: grid;
		margin-top: 0.5rem;
	}

	.labelfilter .mh {
		margin: 0.25rem 0;
	}

	.lopt {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		min-height: var(--row-h);
		cursor: pointer;
	}

	.lopt input {
		width: 1.1rem;
		height: 1.1rem;
	}

	.dot {
		flex: none;
		width: 0.75rem;
		height: 0.75rem;
		border-radius: 50%;
		background: var(--tone-gray);
	}

	.dot[data-tone='blue'] { background: var(--tone-blue); }
	.dot[data-tone='green'] { background: var(--tone-green); }
	.dot[data-tone='amber'] { background: var(--tone-amber); }
	.dot[data-tone='purple'] { background: var(--tone-purple); }
	.dot[data-tone='teal'] { background: var(--tone-teal); }
	.dot[data-tone='pink'] { background: var(--tone-pink); }
	.dot[data-tone='red'] { background: var(--tone-red); }
	.dot[data-tone='orange'] { background: var(--tone-orange); }

	.lname {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.lproj {
		font-size: var(--text-s, 0.85rem);
		color: var(--ink-dim);
	}

	.scope {
		display: flex;
		margin-bottom: 0.5rem;
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
		overflow: hidden;
	}

	.scope button {
		flex: 1 1 0;
		min-height: var(--touch, 44px);
		padding: 0 0.5rem;
		font: inherit;
		color: var(--ink-dim);
		background: none;
		border: 0;
		cursor: pointer;
	}

	.scope button[aria-checked='true'] {
		color: var(--ink);
		background: var(--selected);
		box-shadow: inset 0 0 0 var(--edge-control) var(--accent);
	}

	.bulk {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
		margin-top: 0.5rem;
	}

	.all {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--touch, 44px);
		min-height: var(--touch, 44px);
	}

	.selected {
		font-size: var(--text-s, 0.85rem);
		color: var(--ink-dim);
	}

	.done {
		margin-left: auto;
		min-height: var(--touch, 44px);
		padding: 0 0.8rem;
		font: inherit;
		color: inherit;
		background: transparent;
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
		cursor: pointer;
	}
</style>

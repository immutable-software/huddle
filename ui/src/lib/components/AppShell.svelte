<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import { page } from '$app/state';
	import * as navigation from '$app/navigation';
	import { isSettingsPath, openSessionName, settingsChrome, trackNavigation } from '$lib/settingsExit.svelte';
	import SettingsBar from './SettingsBar.svelte';
	import { isGlobalAdmin, type Me } from '$lib/api';
	import { leftPane } from '$lib/leftPane.svelte';
	import { narrow } from '$lib/narrow.svelte';
	import { orgSelection } from '$lib/orgSelection.svelte';
	import { RAIL_WIDTH, shell } from '$lib/shell.svelte';
	import { barTitle } from '$lib/barTitle.svelte';
	import SideMenuIcon from './SideMenuIcon.svelte';
	import ShellServices from './ShellServices.svelte';
	import ShellNav from './ShellNav.svelte';
	import ShellFooter from './ShellFooter.svelte';
	import ShellRail from './ShellRail.svelte';
	import AccountCorner from './AccountCorner.svelte';
	import NotificationsBell from './NotificationsBell.svelte';

	/**
	 * The app shell (IMM-2938): a left pane and a main pane with a draggable divider between them.
	 *
	 * - The left pane holds whatever a page registers with `<LeftPane>` (lib/leftPane.svelte.ts), or the plain
	 *   navigation list until then, and the footer under it (avatar, settings, go to). The sessions pane's header holds
	 *   the avatar, settings and go to, so it has no footer (IMM-3307, IMM-3325).
	 * - The divider resizes the pane: 420px by default, 560px at most; dragged below 240px the pane snaps to a rail
	 *   (New at the top, settings and the avatar at the bottom), and the handle on the pane's edge, or the arrow keys,
	 *   collapses or opens it. The layout is kept per browser.
	 * - At phone width (760px, narrow.svelte.ts) one pane shows at a time, `shell.pane`, chosen with
	 *   `shell.showPane('left' | 'main')`. The main pane has a bar with a Menu button back to the left pane.
	 *
	 * Both panes stay mounted whichever shows (the other is `hidden`), so a page keeps its state while the list is open.
	 */
	let { children }: { children: Snippet } = $props();

	// IMM-3618: entering Settings records where from (per tab), leaving it forgets that.
	// (Guarded: a test's stand-in for the router may not offer the hook.)
	try {
		navigation.beforeNavigate((nav) => trackNavigation(nav.from?.url ?? null, nav.to?.url ?? null, typeof window === 'undefined' ? 0 : window.scrollY, openSessionName.current));
	} catch {
		// No router, nothing to track.
	}
	// A note owed after Close (a change that needs a session restart), shown on the page it lands on, then dropped.
	let note = $state('');
	$effect(() => {
		const text = settingsChrome.restartNote;
		if (!text || isSettings) return;
		note = text;
		settingsChrome.restartNote = '';
		const t = setTimeout(() => (note = ''), 8000);
		return () => clearTimeout(t);
	});

	let me = $state<Me | null>(null);
	const phone = $derived(narrow.current);
	const isSettings = $derived(isSettingsPath(page.url.pathname));
	const settingsBar = $derived(isSettings && settingsChrome.crumbs !== null);
	const railed = $derived(!phone && shell.collapsed);
	// Home (/) caps its content at --session-max-width, aligned left beside the side menu (IMM-3496, was IMM-3357).
	const home = $derived(page.url.pathname === '/');
	// A signed-out visitor at / sees the sign-in page full-page (IMM-3615): no side menu, rail, handle or account corner.
	// The services below still run, they are what finds out nobody is signed in.
	const bare = $derived(home && orgSelection.noUser === 'signed-out');
	// The gear opens the Settings section (IMM-2941) for a global Admin, the only person it admits. Everyone else's
	// settings are their own appearance, Account > Appearance, so the gear never leads to a page that refuses them.
	const settingsHref = $derived(isGlobalAdmin(me) ? '/settings' : '/account/appearance');
	const entry = $derived(leftPane.current);
	// A pane whose header holds the gear, the avatar and go to (the sessions pane, IMM-3306) has no footer (IMM-3307, IMM-3325).
	const headerHasAccount = $derived(entry?.headerHasAccount ?? false);
	const titleContent = $derived(barTitle.current);
	const backButton = $derived(barTitle.back);

	// Focus follows the control the person used (IMM-3065): opening the menu moves it to the close control, closing puts it
	// back on the opener. Set only by those paths, so the shell's own flips (the first paint, a followed link) leave it alone.
	// IMM-3445: a phone has no control that closes the menu. Opening it moves focus to its first control, and closing (Escape)
	// puts it back on the opener.
	let opener = $state<HTMLButtonElement>();
	let leftEl = $state<HTMLElement>();
	let focusNext: 'opener' | 'menu' | null = null;
	function openMenu() {
		focusNext = 'menu';
		shell.showPane('left');
	}
	function closeMenu() {
		focusNext = 'opener';
		shell.showPane('main');
	}
	$effect(() => {
		const pane = shell.pane;
		const want = focusNext;
		if (!want) return;
		focusNext = null;
		queueMicrotask(() => {
			// Never a text field (IMM-3614): focusing the search brings up a phone's keyboard. The first link or button, else the pane.
			if (pane === 'left') (leftEl?.querySelector<HTMLElement>('a[href], button, [tabindex="0"]') ?? leftEl)?.focus();
			else opener?.focus();
		});
	});

	onMount(() => {
		shell.load();
		const stop = narrow.watch();
		// A phone lands on the list first, at the bare Sessions address; a link to anything else (a session, a form, a
		// page) opens that page.
		shell.showPane(narrow.current && page.url.pathname === '/' && page.url.search === '' ? 'left' : 'main');
		return stop;
	});

	// Following a link on a phone shows the page it leads to: a new path, or another session. Not any change of the
	// query, so a filter kept in the URL by the left pane's own list does not eject the person from it. And a page's own
	// showPane wins: the flip waits a microtask and yields if showPane was called meanwhile (a page that redirects
	// and then shows the list). The bare `/` redirects (routes/+page.svelte), so a phone that lands there ends on the
	// main pane unless the page that owns the list calls showPane('left') after the redirect.
	let seenKey: string | null = null;
	$effect(() => {
		const key = `${page.url.pathname}\n${page.url.searchParams.get('session') ?? ''}`;
		const was = seenKey;
		seenKey = key;
		if (was === null || was === key) return;
		const seen = shell.paneCalls;
		queueMicrotask(() => {
			if (shell.paneCalls === seen && narrow.current) shell.showPane('main');
		});
	});
	function onLeftClick(e: MouseEvent) {
		// The same link again leaves the URL as it is, so the URL effect above would not fire for it.
		// A click a row took for itself (Select items ticks it, preventDefault) is not a visit.
		if (e.defaultPrevented) return;
		if (phone && (e.target as HTMLElement | null)?.closest('a[href]')) shell.showPane('main');
	}
	function onLeftKey(e: KeyboardEvent) {
		if (phone && e.key === 'Escape' && !e.defaultPrevented) {
			e.preventDefault();
			closeMenu();
		}
	}

	// ---- The divider ----
	let drag: { x: number; w: number; collapsed: boolean; width: number } | null = null;
	let dragging = $state(false);
	function dragStart(e: PointerEvent) {
		// No native drag of a link or a text selection under the pointer, and the pointer stays on the divider.
		e.preventDefault();
		drag = { x: e.clientX, w: shell.paneWidth, collapsed: shell.collapsed, width: shell.width };
		dragging = true;
		(e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
	}
	// A cancelled pointer (the browser took it for something else) is not a drop: put the pane back as it was.
	// The phone bar is fixed (IMM-3680), so a spacer of its measured height keeps the page below it.
	let barHeight = $state(0);
	function dragAbort() {
		if (!drag) return;
		shell.restore(drag.width, drag.collapsed);
		drag = null;
		dragging = false;
	}
	function dragMove(e: PointerEvent) {
		if (drag) shell.preview(drag.w + e.clientX - drag.x);
	}
	function dragEnd(e: PointerEvent) {
		if (!drag) return;
		shell.set(drag.w + e.clientX - drag.x);
		drag = null;
		dragging = false;
	}
	function resizeKey(e: KeyboardEvent) {
		const step = e.shiftKey ? 48 : 16;
		if (e.key === 'ArrowRight') {
			// From the rail the first press opens the pane at the width it had.
			if (shell.collapsed) shell.expand();
			else shell.set(shell.effective + step);
		} else if (e.key === 'ArrowLeft') {
			if (!shell.collapsed) shell.set(shell.effective - step);
		} else if (e.key === 'Home') shell.collapse();
		else if (e.key === 'End') shell.set(shell.max);
		else return;
		e.preventDefault();
	}
</script>

{#snippet bell()}<NotificationsBell />{/snippet}

<svelte:window onresize={() => shell.resize()} />

<ShellServices bind:me />

{#if bare}
	{@render children()}
{:else}
<div class="shell" class:phone class:railed class:home class:dragging data-pane={shell.pane} style:--left-w="{shell.paneWidth}px">
	<!-- svelte-ignore a11y_no_noninteractive_element_interactions, a11y_click_events_have_key_events -->
	<aside bind:this={leftEl} class="left" tabindex="-1" aria-label={railed ? 'Sidebar (collapsed)' : (entry?.label ?? 'Sidebar')} data-testid="left-pane" hidden={phone && shell.pane !== 'left'} onclick={onLeftClick} onkeydown={onLeftKey}>
		{#if railed}
			<ShellRail {me} {settingsHref} />
		{:else}
			<div class="left-body" data-testid="left-body">
				{#if entry}{@render entry.content()}{:else}<ShellNav {me} />{/if}
			</div>
			<!-- Signed out there is nothing to open: no account, no settings, no go to. A pane whose header holds them draws no footer. -->
			{#if me && !headerHasAccount}<ShellFooter {me} {settingsHref} />{/if}
		{/if}
		{#if !phone}
			<!-- The handle on the pane's right edge, vertically centred: collapses the pane to the rail, or opens it again (IMM-3307). -->
			<button type="button" class="edge" aria-label={railed ? 'Expand menu' : 'Collapse menu'} title={railed ? 'Expand menu' : 'Collapse menu'} data-testid="shell-edge" onclick={() => (railed ? shell.expand() : shell.collapse())}>
				<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d={railed ? 'M9 6l6 6-6 6' : 'M15 6l-6 6 6 6'} /></svg>
			</button>
			<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
			<div
				class="divider"
				data-testid="shell-divider"
				role="separator"
				aria-orientation="vertical"
				aria-label="Resize the sidebar"
				aria-valuemin={RAIL_WIDTH}
				aria-valuemax={shell.max}
				aria-valuenow={shell.paneWidth}
				tabindex="0"
				onpointerdown={dragStart}
				onpointermove={dragMove}
				onpointerup={dragEnd}
				onpointercancel={dragAbort}
				onkeydown={resizeKey}
			></div>
		{/if}
	</aside>
	<div class="main" data-testid="main-pane" hidden={phone && shell.pane !== 'main'}>
		{#if phone}
			<div class="phone-bar" data-testid="phone-bar" bind:offsetHeight={barHeight}>
				<button type="button" class="menu-button" bind:this={opener} aria-label={backButton ? 'Back to sessions' : 'Open menu'} aria-expanded={shell.pane === 'left'} data-testid="shell-show-left" onclick={openMenu}>
					{#if backButton}
						<svg data-testid="back-icon" viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M15 5l-7 7 7 7" /></svg>
					{:else}
						<SideMenuIcon />
					{/if}
				</button>
				{#if settingsBar}<div class="phone-title" data-testid="phone-title"><SettingsBar userID={me?.id ?? ''} /></div>
				{:else if titleContent}<div class="phone-title" data-testid="phone-title">{@render titleContent()}</div>{:else}<span class="phone-title"></span>{/if}
				<!-- IMM-3446: the avatar ends the bar on every page, so it is right of the session bar's ... menu and at the top right of settings. -->
				{#if me}<AccountCorner {me} placement="below" before={bell} />{/if}
			</div>
		{/if}
		{#if phone}<div class="phone-bar-spacer" aria-hidden="true" style:height="{barHeight}px"></div>{/if}
		{#if settingsBar && !phone}<div class="settings-bar"><SettingsBar userID={me?.id ?? ''} /></div>{/if}
		<div class="content">
			{@render children()}
		</div>
	</div>
</div>
{/if}
{#if note}<p class="note" role="status" data-testid="settings-note">{note}</p>{/if}

<style>
	.settings-bar {
		padding: 0.25rem var(--space-l, 1rem);
		border-bottom: 1px solid var(--divider);
	}

	.note {
		position: fixed;
		bottom: 1rem;
		left: 50%;
		transform: translateX(-50%);
		z-index: 30;
		margin: 0;
		padding: 0.5rem 0.75rem;
		border-radius: var(--radius-xs);
		background: var(--ink);
		color: var(--page);
		font-size: 0.85rem;
	}

	[hidden] {
		display: none !important;
	}

	.shell {
		display: grid;
		grid-template-columns: var(--left-w) minmax(0, 1fr);
		min-height: 100vh;
	}

	/* The left pane is pinned to the viewport while the page scrolls past it (IMM-2550): a column of its content, which
	   scrolls inside itself, and the footer. */
	.left {
		position: sticky;
		top: 0;
		align-self: start;
		display: flex;
		flex-direction: column;
		height: 100dvh;
		min-width: 0;
		background: var(--page);
		border-right: 1px solid var(--divider);
	}

	.left-body {
		flex: 1 1 auto;
		min-height: 0;
		overflow-y: auto;
		overscroll-behavior: contain;
	}

	/* The drag handle: a strip over the pane's right edge, so the 1px border is the only thing drawn until it is used. */
	.divider {
		position: absolute;
		top: 0;
		right: -0.3rem;
		width: 0.6rem;
		height: 100%;
		z-index: 10;
		cursor: col-resize;
		touch-action: none;
		user-select: none;
		-webkit-user-drag: none;
	}

	/* The collapse and expand handle: a small pill straddling the right edge, at the middle of the pane's height. */
	.edge {
		position: absolute;
		top: 50%;
		right: -0.6rem;
		z-index: 11;
		transform: translateY(-50%);
		display: flex;
		align-items: center;
		justify-content: center;
		width: 1.2rem;
		height: 2.5rem;
		padding: 0;
		border: 1px solid var(--divider);
		border-radius: 999px;
		background: var(--page);
		color: inherit;
		cursor: pointer;
	}

	.edge:hover,
	.edge:focus-visible {
		background: var(--hover);
	}

	/* While the divider is dragged nothing under the pointer is selected or starts a native drag. */
	.shell.dragging {
		user-select: none;
		cursor: col-resize;
	}

	.shell.dragging :global(a),
	.shell.dragging :global(img) {
		-webkit-user-drag: none;
	}

	.divider:hover,
	.divider:focus-visible {
		background: color-mix(in srgb, var(--accent) 45%, transparent);
	}

	.main {
		min-width: 0;
	}

	/* Home (IMM-3496): the left track is exactly the dragged width and the main track is 1fr (the .shell rule above), so
	   the divider moves the pane at every window width. The main pane's content stops at --session-max-width and sits at
	   the LEFT, next to the side menu; the space beyond it is empty, on the right.
	   A FUTURE RIGHT COLUMN goes there: .main is a two-track grid here, the capped column (track 1, holding .content: the
	   stream, the sticky composer, the jump button and the glass title bar all span only it) and a flexible track 2 that
	   is empty today. Render the column as a second child of .main (an <aside> after .content, grid-column: 2); no
	   change to the shell grid or to the pages is needed. Phone: untouched (not a grid, the pane is one column). */
	.shell.home:not(.phone) .main {
		display: grid;
		grid-template-columns: minmax(0, var(--session-max-width)) minmax(0, 1fr);
	}

	.shell.home:not(.phone) .main > .content {
		grid-column: 1;
	}

	/* The stream's quiet wallpaper where the palette has one (IMM-3486): a background shorthand, `none` by default. */
	.shell.home .main {
		background: var(--wallpaper);
	}

	/* Phone width (760px, narrow.svelte.ts): one pane at a time. */
	.shell.phone {
		display: block;
		/* The bar's height, for the sticky rows stacked below it: the touch-sized button, the padding and the border.
		   The Sessions page measures the real bar and overwrites this (--menu-bar). */
		--menu-bar: calc(var(--touch) + 0.5rem + 1px);
	}

	.shell.phone .left {
		position: static;
		height: 100dvh;
		border-right: 0;
	}

	.shell.phone .phone-bar {
		/* Pinned to the top while the page scrolls, so the way back to the list is in reach (IMM-2589). Fixed, not sticky
		   (IMM-3680): Android Chrome resizes the viewport when its address bar collapses, and a sticky bar left its
		   containing block then; a fixed one follows the viewport. .phone-bar-spacer holds its place in the flow. */
		position: fixed;
		top: 0;
		left: 0;
		right: 0;
		z-index: 9;
		display: flex;
		align-items: center;
		gap: 0.25rem;
		padding: 0.25rem 0.5rem;
		/* Glass where the palette has it (IMM-3486); the app.css defaults are --page, no filter and the divider. */
		background: var(--glass);
		-webkit-backdrop-filter: var(--glass-blur);
		backdrop-filter: var(--glass-blur);
		border-bottom: 1px solid var(--glass-edge);
	}

	.phone-bar-spacer {
		flex: none;
	}

	/* The glass (IMM-3486): where backdrop-filter is not supported, or reduced transparency is asked for, the bar takes
	   the palette's solid fill. With the app.css defaults both are --page and the filter is none. */
	@supports not ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px))) {
		.shell.phone .phone-bar {
			background: var(--glass-solid);
		}
	}
	@media (prefers-reduced-transparency: reduce) {
		.shell.phone .phone-bar {
			background: var(--glass-solid);
			-webkit-backdrop-filter: none;
			backdrop-filter: none;
		}
	}

	/* The page's title shares the bar's row with the button and takes the rest of it (IMM-3065); a long one is cut. */
	.phone-title {
		flex: 1 1 0;
		min-width: 0;
	}

	.menu-button {
		flex: none;
		display: flex;
		align-items: center;
		justify-content: center;
		min-width: var(--touch);
		min-height: var(--touch);
		padding: 0 0.5rem;
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}
</style>

<script lang="ts">
	import { onDestroy, setContext, type Snippet } from 'svelte';
	import { MenuButton } from '$lib/menuButton.svelte';
	import { ROW_MENU_KEY, type RowAction, type RowMenuOpener } from '$lib/components/rowActions';

	/**
	 * The context menu of a session row (IMM-3128, slice of IMM-3288). It wraps the row and opens on a right-click, on a
	 * long press on touch (about 500 ms; the click that follows it does not open the row), and on the Menu key or
	 * Shift+F10 on a focused row. The menu lists `actions`, the same array the hover toolbar shows (rowActions.ts: Pin
	 * and Unpin, IMM-3300, is one more entry). Arrow keys, Home and End move between the items, Esc closes and focus
	 * returns to the row; it opens at the pointer, or at the row for the keyboard, clamped into the viewport.
	 */
	let {
		actions,
		label = '',
		children
	}: {
		actions: readonly RowAction[];
		/** The session's name, which names the menu. */
		label?: string;
		children: Snippet;
	} = $props();

	/** How long a touch is held to count as a long press, and how far it may wander. */
	const LONG_PRESS_MS = 500;
	const SLOP = 10;
	const MARGIN = 8;
	/** The menu's min-width (12rem), to right-align it under the More button. */
	const MENU_W = 192;

	let host = $state<HTMLElement>();
	let at = { x: 0, y: 0 };
	let timer: ReturnType<typeof setTimeout> | undefined;
	let start = { x: 0, y: 0 };
	let swallow = false;

	const mb = new MenuButton({
		popover: true,
		closeOnScroll: true,
		closeOnResize: true,
		// Placed through the CSSOM, not a style attribute (the app's style-src is self).
		place: (menu) => {
			const r = menu.getBoundingClientRect();
			const left = Math.max(MARGIN, Math.min(at.x, window.innerWidth - r.width - MARGIN));
			const top = Math.max(MARGIN, Math.min(at.y, window.innerHeight - r.height - MARGIN));
			menu.style.setProperty('left', `${Math.round(left)}px`);
			menu.style.setProperty('top', `${Math.round(top)}px`);
		}
	});

	/** The element that had focus (the row's link) is where Esc returns to; a pointer open names the row's first item. */
	function rowItem(): HTMLElement | null {
		const active = document.activeElement;
		if (active instanceof HTMLElement && host?.contains(active)) return active;
		return host?.querySelector<HTMLElement>('[data-acc-item]') ?? null;
	}

	function openAt(x: number, y: number) {
		if (actions.length === 0) return;
		at = { x, y };
		void mb.show('first', rowItem());
	}

	/** The More button of the hover toolbar (IMM-3338): the menu opens under it and Esc returns focus to it. */
	const fromButton: RowMenuOpener = {
		toggle(button) {
			if (actions.length === 0) return;
			if (mb.open) {
				mb.close(false);
				return;
			}
			const r = button.getBoundingClientRect();
			at = { x: r.right - MENU_W, y: r.bottom };
			void mb.show('first', button);
		},
		get open() {
			return mb.open;
		}
	};
	setContext(ROW_MENU_KEY, fromButton);

	function contextmenu(e: MouseEvent) {
		if (actions.length === 0) return;
		e.preventDefault();
		// A keyboard-made contextmenu event carries no position (0, 0) and the focused row's corner is used.
		if (e.button === 0 && e.clientX === 0 && e.clientY === 0) openFromRow();
		else openAt(e.clientX, e.clientY);
	}

	function openFromRow() {
		const r = (rowItem() ?? host)?.getBoundingClientRect();
		openAt(r ? r.left + MARGIN : MARGIN, r ? r.bottom : MARGIN);
	}

	function keydown(e: KeyboardEvent) {
		if (mb.open || actions.length === 0) return;
		// Only a row, not a button or field inside it, takes the menu key.
		if (!(e.target instanceof HTMLElement) || !e.target.matches('[data-acc-item]')) return;
		if (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) {
			e.preventDefault();
			openFromRow();
		}
	}

	function clear() {
		clearTimeout(timer);
		timer = undefined;
	}
	function pointerdown(e: PointerEvent) {
		swallow = false;
		if (e.pointerType !== 'touch' || actions.length === 0) return;
		start = { x: e.clientX, y: e.clientY };
		clear();
		timer = setTimeout(() => {
			timer = undefined;
			swallow = true;
			openAt(start.x, start.y);
		}, LONG_PRESS_MS);
	}
	function pointermove(e: PointerEvent) {
		if (timer && Math.hypot(e.clientX - start.x, e.clientY - start.y) > SLOP) clear();
	}
	/** The click that ends a long press must not open the row. */
	function clickcapture(e: MouseEvent) {
		if (!swallow) return;
		swallow = false;
		e.preventDefault();
		e.stopPropagation();
	}

	function pick(a: RowAction) {
		mb.close(true);
		void a.run();
	}

	onDestroy(clear);
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="rowmenu" bind:this={host} role="presentation" oncontextmenu={contextmenu} onkeydown={keydown} onpointerdown={pointerdown} onpointermove={pointermove} onpointerup={clear} onpointercancel={clear} onclickcapture={clickcapture}>
	{@render children()}
	{#if mb.open}
		<div bind:this={mb.menu} class="menu" popover="manual" role="menu" aria-label={label ? `Actions for ${label}` : 'Session actions'} tabindex="-1" data-testid="row-menu" onkeydown={mb.onMenuKey}>
			{#each actions as a (a.id)}
				<button type="button" role="menuitem" class="item" class:danger={a.danger} data-testid="row-menu-{a.id}" onclick={() => pick(a)}>{a.label}</button>
			{/each}
		</div>
	{/if}
</div>

<style>
	/* The wrapper adds no box: the row lays out as it did. */
	.rowmenu {
		display: contents;
	}

	.menu {
		position: fixed;
		inset: auto;
		margin: 0;
		min-width: 12rem;
		display: grid;
		padding: 0.25rem;
		border: var(--edge-width) solid var(--border);
		border-radius: var(--radius-s);
		background: var(--surface-raised);
		color: var(--ink);
		box-shadow: var(--shadow-card);
		z-index: 40;
	}

	.item {
		display: flex;
		align-items: center;
		font: inherit;
		text-align: left;
		min-height: var(--touch, 44px);
		padding: 0 0.6rem;
		border: 0;
		border-radius: var(--radius-s);
		background: none;
		color: inherit;
		cursor: pointer;
	}

	.item:hover,
	.item:focus-visible {
		background: var(--selected);
	}

	.item.danger {
		color: var(--red);
	}
</style>

<script lang="ts">
	import { getContext, onMount } from 'svelte';
	import { narrow } from '$lib/narrow.svelte';
	import { ROW_ICONS, ROW_MENU_KEY, type RowAction, type RowMenuOpener } from '$lib/components/rowActions';

	/**
	 * The hover toolbar of a session row (IMM-3128, slice of IMM-3288): quick-action icon buttons at the row's right
	 * edge, shown while the row is hovered or has keyboard focus (`data-shown`) and hidden again on leave. They overlay
	 * the row's text and do not reflow it; the chips (RowChips `offset`) move left to make room. Desktop only: a phone
	 * and any touch device (no hover) get the context menu's long press instead. Reduced motion: no fade. `actions`
	 * is the shared array (rowActions.ts) the context menu reads too; only entries with `toolbar` show here.
	 */
	let {
		actions,
		mobile = narrow.current,
		label = ''
	}: {
		actions: readonly RowAction[];
		/** Phone layout: no toolbar. Follows the window by default. */
		mobile?: boolean;
		/** The session's name, which names the group. */
		label?: string;
	} = $props();

	const quick = $derived(actions.filter((a) => a.toolbar));
	// More (IMM-3338): the other actions are in the row's menu, which this button opens (RowMenu provides the opener).
	const menu = getContext<RowMenuOpener | undefined>(ROW_MENU_KEY);
	const hasMore = $derived(!!menu && actions.some((a) => !a.toolbar));
	let more = $state<HTMLButtonElement>();
	function openMore() {
		if (more) menu?.toggle(more);
	}
	// Enter and Space click the button; ArrowDown (and ArrowUp) open it too.
	function moreKey(e: KeyboardEvent) {
		if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
			e.preventDefault();
			if (!menu?.open) openMore();
		}
	}
	let root = $state<HTMLElement>();
	let shown = $state(false);

	// The row (or, standing alone, the toolbar) is what is hovered or focused. A mouse click focuses the row's button,
	// which must not keep the toolbar shown after the pointer leaves (IMM-3328): focus counts only when the last input
	// was not a pointer press, so the keyboard (Tab) shows it and a click does not.
	onMount(() => {
		const host = (root?.closest('[data-testid="session-row"],[data-testid="workflow-run-row"]') as HTMLElement | null) ?? root;
		if (!host) return;
		let pointing = false;
		const press = () => (pointing = true);
		const key = () => (pointing = false);
		const enter = (e: PointerEvent) => {
			if (e.pointerType !== 'touch') shown = true;
		};
		const leave = (e: PointerEvent) => {
			if (e.pointerType !== 'touch' && (pointing || !host.contains(document.activeElement))) shown = false;
		};
		const focusIn = () => {
			if (!pointing) shown = true;
		};
		const focusOut = (e: FocusEvent) => {
			if (!host.contains(e.relatedTarget as Node | null) && !host.matches(':hover')) shown = false;
		};
		host.addEventListener('pointerdown', press);
		host.addEventListener('keydown', key);
		host.addEventListener('pointerenter', enter);
		host.addEventListener('pointerleave', leave);
		host.addEventListener('focusin', focusIn);
		host.addEventListener('focusout', focusOut);
		return () => {
			host.removeEventListener('pointerdown', press);
			host.removeEventListener('keydown', key);
			host.removeEventListener('pointerenter', enter);
			host.removeEventListener('pointerleave', leave);
			host.removeEventListener('focusin', focusIn);
			host.removeEventListener('focusout', focusOut);
		};
	});
</script>

{#if !mobile && (quick.length > 0 || hasMore)}
	<span class="rowactions" bind:this={root} data-testid="row-toolbar" data-shown={shown ? 'true' : 'false'} class:shown role="group" aria-label={label ? `Actions for ${label}` : 'Session actions'}>
		{#each quick as a (a.id)}
			<button type="button" class="qa" class:danger={a.danger} data-testid="row-action-{a.id}" aria-label={a.label} title={a.label} onclick={() => void a.run()}>
				<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d={a.icon ?? ''} /></svg>
			</button>
		{/each}
		{#if hasMore}
			<button type="button" class="qa" bind:this={more} data-testid="row-action-more" aria-label={label ? `More actions for ${label}` : 'More actions'} title="More" aria-haspopup="menu" aria-expanded={menu?.open ?? false} onclick={openMore} onkeydown={moreKey}>
				<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d={ROW_ICONS.more} /></svg>
			</button>
		{/if}
	</span>
{/if}

<style>
	.rowactions {
		display: inline-flex;
		flex: none;
		align-items: center;
		gap: 0.1rem;
		padding: 0 0.15rem;
		border-radius: 0.6rem;
		background: var(--surface);
		opacity: 0;
		visibility: hidden;
		transition:
			opacity 160ms ease-in-out,
			visibility 160ms;
	}

	.shown {
		opacity: 1;
		visibility: visible;
	}

	/* Touch devices have no hover: the long press opens the context menu instead. */
	@media (hover: none) {
		.rowactions {
			display: none;
		}
	}

	.qa {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 1.75rem;
		height: 1.75rem;
		padding: 0;
		border: 0;
		border-radius: 0.4rem;
		background: none;
		color: var(--ink-dim);
		cursor: pointer;
	}

	.qa:hover,
	.qa:focus-visible {
		background: var(--selected);
		color: var(--ink);
	}

	.qa.danger:hover,
	.qa.danger:focus-visible {
		color: var(--red);
	}

	.qa svg {
		fill: none;
		stroke: currentColor;
		stroke-width: 2;
		stroke-linecap: round;
		stroke-linejoin: round;
	}

	@media (prefers-reduced-motion: reduce) {
		.rowactions {
			transition: none;
		}
	}
</style>

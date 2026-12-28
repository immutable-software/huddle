<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import { inertOutside } from '$lib/inertOutside';
	import { hideOpenPopovers, portal } from '$lib/portal';

	type FocusTarget = HTMLElement | null | undefined;

	/**
	 * A confirm that appears where the person is (IMM-2787): fixed over the page with a scrim, so it never lands
	 * below a long list where a phone cannot see it. Mount it while the question is open. On mount, focus moves to
	 * Cancel (the safe choice) and the control that opened it is remembered; the page behind is inert and its scroll
	 * is locked; Tab wraps inside, Escape or a tap on the scrim cancels. When it unmounts focus returns to the
	 * opener, or to `restoreFocus` when the opener is gone (a deleted row).
	 *
	 * The backdrop sits above the toast region (z-index 30), so a toast shows only after the dialog closes: the
	 * dialog is a question that must be answered first, and a toast behind an inert page could not be acted on.
	 *
	 * IMM-3560: on mount the backdrop moves to the end of the body (as ModalDialog's does) and any open top-layer
	 * popover closes. Declared inside a clip-path, transform, filter or z-index context (the sessions pane header's
	 * clipped row holds the + New menu's run form), a fixed backdrop is trapped in that context: the lists after it
	 * paint over the dialog and the scrim is cut to the row's width.
	 */
	let {
		title,
		confirmLabel,
		busyLabel,
		cancelLabel = 'Cancel',
		confirmGlyph,
		cancelGlyph,
		busy = false,
		danger = true,
		confirmDisabled = false,
		hideConfirm = false,
		restoreFocus,
		width = '26rem',
		oncancel,
		onconfirm,
		children
	}: {
		/** The question; it names the dialog. */
		title: string;
		/** The confirm button's label. */
		confirmLabel: string;
		/** The confirm button's label while the request is in flight. */
		busyLabel: string;
		/** The cancel button's label (a notice with one button may call it Close). */
		cancelLabel?: string;
		/** A glyph left of the confirm label (docs/design-guidelines.md: a glyph on every button). */
		confirmGlyph?: string;
		/** A glyph left of the cancel label. */
		cancelGlyph?: string;
		busy?: boolean;
		/** Style the confirm as destructive (the default). */
		danger?: boolean;
		/** Keep the confirm button disabled (a type-to-confirm field not yet satisfied). */
		confirmDisabled?: boolean;
		/** Show only the cancel button. */
		hideConfirm?: boolean;
		/** Where focus goes on close when the opener no longer exists. */
		restoreFocus?: FocusTarget | (() => FocusTarget);
		/** The dialog's widest size (IMM-3576: the run form asks for 32rem). */
		width?: string;
		oncancel: () => void;
		onconfirm: () => void;
		children: Snippet;
	} = $props();

	let box: HTMLElement | undefined = $state();
	let backdrop: HTMLElement | undefined = $state();
	const uid = Math.random().toString(36).slice(2, 8);
	const titleID = `confirm-title-${uid}`;
	const bodyID = `confirm-body-${uid}`;

	onMount(() => {
		// A click that focuses nothing (a menu item on some browsers) leaves the body active: that is no opener.
		const active = document.activeElement;
		const opener = active instanceof HTMLElement && active !== document.body ? active : null;
		// First, so the inert walk below starts from the body, not from wherever the dialog was declared.
		const moved = backdrop ? portal(backdrop) : undefined;
		hideOpenPopovers(backdrop);
		box?.querySelector<HTMLElement>('[data-cancel]')?.focus();
		const overflow = document.body.style.overflow;
		document.body.style.overflow = 'hidden';
		const release = backdrop ? inertOutside(backdrop) : undefined;
		return () => {
			release?.();
			moved?.destroy();
			document.body.style.overflow = overflow;
			if (opener?.isConnected) {
				opener.focus();
				return;
			}
			const fb = typeof restoreFocus === 'function' ? restoreFocus() : restoreFocus;
			if (fb?.isConnected) fb.focus();
		};
	});

	const FOCUSABLE = 'a[href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), button:not([disabled]), [tabindex]:not([tabindex="-1"])';

	function keys(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			e.preventDefault();
			if (!busy) oncancel();
			return;
		}
		if (e.key !== 'Tab' || !box) return;
		const items = [...box.querySelectorAll<HTMLElement>(FOCUSABLE)];
		if (items.length === 0) {
			e.preventDefault();
			return;
		}
		const first = items[0];
		const last = items[items.length - 1];
		const at = document.activeElement;
		if (e.shiftKey && (at === first || at === box)) {
			e.preventDefault();
			last.focus();
		} else if (!e.shiftKey && at === last) {
			e.preventDefault();
			first.focus();
		}
	}
</script>

<div class="backdrop" bind:this={backdrop}>
	<!-- A tap on the scrim cancels, as Escape does; the keyboard has Escape and Cancel. -->
	<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
	<div class="scrim" onclick={() => !busy && oncancel()}></div>
	<div class="dialog" style:width="min({width}, 100%)" role="alertdialog" aria-modal="true" aria-labelledby={titleID} aria-describedby={bodyID} tabindex="-1" bind:this={box} onkeydown={keys}>
		<h2 id={titleID}>{title}</h2>
		<div id={bodyID} class="body">{@render children()}</div>
		<div class="actions">
			<button type="button" class="button" data-cancel onclick={oncancel} disabled={busy}>{#if cancelGlyph}<span class="glyph" aria-hidden="true">{cancelGlyph}</span>{/if}{cancelLabel}</button>
			{#if !hideConfirm}
				<button type="button" class="button" class:danger data-confirm onclick={onconfirm} disabled={busy || confirmDisabled}>{#if confirmGlyph}<span class="glyph" aria-hidden="true">{confirmGlyph}</span>{/if}{busy ? busyLabel : confirmLabel}</button>
			{/if}
		</div>
	</div>
</div>

<style>
	.backdrop {
		position: fixed;
		inset: 0;
		/* Above the toast region (30) and below FileDialog (50). */
		z-index: 40;
		display: grid;
		place-items: center;
		padding: var(--space-m, 1rem);
	}

	.scrim {
		position: absolute;
		inset: 0;
		background: var(--scrim);
	}

	.dialog {
		position: relative;
		display: grid;
		/* IMM-3576: the title and the buttons stay put; a long body scrolls between them. */
		grid-template-rows: auto minmax(0, 1fr) auto;
		gap: var(--space-s);
		width: min(26rem, 100%);
		min-width: 0;
		max-height: calc(100dvh - 2 * var(--space-m, 1rem));
		overflow: hidden;
		padding: var(--space-l);
		border: var(--edge-width) solid var(--border);
		box-shadow: var(--shadow-card);
		border-radius: var(--radius-l);
		background: var(--surface);
	}

	.dialog:focus {
		outline: none;
	}

	h2 {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.body {
		display: grid;
		align-content: start;
		gap: var(--space-s);
		min-width: 0;
		min-height: 0;
		overflow-y: auto;
	}

	.body :global(p) {
		margin: 0;
		color: var(--ink-dim);
	}

	/* One compact control high, like every .button (IMM-3352). */
	.actions :global(.button) {
		min-height: var(--control-h);
	}

	.glyph {
		display: inline-block;
		min-width: 0.8em;
		margin-right: 0.3em;
		text-align: center;
		line-height: 1;
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-xs);
		margin-top: var(--space-xs);
	}
</style>

<script lang="ts">
	import { tick, type Snippet } from 'svelte';
	import SettingsAction from './SettingsAction.svelte';
	import type { SettingsGlyph } from './settingsGlyphs';

	/**
	 * A settings page's form (IMM-3390, docs/design-guidelines.md "Settings pages"): its fields (children, usually
	 * SettingsFields), a refusal of the whole form above the buttons (focused when it appears), a notice after a
	 * success, then Save and Cancel at the bottom left with any other actions after them. A destructive action goes in
	 * `danger`, a block under a divider, apart from Save and Cancel.
	 */
	let {
		label,
		onsubmit,
		busy = false,
		submitLabel = 'Save',
		submitAriaLabel,
		busyLabel = 'Saving…',
		submitGlyph = 'save',
		hideSubmit = false,
		submitDisabled = false,
		oncancel,
		cancelLabel = 'Cancel',
		error = null,
		notice = null,
		novalidate = false,
		children,
		extra,
		after,
		danger
	}: {
		/** The form's accessible name. */
		label: string;
		/** Called on submit; the form's default (a page load) is already prevented. */
		onsubmit: (e: SubmitEvent) => void | Promise<void>;
		busy?: boolean;
		submitLabel?: string;
		/** The Save button's accessible name when the label alone is ambiguous (several forms on one page). */
		submitAriaLabel?: string;
		busyLabel?: string;
		submitGlyph?: SettingsGlyph;
		/** No Save row: a pane of a shared form that has nothing to save. */
		hideSubmit?: boolean;
		submitDisabled?: boolean;
		/** Shows Cancel when given. */
		oncancel?: () => void;
		cancelLabel?: string;
		/** The server's refusal of the form, or a check across fields. */
		error?: string | null;
		/** A success line (role=status), such as "Saved.". */
		notice?: string | null;
		novalidate?: boolean;
		children: Snippet;
		/** Other buttons, after Save and Cancel in the same row. */
		extra?: Snippet;
		/** Lines under the button row (results of an extra action, notes). */
		after?: Snippet;
		/** Destructive actions, set apart under a divider. */
		danger?: Snippet;
	} = $props();

	const uid = $props.id();
	const errorId = `${uid}-error`;
	let errorEl: HTMLElement | undefined = $state();

	$effect(() => {
		if (error) tick().then(() => errorEl?.focus());
	});

	function submit(e: SubmitEvent) {
		e.preventDefault();
		return onsubmit(e);
	}
</script>

<form class="settings-form" aria-label={label} aria-describedby={error ? errorId : undefined} onsubmit={submit} {novalidate}>
	{@render children()}
	{#if error}
		<p class="settings-form-error" id={errorId} role="alert" tabindex="-1" bind:this={errorEl}>{error}</p>
	{/if}
	{#if notice}
		<p class="settings-form-notice" role="status">{notice}</p>
	{/if}
	{#if !hideSubmit || oncancel || extra}
	<div class="settings-form-actions">
		{#if !hideSubmit}<SettingsAction type="submit" variant="primary" glyph={submitGlyph} label={busy ? busyLabel : submitLabel} ariaLabel={submitAriaLabel} disabled={busy || submitDisabled} />{/if}
		{#if oncancel}
			<SettingsAction glyph="cancel" label={cancelLabel} disabled={busy} onclick={() => oncancel?.()} />
		{/if}
		{@render extra?.()}
	</div>
	{/if}
	{@render after?.()}
	{#if danger}
		<div class="settings-form-danger">{@render danger()}</div>
	{/if}
</form>

<style>
	.settings-form {
		display: grid;
		gap: var(--space-m);
		max-width: 30rem;
		min-width: 0;
	}

	.settings-form-error,
	.settings-form-notice {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.settings-form-error {
		color: var(--red);
	}

	.settings-form-actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-start;
		gap: var(--space-xs);
	}

	.settings-form-danger {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
		padding-top: var(--space-m);
		border-top: 1px solid var(--divider);
	}

	/* A checkbox field: the box left of its label, one compact row. */
	.settings-form :global(.settings-check) {
		display: flex;
		align-items: center;
		gap: var(--space-s);
		min-height: var(--control-h);
	}
</style>

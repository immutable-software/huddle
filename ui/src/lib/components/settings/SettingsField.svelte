<script lang="ts">
	import type { Snippet } from 'svelte';

	/**
	 * One field of a settings form (IMM-3390): the label above the control, help text under it, and the field's own
	 * error under that. The control is the children snippet; it gets the ids to put in its `aria-describedby`, so a
	 * screen reader reads the help and the error with the field.
	 */
	let {
		id,
		label,
		help,
		raw,
		error = null,
		errorTestId,
		announce = true,
		children
	}: {
		/** The control's id: the label points at it. */
		id: string;
		label: string;
		help?: string | Snippet;
		/** The setting's key as the API names it, shown dim after the label. */
		raw?: string;
		error?: string | null;
		/** A `data-testid` for the error line. */
		errorTestId?: string;
		/** False when the page already announces the same refusal (a banner), so a screen reader hears it once. */
		announce?: boolean;
		children: Snippet<[string | undefined]>;
	} = $props();

	const helpId = $derived(`${id}-help`);
	const errorId = $derived(`${id}-error`);
	const describedby = $derived([help ? helpId : '', error ? errorId : ''].filter(Boolean).join(' ') || undefined);
</script>

<div class="settings-field" class:invalid={!!error}>
	<label for={id}>{label}{#if raw} <code class="raw">{raw}</code>{/if}</label>
	{@render children(describedby)}
	{#if help}
		<p class="settings-help" id={helpId}>
			{#if typeof help === 'string'}{help}{:else}{@render help()}{/if}
		</p>
	{/if}
	{#if error}
		<p class="settings-field-error" id={errorId} role={announce ? 'alert' : undefined} data-testid={errorTestId}>{error}</p>
	{/if}
</div>

<style>
	.settings-field {
		display: grid;
		gap: var(--space-xxs);
		min-width: 0;
	}

	label {
		font-weight: var(--font-semibold);
	}

	.settings-field :global(:where(input:not([type='checkbox']):not([type='radio']), select, textarea)) {
		box-sizing: border-box;
		width: 100%;
		max-width: 30rem;
		min-width: 0;
	}

	.invalid :global(:where(input, select, textarea)) {
		border-color: var(--red);
	}

	.raw {
		color: var(--ink-dim);
		font-size: 0.85em;
		font-weight: normal;
	}

	.settings-help,
	.settings-field-error {
		margin: 0;
		font-size: var(--text-s);
		overflow-wrap: anywhere;
	}

	.settings-help {
		color: var(--ink-dim);
	}

	.settings-field-error {
		color: var(--red);
	}
</style>

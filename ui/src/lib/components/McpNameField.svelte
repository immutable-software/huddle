<script lang="ts">
	/**
	 * The Name field of an MCP server's add form (IMM-3625), shared by every tier: a label, the input, and under it a
	 * live preview of the tool names, `mcp__<name>__tool`, in the stream's monospace. The preview replaces the old
	 * hint text: it is red (the theme's error colour) while the value breaks the rule, and `mcp__<name>__tool` while
	 * the field is blank. The rule's error message (`error`) shows when the person leaves the field or saves.
	 */
	let {
		id,
		value = $bindable(),
		rule,
		error = null,
		onblur,
		maxlength
	}: {
		id: string;
		value: string;
		/** Why a value is refused, or null: the same rule the form saves with. */
		rule: (name: string) => string | null;
		/** The message to show under the preview (touched or after a save). */
		error?: string | null;
		onblur?: () => void;
		maxlength: number;
	} = $props();

	const invalid = $derived(value !== '' && rule(value) !== null);
	const errorId = $derived(`${id}-error`);
	const previewId = $derived(`${id}-preview`);
</script>

<div class="field">
	<label for={id}>Name</label>
	<input
		{id}
		type="text"
		bind:value
		{onblur}
		{maxlength}
		autocomplete="off"
		autocapitalize="off"
		spellcheck="false"
		aria-invalid={error || invalid ? 'true' : undefined}
		aria-describedby={error ? `${previewId} ${errorId}` : previewId}
	/>
	<code class="preview" class:invalid id={previewId} data-testid="mcp-name-preview">mcp__{value === '' ? '<name>' : value}__tool</code>
	{#if error}<p class="field-error" id={errorId} role="alert">{error}</p>{/if}
</div>

<style>
	.field {
		display: grid;
		gap: var(--space-xxs, 0.15rem);
		min-width: 0;
	}

	label {
		font-weight: var(--font-semibold);
	}

	input {
		box-sizing: border-box;
		width: 100%;
		max-width: 30rem;
		min-width: 0;
	}

	.preview {
		font-family: var(--font-mono, monospace);
		font-size: var(--text-ui);
		color: var(--ink);
		overflow-wrap: anywhere;
	}

	.preview.invalid {
		color: var(--tone-red);
	}

	.field-error {
		margin: 0;
		color: var(--tone-red);
	}
</style>

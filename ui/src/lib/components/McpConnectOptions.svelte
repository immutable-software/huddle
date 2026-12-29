<script lang="ts">
	/**
	 * The Connect dialog's two advanced choices (IMM-3634), behind "More options" so the dialog is short: write access
	 * and the paste-back sign-in. Both start off (the caller sets them when the dialog opens). One short line each.
	 */
	let {
		allowWrite = $bindable(false),
		pasteBack = $bindable(false),
		busy = false
	}: { allowWrite?: boolean; pasteBack?: boolean; busy?: boolean } = $props();
</script>

<details class="more">
	<summary><span class="glyph" aria-hidden="true">⋯</span> More options</summary>
	<label class="check">
		<input type="checkbox" bind:checked={allowWrite} disabled={busy} />
		<span>Allow changes (write access)</span>
	</label>
	<p class="meta">Off, the agent can only read.</p>
	<label class="check">
		<input type="checkbox" bind:checked={pasteBack} disabled={busy} />
		<span>Sign in by pasting the address back</span>
	</label>
	<p class="meta">For a provider that refuses Huddle’s callback address. Changing this signs the server out.</p>
</details>

<style>
	.more {
		display: grid;
		gap: var(--space-xs, 0.25rem);
	}

	summary {
		cursor: pointer;
		min-height: var(--control-h);
		display: flex;
		align-items: center;
		gap: 0.4rem;
	}

	.check {
		display: flex;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		min-height: var(--control-h);
	}

	.check input {
		flex: none;
	}

	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: 0.85rem;
	}
</style>

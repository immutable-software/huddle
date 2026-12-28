<script lang="ts">
	/**
	 * The sign-in choice of an MCP server's add form (IMM-3625): one switch, OAuth on or off, in place of the OAuth and
	 * None radio buttons. Off is no sign-in (a header can still carry a key).
	 */
	let { checked, disabled = false, onchange }: { checked: boolean; disabled?: boolean; onchange: (on: boolean) => void } = $props();
</script>

<button type="button" role="switch" class="switch" class:on={checked} aria-checked={checked} {disabled} onclick={() => onchange(!checked)}>
	<span class="track" aria-hidden="true"><span class="knob"></span></span>
	<span class="text">OAuth</span>
</button>

<style>
	.switch {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
		justify-self: start;
		min-height: var(--control-h);
		padding: 0;
		border: 0;
		background: none;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}

	.track {
		position: relative;
		width: 2.4rem;
		height: 1.3rem;
		border: var(--edge-width, 1px) solid var(--border);
		border-radius: 999px;
		background: var(--surface);
		flex: none;
	}

	.switch.on .track {
		background: var(--accent);
		border-color: var(--accent);
	}

	.knob {
		position: absolute;
		top: 50%;
		left: 0.15rem;
		width: 0.9rem;
		height: 0.9rem;
		border-radius: 50%;
		background: var(--ink-dim);
		transform: translateY(-50%);
		transition: left 0.12s;
	}

	.switch.on .knob {
		left: calc(100% - 1.05rem);
		background: var(--surface);
	}

	.switch:focus-visible {
		outline: 2px solid var(--focus-ring);
		outline-offset: 2px;
	}

	.switch:disabled {
		opacity: 0.6;
		cursor: default;
	}
</style>

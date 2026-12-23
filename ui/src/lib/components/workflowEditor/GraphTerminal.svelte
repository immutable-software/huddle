<script lang="ts" module>
	/**
	 * IMM-3580: the small terminal pills the minimal graph draws at the top and bottom of each scope: Start, End and
	 * Fail. Start also carries the one port dot on its bottom edge.
	 */
	export type TerminalKind = 'start' | 'end' | 'fail';
</script>

<script lang="ts">
	/**
	 * IMM-3580: a terminal pill. `lit` is set by the run view (IMM-3553): full ink border and text, and for Fail a solid
	 * danger border. Colours come from theme tokens only, so light and dark both work.
	 */
	let { kind, label, lit = false }: { kind: TerminalKind; label: string; lit?: boolean } = $props();
</script>

<div class="terminal" data-kind={kind} data-testid="terminal-{kind}" class:lit role="img" aria-label={label}>
	{label}
	{#if kind === 'start'}<span class="port" aria-hidden="true"></span>{/if}
</div>

<style>
	.terminal {
		position: relative;
		display: inline-block;
		box-sizing: border-box;
		height: 18px;
		padding: 0 8px;
		border-radius: 9px;
		border: 1px solid var(--graph-card-border);
		background: var(--page);
		color: var(--ink-dim);
		font-weight: 600;
		font-size: 9.5px;
		line-height: 18px;
		font-family: inherit;
		white-space: nowrap;
	}

	.terminal.lit {
		border-color: var(--ink);
		color: var(--ink);
	}

	.terminal[data-kind='start'] {
		border-color: var(--tone-green);
		color: var(--tone-green);
	}

	.terminal[data-kind='start'].lit {
		border-color: var(--ink);
		color: var(--ink);
	}

	.terminal[data-kind='fail'] {
		border-style: dashed;
		border-color: var(--red);
		color: var(--red);
	}

	.terminal[data-kind='fail'].lit {
		border-style: solid;
		border-color: var(--red);
		color: var(--red);
	}

	.port {
		position: absolute;
		left: 50%;
		top: calc(100% + 3px);
		width: 7px;
		height: 7px;
		box-sizing: border-box;
		transform: translateX(-50%);
		border-radius: 50%;
		border: 1.5px solid var(--graph-edge);
		background: var(--page);
	}
</style>

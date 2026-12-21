<script lang="ts" module>
	type Declared = { name: string; label?: string; type?: string | null };

	/** IMM-3549: a value as the panel shows it: a yes/no input as Yes or No, anything else as given; empty says so. */
	export function inputText(value: string | undefined, input?: Declared): string {
		if (value === undefined || value === '') return '(empty)';
		if (input?.type === 'yes_no') return value === 'true' ? 'Yes' : value === 'false' ? 'No' : value;
		return value;
	}

	/** IMM-3549: a value too long for one row (cut with "more"): past 48 characters, or on more than one line. */
	export const isLong = (text: string) => text.length > 48 || text.includes('\n');
</script>

<script lang="ts">
	import { tick } from 'svelte';

	/**
	 * IMM-3549: a run's inputs as a compact toggle at the top right of the run view, "Inputs (N)", collapsed by default.
	 * Open, a panel floats over the graph below it (the graph does not move): one "label: value" row each, a long value
	 * cut to one line with "more" to show it whole, and Copy for the lot. Esc or a press outside closes it.
	 */
	let { inputs, declared = [] }: { inputs: Record<string, string>; declared?: readonly Declared[] } = $props();

	let open = $state(false);
	let expanded = $state<Set<string>>(new Set());
	let copied = $state(false);
	let root: HTMLDivElement | undefined = $state();
	let toggle: HTMLButtonElement | undefined = $state();

	// The declared order first, then any value the snapshot does not declare.
	const rows = $derived.by(() => {
		const names = [...declared.map((d) => d.name).filter((n) => n in inputs), ...Object.keys(inputs).filter((n) => !declared.some((d) => d.name === n))];
		return names.map((name) => {
			const d = declared.find((x) => x.name === name);
			const text = inputText(inputs[name], d);
			return { name, label: d?.label || name, text, long: isLong(text) };
		});
	});

	function flip(name: string) {
		const next = new Set(expanded);
		if (next.has(name)) next.delete(name);
		else next.add(name);
		expanded = next;
	}
	async function copy() {
		try {
			await navigator.clipboard.writeText(rows.map((r) => `${r.label}: ${inputs[r.name] ?? ''}`).join('\n'));
			copied = true;
			setTimeout(() => (copied = false), 1500);
		} catch {
			copied = false;
		}
	}
	function outside(e: PointerEvent) {
		if (open && root && e.target instanceof Node && !root.contains(e.target)) open = false;
	}
	function key(e: KeyboardEvent) {
		if (e.key === 'Escape' && open) {
			e.preventDefault();
			open = false;
			void tick().then(() => toggle?.focus());
		}
	}
</script>

<svelte:window onpointerdown={outside} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="inputs" bind:this={root} onkeydown={key} data-testid="run-inputs">
	<button bind:this={toggle} type="button" class="toggle" aria-expanded={open} aria-controls="run-inputs-panel" onclick={() => (open = !open)}>
		<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M2.5 4h11M2.5 8h11M2.5 12h7" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /></svg>
		<span>Inputs</span>
		<span class="n">({rows.length})</span>
		<svg class="chev" class:up={open} viewBox="0 0 16 16" width="10" height="10" aria-hidden="true"><path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" /></svg>
	</button>
	<div id="run-inputs-panel" class="panel" hidden={!open} role="region" aria-label="Inputs of the run" data-testid="run-inputs-panel">
		<div class="ph">
			<span>The values this run was started with</span>
			<button type="button" class="copy" onclick={copy}>{copied ? 'Copied' : 'Copy'}</button>
		</div>
		<dl class="kv">
			{#each rows as r (r.name)}
				{@const whole = expanded.has(r.name)}
				<dt>{r.label}</dt>
				<dd>
					<span class="v" class:whole data-testid="run-input-value">{r.text}</span>
					{#if r.long}<button type="button" class="more" aria-expanded={whole} aria-label="{whole ? 'Less of' : 'More of'} {r.label}" onclick={() => flip(r.name)}>{whole ? 'less' : 'more'}</button>{/if}
				</dd>
			{/each}
		</dl>
	</div>
</div>

<style>
	.inputs {
		position: relative;
		display: flex;
		flex-direction: column;
		align-items: flex-end;
	}

	.toggle,
	.copy {
		display: inline-flex;
		align-items: center;
		gap: 0.3125rem;
		min-height: var(--control-h, 1.75rem);
		padding: 0 0.5625rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--surface-raised);
		color: var(--ink);
		font: inherit;
		white-space: nowrap;
		cursor: pointer;
	}

	.toggle:hover,
	.toggle:focus-visible,
	.copy:hover,
	.copy:focus-visible {
		background: var(--hover);
	}

	.n {
		color: var(--ink-dim);
		font-variant-numeric: tabular-nums;
	}

	.chev.up {
		transform: rotate(180deg);
	}

	/* Floats over what is below (the graph), never moving it. */
	.panel {
		position: absolute;
		top: calc(100% + 0.375rem);
		right: 0;
		z-index: 30;
		box-sizing: border-box;
		width: min(24rem, calc(100vw - 1.5rem));
		max-height: min(26rem, 70vh);
		overflow: auto;
		padding: 0.5rem 0.625rem 0.625rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-s, var(--radius-xs));
		background: var(--surface-raised);
		box-shadow: 0 2px 12px var(--shadow);
	}

	.panel[hidden] {
		display: none;
	}

	.ph {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.375rem;
		margin-bottom: 0.25rem;
		color: var(--ink-dim);
		font-size: 0.6875rem;
	}

	.copy {
		min-height: 1.5rem;
		padding: 0 0.4375rem;
		font-size: 0.6875rem;
	}

	.kv {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		column-gap: 0.625rem;
		row-gap: 0.0625rem;
		margin: 0;
	}

	.kv dt {
		padding: 0.125rem 0;
		color: var(--ink-dim);
		white-space: nowrap;
	}

	.kv dd {
		display: flex;
		align-items: baseline;
		gap: 0.25rem;
		min-width: 0;
		margin: 0;
		padding: 0.125rem 0;
	}

	.v {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		font-family: var(--font-mono, ui-monospace, monospace);
		font-size: 0.78rem;
	}

	.v.whole {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}

	.more {
		flex: none;
		padding: 0;
		border: 0;
		background: none;
		color: var(--accent-text);
		font: inherit;
		font-size: 0.6875rem;
		text-decoration: underline;
		cursor: pointer;
	}
</style>

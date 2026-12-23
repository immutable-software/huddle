<script lang="ts">
	import type { ItemView } from '$lib/workflowRunState';
	import { ITEM_WORDS } from './ItemStrip.svelte';

	/**
	 * IMM-3556: a for-each's passes past five: a dropdown ("Pass 7 · running") between previous and next pass buttons, in
	 * place of one button per pass. A pass that has not started is listed but cannot be chosen.
	 */
	let {
		items,
		selected,
		label,
		onselect
	}: {
		items: readonly ItemView[];
		selected?: number;
		label: string;
		onselect: (index: number) => void;
	} = $props();

	const started = (i: ItemView) => !!i.runID && i.status !== 'pending';
	const at = $derived(items.findIndex((i) => i.index === selected));
	const words = (i: ItemView) => ITEM_WORDS[i.status] ?? i.status;
	/** The nearest started pass in a direction, if any. */
	const nearest = (dir: 1 | -1) => {
		for (let k = at + dir; k >= 0 && k < items.length; k += dir) if (started(items[k])) return items[k];
		return undefined;
	};
	const before = $derived(nearest(-1));
	const after = $derived(nearest(1));
</script>

<span class="picker" data-testid="pass-picker">
	<button type="button" class="nav" disabled={!before} aria-label="Previous pass" title="Previous pass" onclick={() => before && onselect(before.index)}>
		<svg viewBox="0 0 16 16" width="10" height="10" aria-hidden="true"><path d="M10 3L5 8l5 5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" /></svg>
	</button>
	<select aria-label={label} value={selected === undefined ? '' : String(selected)} data-testid="pass-select" onchange={(e) => onselect(Number(e.currentTarget.value))}>
		{#each items as it (it.index)}
			<option value={String(it.index)} disabled={!started(it)}>Pass {it.index + 1} · {words(it)}</option>
		{/each}
	</select>
	<button type="button" class="nav" disabled={!after} aria-label="Next pass" title="Next pass" onclick={() => after && onselect(after.index)}>
		<svg viewBox="0 0 16 16" width="10" height="10" aria-hidden="true"><path d="M6 3l5 5-5 5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" /></svg>
	</button>
</span>

<style>
	.picker {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
	}

	.nav {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 1.25rem;
		height: 1.25rem;
		padding: 0;
		border: var(--edge-width) solid var(--divider);
		border-radius: 4px;
		background: var(--page);
		color: inherit;
		cursor: pointer;
	}

	.nav:disabled {
		opacity: 0.4;
		cursor: default;
	}

	select {
		min-height: 1.25rem;
		padding: 0 0.25rem;
		font: inherit;
		border: var(--edge-width) solid var(--divider);
		border-radius: 4px;
		background: var(--page);
		color: inherit;
	}
</style>

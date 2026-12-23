<script lang="ts">
	import { elapsed, type CardRun } from './runGraph';
	import StepStateIcon from './StepStateIcon.svelte';
	import { UNTITLED } from './flow';

	/**
	 * IMM-3557: the state icon at the end of a compact run card's title, as the button that opens the step's details (a
	 * keyboard reaches them through it). A running step also shows the time so far, a step that ran more than once `×n`.
	 */
	let { title, run, now = 0, opened = false, onopen, expanded }: { title: string; run: CardRun; now?: number; opened?: boolean; onopen?: () => void; expanded?: boolean } = $props();
</script>

<button
	type="button"
	class="state-btn"
	data-state={run.state}
	data-testid="run-badge"
	aria-label="{title || UNTITLED}: {run.label}{run.loading ? ', loading' : ''}{run.rounds > 1 ? `, round ${run.rounds}` : ''}. Show run details"
	aria-expanded={expanded ?? (onopen ? opened : undefined)}
	onclick={() => onopen?.()}>
	<StepStateIcon state={run.state} />
	<!-- IMM-3555: a pass whose child run is still being read keeps its card and says so. -->
	{#if run.loading}<span class="more" data-testid="run-loading">loading</span>{:else if run.state === 'running'}<span class="more">{elapsed(run.last?.started_at, undefined, now)}</span>{/if}
	{#if run.rounds > 1}<span class="more" data-testid="run-rounds">×{run.rounds}</span>{/if}
</button>

<style>
	.state-btn {
		display: inline-flex;
		flex: none;
		align-items: center;
		gap: 0.25rem;
		margin-left: auto;
		padding: 0.125rem;
		border: 0;
		border-radius: 999px;
		background: none;
		color: var(--ink-dim);
		font: inherit;
		font-size: var(--text-xs, 0.6875rem);
		font-weight: normal;
		cursor: pointer;
	}

	.state-btn:hover,
	.state-btn:focus-visible {
		background: color-mix(in srgb, var(--ink-dim) 16%, transparent);
	}
</style>

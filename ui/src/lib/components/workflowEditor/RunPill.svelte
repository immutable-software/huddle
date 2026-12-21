<script lang="ts" module>
	import type { StepRunState } from '$lib/workflowRunState';

	/**
	 * IMM-3549: each state's short word on the graph. Every state has its own glyph and word as well as its tone, so colour
	 * is never the only cue (the edge style differs too: runCard.css).
	 */
	export const RUN_WORD: Record<StepRunState, string> = {
		running: 'Running',
		waiting: 'Needs answer',
		finished: 'Done',
		failed: 'Failed',
		skipped: 'Skipped',
		pending: 'Not started',
		cancelled: 'Cancelled'
	};
</script>

<script lang="ts">
	/**
	 * IMM-3549: a step's (or a container's) state in the run as a pill: its glyph, its word and, when given, a detail such
	 * as the time so far or "pass 7 of 20". Running turns its glyph (still under prefers-reduced-motion).
	 */
	let { state, detail = '', rounds = 0, glyphOnly = false }: { state: StepRunState; detail?: string; rounds?: number; glyphOnly?: boolean } = $props();
</script>

<span class="run-pill" data-state={state} data-testid="run-pill">
	<svg class="glyph" class:spin={state === 'running'} viewBox="0 0 16 16" width="12" height="12" aria-hidden="true" data-testid="run-glyph-{state}">
		{#if state === 'running'}
			<circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-opacity="0.3" stroke-width="2" /><path d="M8 2a6 6 0 0 1 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
		{:else if state === 'finished'}
			<path d="M3.5 8.5l3 3 6-7" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
		{:else if state === 'failed'}
			<path d="M8 1.8l6.6 11.7H1.4z" fill="currentColor" /><path class="mark" d="M8 6v3.6M8 11.4v.2" stroke-width="1.7" stroke-linecap="round" />
		{:else if state === 'waiting'}
			<circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M6.3 5.3v5.4M9.7 5.3v5.4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
		{:else if state === 'cancelled'}
			<circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M4 12l8-8" stroke="currentColor" stroke-width="1.6" />
		{:else if state === 'skipped'}
			<path d="M2.5 11a5.5 5.5 0 0 1 10-3" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /><path d="M13 4.5V8.5H9" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" /><path d="M2.5 13.5h11" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-dasharray="1.5 2" />
		{:else}
			<circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-dasharray="2 2.5" />
		{/if}
	</svg>
	{#if !glyphOnly}<span class="word">{RUN_WORD[state]}</span>{/if}
	{#if detail}<span class="detail" data-testid="run-pill-detail">{detail}</span>{/if}
	{#if rounds > 1}<span class="detail" data-testid="run-rounds">×{rounds}</span>{/if}
</span>

<style>
	.run-pill {
		--pill-tone: var(--run-tone, var(--ink-dim));
		display: inline-flex;
		align-items: center;
		gap: 0.1875rem;
		white-space: nowrap;
		color: var(--pill-tone);
		font-weight: var(--font-semibold, 600);
		line-height: 1.2;
	}

	.run-pill[data-state='running'] {
		--pill-tone: var(--tone-blue);
	}

	.run-pill[data-state='finished'] {
		--pill-tone: var(--tone-green);
	}

	.run-pill[data-state='failed'] {
		--pill-tone: var(--red);
	}

	.run-pill[data-state='waiting'] {
		--pill-tone: var(--tone-amber);
	}

	.run-pill[data-state='pending'],
	.run-pill[data-state='skipped'],
	.run-pill[data-state='cancelled'] {
		--pill-tone: var(--ink-dim);
	}

	.glyph {
		flex: none;
	}

	.glyph .mark {
		stroke: var(--surface-raised);
	}

	.spin {
		animation: run-pill-turn 1s linear infinite;
	}

	.detail {
		font-weight: normal;
	}

	.detail::before {
		content: '· ';
	}

	@keyframes run-pill-turn {
		to {
			transform: rotate(360deg);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.spin {
			animation: none;
		}
	}
</style>

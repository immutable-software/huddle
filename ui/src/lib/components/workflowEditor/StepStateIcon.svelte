<script lang="ts">
	import type { StepRunState } from '$lib/workflowRunState';
	import { RUN_WORD } from './RunPill.svelte';

	/**
	 * IMM-3557: a step's state in the run as an icon that trails its card's title: running is a spinner, waiting an
	 * hourglass that turns over, done a filled tick, failed a filled cross. Not started (and skipped) has none: the card
	 * is faded instead. Cancelled has a struck circle. The tooltip says the state in words; `prefers-reduced-motion`
	 * stops the animations. A reusable piece, so the minimal card can take it later.
	 */
	let { state, size = 14 }: { state: StepRunState; size?: number } = $props();
	const shown = $derived(state !== 'pending' && state !== 'skipped');
</script>

{#if shown}
	<span class="state-icon" data-state={state} title={RUN_WORD[state]} role="img" aria-label={RUN_WORD[state]} data-testid="state-icon-{state}">
		<svg viewBox="0 0 16 16" width={size} height={size} aria-hidden="true" focusable="false">
			{#if state === 'running'}
				<g class="spin"><circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-opacity="0.25" stroke-width="2" /><path d="M8 2a6 6 0 0 1 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></g>
			{:else if state === 'waiting'}
				<g class="flip"><path d="M4 2h8M4 14h8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /><path d="M5 2.5c0 3 3 3.5 3 5.5s-3 2.5-3 5.5h6c0-3-3-3.5-3-5.5s3-2.5 3-5.5z" fill="currentColor" fill-opacity="0.25" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" /></g>
			{:else if state === 'finished'}
				<circle cx="8" cy="8" r="7" fill="currentColor" /><path d="M4.8 8.3l2.2 2.2 4.2-4.6" fill="none" stroke="var(--surface-raised, #fff)" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
			{:else if state === 'failed'}
				<circle cx="8" cy="8" r="7" fill="currentColor" /><path d="M5.5 5.5l5 5M10.5 5.5l-5 5" fill="none" stroke="var(--surface-raised, #fff)" stroke-width="1.8" stroke-linecap="round" />
			{:else}
				<circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M4 12l8-8" stroke="currentColor" stroke-width="1.6" />
			{/if}
		</svg>
	</span>
{/if}

<style>
	.state-icon {
		display: inline-flex;
		flex: none;
		color: var(--ink-dim);
	}

	.state-icon[data-state='running'] {
		color: var(--tone-blue);
	}

	.state-icon[data-state='waiting'] {
		color: var(--tone-amber);
	}

	.state-icon[data-state='finished'] {
		color: var(--tone-green);
	}

	.state-icon[data-state='failed'] {
		color: var(--red);
	}

	.spin,
	.flip {
		transform-box: fill-box;
		transform-origin: center;
	}

	.spin {
		animation: state-spin 1s linear infinite;
	}

	.flip {
		animation: state-flip 2.4s ease-in-out infinite;
	}

	@keyframes state-spin {
		to {
			transform: rotate(360deg);
		}
	}

	@keyframes state-flip {
		0%,
		40% {
			transform: rotate(0);
		}
		60%,
		100% {
			transform: rotate(180deg);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.spin,
		.flip {
			animation: none;
		}
	}
</style>

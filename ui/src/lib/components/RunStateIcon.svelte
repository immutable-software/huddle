<script module lang="ts">
	export type RunStatus = 'pending' | 'running' | 'waiting' | 'finished' | 'failed' | 'cancelled';

	/** The words of each status, for the icon's accessible name. */
	export const RUN_STATUS_LABEL: Record<RunStatus, string> = {
		pending: 'Pending',
		running: 'Running',
		waiting: 'Waiting for approval',
		finished: 'Done',
		failed: 'Failed',
		cancelled: 'Cancelled'
	};

	const ICON: Record<RunStatus, string> = {
		pending: 'running',
		running: 'running',
		waiting: 'running',
		finished: 'done',
		failed: 'failed',
		cancelled: 'cancelled'
	};
</script>

<script lang="ts">
	/**
	 * A workflow run's or step's state in the side menu (IMM-3309): a circular arrow while it runs (still when the user
	 * prefers reduced motion), a tick when done, an error glyph when failed, a struck circle when cancelled. The shape
	 * differs per state, so colour is never the only cue.
	 */
	let { status }: { status: RunStatus } = $props();
	const kind = $derived(ICON[status] ?? 'running');
</script>

<span class="ri" data-status={status} data-icon={kind} role="img" aria-label={RUN_STATUS_LABEL[status] ?? status}>
	<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">
		{#if kind === 'running'}
			<g class="turn"><path d="M20 12a8 8 0 1 1-2.6-5.9" /><path d="M20 4v4h-4" /></g>
		{:else if kind === 'done'}
			<circle cx="12" cy="12" r="9" /><path d="M8 12.5l2.7 2.7L16 9.5" />
		{:else if kind === 'failed'}
			<circle cx="12" cy="12" r="9" /><path d="M12 7.5v5M12 16h.01" />
		{:else}
			<circle cx="12" cy="12" r="9" /><path d="M6 18 18 6" />
		{/if}
	</svg>
</span>

<style>
	.ri {
		display: inline-flex;
		flex: none;
		color: var(--ink-dim);
	}

	.ri[data-status='running'],
	.ri[data-status='pending'] {
		color: var(--accent-text);
	}

	.ri[data-status='waiting'] {
		color: var(--tone-amber);
	}

	.ri[data-status='finished'] {
		color: var(--tone-green);
	}

	.ri[data-status='failed'] {
		color: var(--red);
	}

	.turn {
		transform-box: fill-box;
		transform-origin: center;
	}

	.ri[data-status='running'] .turn {
		animation: run-turn 1.6s linear infinite;
	}

	@keyframes run-turn {
		to {
			transform: rotate(360deg);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.ri[data-status='running'] .turn {
			animation: none;
		}
	}
</style>

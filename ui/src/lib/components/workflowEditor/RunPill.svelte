<script lang="ts" module>
	import type { StepRunState } from '$lib/workflowRunState';

	/**
	 * IMM-3549: each state's short word on the graph. Every state has its own glyph and word as well as its tone, so colour
	 * is never the only cue (the edge style differs too: the global rules below).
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

	/*
	 * IMM-3549 (was IMM-3213, StepCard's own): a card's state in a run, global here since every card that shows one imports RunPill, shared by the prompt and gate card (StepCard), the
	 * Workflow card (WorkflowStepCard) and a for-each container (FlowGraph). Each state has its own edge as well as its tone
	 * and its pill's glyph and word (RunPill), so colour is never the only cue:
	 *   running   a light sweeping round the edge (a static ring under prefers-reduced-motion)
	 *   finished  a solid tone edge
	 *   waiting   a thick amber border that pulses (still under reduced motion)
	 *   failed    a red-tinted card
	 *   cancelled muted
	 *   pending   faded, no shadow
	 *   skipped   dashed and fainter still
	 */
	@property --run-sweep {
		syntax: '<angle>';
		initial-value: 0deg;
		inherits: false;
	}

	:global(.run-card) {
		--run-tone: var(--ink-dim);
		transition:
			opacity 160ms ease,
			border-color 160ms ease;
	}

	:global(.run-card[data-run-state='running']) {
		--run-tone: var(--tone-blue);
		border-left-color: var(--run-tone);
		box-shadow:
			0 0 0 4px color-mix(in srgb, var(--run-tone) 10%, transparent),
			0 1px 2px var(--shadow);
	}

	:global(.run-card[data-run-state='finished']) {
		--run-tone: var(--tone-green);
		border-left-color: var(--run-tone);
	}

	:global(.run-card[data-run-state='failed']) {
		--run-tone: var(--red);
		border-color: color-mix(in srgb, var(--run-tone) 55%, transparent);
		border-left-color: var(--run-tone);
		background: color-mix(in srgb, var(--run-tone) 7%, var(--surface-raised));
	}

	:global(.run-card[data-run-state='cancelled']) {
		border-left-color: var(--ink-dim);
		color: var(--ink-dim);
		opacity: 0.75;
	}

	:global(.run-card[data-run-state='waiting']) {
		--run-tone: var(--tone-amber);
		border: 2px solid var(--run-tone);
		border-left-width: 3px;
		animation: run-card-pulse 1.6s ease-in-out infinite;
	}

	:global(.run-card[data-run-state='pending']),
	:global(.run-card[data-run-state='skipped']) {
		border-left-color: var(--divider);
		box-shadow: none;
		opacity: 0.62;
	}

	:global(.run-card[data-run-state='skipped']) {
		border-style: dashed;
		background: transparent;
		opacity: 0.5;
	}

	/* Running: a light travels round the edge. The ring is a masked conic gradient just outside the border box. */
	:global(.run-card[data-run-state='running']::before),
	:global(.run-frame[data-run-state='running']::before) {
		content: '';
		position: absolute;
		inset: -2px;
		z-index: 0;
		padding: 2px;
		border-radius: calc(var(--radius-xs) + 2px);
		background: conic-gradient(
			from var(--run-sweep),
			color-mix(in srgb, var(--tone-blue) 25%, transparent) 0deg,
			var(--tone-blue) 70deg,
			color-mix(in srgb, var(--tone-blue) 25%, transparent) 140deg,
			color-mix(in srgb, var(--tone-blue) 25%, transparent) 360deg
		);
		-webkit-mask:
			linear-gradient(var(--ink) 0 0) content-box,
			linear-gradient(var(--ink) 0 0);
		mask:
			linear-gradient(var(--ink) 0 0) content-box,
			linear-gradient(var(--ink) 0 0);
		-webkit-mask-composite: xor;
		mask-composite: exclude;
		pointer-events: none;
		animation: run-card-sweep 2.2s linear infinite;
	}

	/* A for-each (or a Workflow step) whose children run: the same light, softer and slower, round its frame. */
	:global(.run-frame[data-run-state='running']) {
		position: relative;
	}

	:global(.run-frame[data-run-state='running']::before) {
		padding: 1.5px;
		opacity: 0.75;
		animation-duration: 3.2s;
	}

	@keyframes -global-run-card-sweep {
		to {
			--run-sweep: 360deg;
		}
	}

	@keyframes -global-run-card-pulse {
		0%,
		100% {
			box-shadow: 0 0 0 0 color-mix(in srgb, var(--tone-amber) 40%, transparent);
		}
		50% {
			box-shadow: 0 0 0 6px color-mix(in srgb, var(--tone-amber) 0%, transparent);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		:global(.run-card[data-run-state='running']::before),
		:global(.run-frame[data-run-state='running']::before) {
			animation: none;
			background: var(--tone-blue);
		}

		:global(.run-card[data-run-state='waiting']) {
			animation: none;
		}
	}

	/* The state pill as a button: on the card's top edge in the editor's run mode, in the kind line of a compact card. */
	:global(.run-badge) {
		position: absolute;
		top: 0;
		right: 0.5rem;
		z-index: 2;
		transform: translateY(-50%);
		display: inline-flex;
		align-items: center;
		min-height: 1.5rem;
		padding: 0.0625rem 0.375rem;
		border: 1px solid color-mix(in srgb, var(--run-tone) 40%, transparent);
		border-radius: 999px;
		background: color-mix(in srgb, var(--run-tone) 11%, var(--surface-raised));
		color: var(--run-tone);
		font: inherit;
		font-size: var(--text-xs, 0.6875rem);
		white-space: nowrap;
		cursor: pointer;
	}

	:global(.run-badge.inline) {
		position: static;
		transform: none;
		min-height: 1.25rem;
		margin-left: 0.25rem;
	}

	:global(.run-badge:hover),
	:global(.run-badge:focus-visible) {
		background: color-mix(in srgb, var(--run-tone) 22%, var(--surface-raised));
	}

	/* The compact card's whole face opens its details, so it shows the pointer. */
	:global(.run-card.opens) {
		cursor: pointer;
	}

	:global(.run-card.opened) {
		outline: 2px solid var(--focus-ring, var(--accent));
		outline-offset: 2px;
	}
</style>

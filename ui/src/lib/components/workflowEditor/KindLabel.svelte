<script lang="ts">
	import { CARD_KINDS, type CardKind } from './flow';

	/** IMM-3548: a step's type as plain text, its glyph and short label (StepKindMenu's, without the menu), for a collapsed card that has no selector (read-only, run view). */
	let { kind }: { kind: CardKind } = $props();
	const label = $derived((CARD_KINDS.find((k) => k.value === kind) ?? CARD_KINDS[0]).label);
</script>

<span class="kind-label" data-kind={kind} data-testid="collapsed-kind">
	{#if kind === 'approval'}
		<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M2.5 14V3M13.5 14V3M2.5 5.5h11M2.5 10h11M6.2 5.5v4.5M9.8 5.5v4.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /></svg>
	{:else if kind === 'workflow'}
		<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><rect x="2" y="2.5" width="8" height="7" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.6" /><rect x="6" y="6.5" width="8" height="7" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.6" /></svg>
	{:else}
		<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><rect x="2" y="2.5" width="12" height="11" rx="2" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M5 6.5h6M5 9.5h4" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /></svg>
	{/if}
	<span>{label}</span>
</span>

<style>
	.kind-label {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xxs);
		padding: 0 var(--space-xxs);
		color: var(--wf-step, var(--tone-blue));
		font-size: var(--text-s);
		font-weight: var(--font-semibold);
		letter-spacing: 0.02em;
		text-transform: uppercase;
	}

	.kind-label[data-kind='approval'] {
		color: var(--wf-gate, var(--tone-orange));
	}

	.kind-label[data-kind='workflow'] {
		color: var(--wf-workflow, var(--tone-blue));
	}
</style>

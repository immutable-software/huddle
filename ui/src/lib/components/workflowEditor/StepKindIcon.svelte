<script lang="ts" module>
	export type StepIconKind = 'prompt' | 'workflow' | 'approval' | 'foreach';

	/** IMM-3557: what each kind is, in the words of its tooltip and accessible name. */
	export const KIND_ICON_LABEL: Record<StepIconKind, string> = {
		prompt: 'Agent step',
		workflow: 'Runs another workflow',
		approval: 'Approval',
		foreach: 'For each'
	};
</script>

<script lang="ts">
	/**
	 * IMM-3557: a step's kind as an icon that needs no legend, leading its card's title: a sparkle (an agent step), two
	 * linked boxes (runs another workflow), a person with a tick (approval), circular arrows (for-each). The tooltip names
	 * it. A reusable piece: the run view's cards use it today, the minimal card can take it later.
	 */
	let { kind, size = 14 }: { kind: StepIconKind; size?: number } = $props();
	const label = $derived(KIND_ICON_LABEL[kind]);
</script>

<span class="kind-icon" data-kind={kind} title={label} role="img" aria-label={label} data-testid="kind-icon-{kind}">
	<svg viewBox="0 0 16 16" width={size} height={size} fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">
		{#if kind === 'approval'}
			<circle cx="6" cy="4.8" r="2.3" /><path d="M1.8 13.5c0-2.4 1.9-4 4.2-4 .8 0 1.5.2 2.1.5" /><path d="M9 11.6l1.7 1.7 3.3-3.6" />
		{:else if kind === 'workflow'}
			<rect x="1.8" y="2" width="5.4" height="4.6" rx="1.2" /><rect x="8.8" y="9.4" width="5.4" height="4.6" rx="1.2" /><path d="M4.5 6.6v2.2c0 .8.6 1.4 1.4 1.4h2.9" />
		{:else if kind === 'foreach'}
			<path d="M13.5 8a5.5 5.5 0 0 1-9.4 3.9" /><path d="M2.5 8a5.5 5.5 0 0 1 9.4-3.9" /><path d="M12.2 1.8v2.5H9.7" /><path d="M3.8 14.2v-2.5h2.5" />
		{:else}
			<path d="M7 2l1.3 3.7L12 7l-3.7 1.3L7 12 5.7 8.3 2 7l3.7-1.3z" fill="currentColor" stroke="none" /><path d="M12.2 10.2l.5 1.3 1.3.5-1.3.5-.5 1.3-.5-1.3-1.3-.5 1.3-.5z" fill="currentColor" stroke="none" />
		{/if}
	</svg>
</span>

<style>
	.kind-icon {
		display: inline-flex;
		flex: none;
		color: var(--wf-step, var(--tone-blue));
	}

	.kind-icon[data-kind='approval'] {
		color: var(--wf-gate, var(--tone-orange));
	}

	.kind-icon[data-kind='workflow'] {
		color: var(--wf-workflow, var(--tone-blue));
	}
</style>

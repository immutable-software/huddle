<script lang="ts">
	import { CHIP, type PromptView } from './promptView';

	/** IMM-3200, IMM-3589: a prompt as text and chips, built as nodes (never as HTML); StepCard's and EditorStepPanel's. */
	let { view }: { view: PromptView } = $props();
</script>

{#each view.parts as p, i (i)}{#if 'raw' in p}<span class="chip {CHIP[p.kind]}" data-kind={p.kind} title={view.chipTitle(p.kind, p.token)}>{p.raw}</span>{#if view.chipReason(p.kind, p.token)}<span class="visually-hidden">{` ${view.chipReason(p.kind, p.token)}`}</span>{/if}{:else}{p.text}{/if}{/each}

<style>
	/* IMM-3200: a placeholder in the read view: an input (the inputs panel's colour), a step's value, or red. */
	.chip {
		padding: 0 0.1875rem;
		border-radius: var(--radius-xs);
		font-family: var(--font-mono);
		font-size: 0.95em;
		white-space: pre-wrap;
	}
	.chip.input {
		background: color-mix(in srgb, var(--wf-input, var(--tone-green)) 14%, transparent);
		color: var(--wf-input, var(--tone-green));
	}
	.chip.value {
		background: color-mix(in srgb, var(--wf-step, var(--tone-blue)) 14%, transparent);
		color: var(--wf-step, var(--tone-blue));
	}
	/* IMM-3234: a workflow variable: indigo, so it reads apart from an input (green) and a step's value (blue), and a
	   dotted underline, so it does not rely on colour alone. */
	.chip.variable {
		text-decoration: underline dotted;
		text-underline-offset: 0.2em;
		background: color-mix(in srgb, var(--wf-variable) 9%, transparent);
		color: var(--wf-variable);
	}
	.chip.bad {
		background: color-mix(in srgb, var(--red) 9%, transparent);
		color: var(--red);
	}
</style>

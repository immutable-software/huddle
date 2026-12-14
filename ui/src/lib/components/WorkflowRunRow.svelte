<script lang="ts">
	import type { Snippet } from 'svelte';

	/**
	 * A workflow run's row in the side menu (IMM-3305, slice of IMM-3288), a shell: the name, the current or last step on
	 * a second line, a state icon slot, a > link that opens the run in the main view, and a steps region that a click on
	 * the row toggles (the accordion). What the steps region holds comes later (IMM-3309).
	 */
	let {
		name,
		step = '',
		href,
		expanded = $bindable(false),
		onopen,
		selected = false,
		state,
		steps,
		actions
	}: {
		name: string;
		/** The current or last step; the line is left out when empty. */
		step?: string;
		/** The run's page. */
		href: string;
		expanded?: boolean;
		/** A click on the > link. */
		onopen?: (e: MouseEvent) => void;
		/** The run open in the main pane (IMM-3342): marked like a selected session row. */
		selected?: boolean;
		/** The state icon (running, done). */
		state?: Snippet;
		/** The steps under the row, shown while expanded. */
		steps?: Snippet;
		/** The hover quick actions (IMM-3128), at the right edge beside the state icon and the > link, which stay visible. */
		actions?: Snippet;
	} = $props();
	const uid = $props.id();
</script>

<div class="wrow" data-testid="workflow-run-row">
	<div class="head" class:selected>
		<button type="button" class="toggle" data-acc-item aria-expanded={expanded} aria-controls="{uid}-steps" onclick={() => (expanded = !expanded)}>
			<span class="text">
				<span class="name" title={name}>{name}</span>
				{#if step}<span class="step" data-testid="run-step">{step}</span>{/if}
			</span>
			{#if state}<span class="state" data-testid="run-state">{@render state()}</span>{/if}
		</button>
		<a class="open" data-testid="run-open" {href} aria-label="Open run {name}" aria-current={selected ? 'true' : undefined} onclick={(e) => onopen?.(e)}>
			<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M9 6l6 6-6 6" /></svg>
		</a>
		{#if actions}<span class="actions" data-testid="row-actions">{@render actions()}</span>{/if}
	</div>
	{#if expanded}<div class="steps" id="{uid}-steps" data-testid="run-steps">{@render steps?.()}</div>{/if}
</div>

<style>
	.head {
		position: relative;
		display: flex;
		align-items: center;
		min-width: 0;
	}

	.head.selected {
		background: var(--selected);
		box-shadow: inset 3px 0 0 var(--accent);
	}

	.toggle {
		display: flex;
		flex: 1 1 auto;
		gap: 0.5rem;
		align-items: center;
		min-width: 0;
		min-height: var(--touch, 44px);
		padding: 0.4rem 0.75rem;
		font: inherit;
		text-align: left;
		color: inherit;
		background: none;
		border: 0;
		cursor: pointer;
	}

	.text {
		display: grid;
		flex: 1 1 auto;
		min-width: 0;
	}

	.name,
	.step {
		display: block;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
	}

	.name {
		font-weight: 600;
	}

	.step {
		font-size: 0.75rem;
		color: var(--ink-dim);
	}

	.state {
		display: inline-flex;
		flex: none;
		align-items: center;
	}

	.open {
		display: inline-flex;
		flex: none;
		align-items: center;
		justify-content: center;
		min-width: var(--touch, 44px);
		min-height: var(--touch, 44px);
		color: var(--ink-dim);
		text-decoration: none;
	}

	.toggle:focus-visible,
	.open:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: -2px;
	}

	.open svg {
		fill: none;
		stroke: currentColor;
		stroke-width: 2;
		stroke-linecap: round;
		stroke-linejoin: round;
	}

	/* Over the row's text, to the left of the state icon and the > link, so both stay in view. */
	.actions {
		position: absolute;
		top: 50%;
		right: calc(var(--touch, 44px) + 2.25rem);
		z-index: 2;
		transform: translateY(-50%);
	}

	/* Flush with the panel (IMM-3338): no margin or border inset; the steps indent inside their own padding. */
	.steps {
		margin: 0;
		padding: 0;
	}
</style>

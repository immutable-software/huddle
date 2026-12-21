<script lang="ts">
	/**
	 * IMM-3548: the small chevron that collapses a card (or a container's members) to its type and title, or expands it.
	 * A button with aria-expanded and a tooltip; `down` is the expanded state. Sized for a finger on a phone.
	 */
	let { expanded, name, onclick, what = 'step' }: { expanded: boolean; name: string; onclick: () => void; what?: string } = $props();
	const verb = $derived(expanded ? 'Collapse' : 'Expand');
</script>

<button type="button" class="collapse-toggle" class:open={expanded} data-testid="collapse-toggle" aria-expanded={expanded} aria-label="{verb} {what} {name}" title="{verb} {name}" onpointerdown={(e) => e.stopPropagation()} {onclick}>
	<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" /></svg>
</button>

<style>
	.collapse-toggle {
		display: inline-grid;
		place-items: center;
		flex: none;
		width: 1.25rem;
		height: 1.25rem;
		padding: 0;
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		color: var(--ink-dim);
		cursor: pointer;
	}

	.collapse-toggle:hover,
	.collapse-toggle:focus-visible {
		background: var(--surface-hover, var(--divider));
		color: var(--ink);
	}

	.collapse-toggle svg {
		transition: transform 0.12s;
		transform: rotate(-90deg);
	}

	.collapse-toggle.open svg {
		transform: none;
	}

	@media (pointer: coarse) {
		.collapse-toggle {
			width: 2rem;
			height: 2rem;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.collapse-toggle svg {
			transition: none;
		}
	}
</style>

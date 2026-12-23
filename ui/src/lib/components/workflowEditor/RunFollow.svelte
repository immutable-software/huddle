<script lang="ts">
	/**
	 * IMM-3556: following a run: previous, next and current step (glyph-only icon buttons, grouped) and the Executed only
	 * toggle. The page puts them in its top bar; each button's tooltip and accessible name say where it goes. Which
	 * are enabled is the caller's: previous off on the first step, next and current off on the latest.
	 */
	let {
		prev,
		next,
		current,
		executedOnly = false,
		announce = '',
		onprev,
		onnext,
		oncurrent,
		ontoggle
	}: {
		/** Where each goes, as a tooltip ("Next step: Observe (pass 1)"); unset, the button is disabled. */
		prev?: string;
		next?: string;
		current?: string;
		executedOnly?: boolean;
		/** The step now selected, said politely to a screen reader when it changes. */
		announce?: string;
		onprev: () => void;
		onnext: () => void;
		oncurrent: () => void;
		ontoggle: (on: boolean) => void;
	} = $props();
</script>

<span class="follow" data-testid="run-follow">
	<span class="group" role="group" aria-label="Follow the run">
		<button type="button" class="step" disabled={!prev} title={prev ?? 'Previous step'} aria-label={prev ?? 'Previous step'} data-testid="step-prev" onclick={onprev}>
			<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M3.5 3v10M13 3.2v9.6L5.5 8z" fill="currentColor" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" stroke-linecap="round" /></svg>
		</button>
		<button type="button" class="step" disabled={!next} title={next ?? 'Next step'} aria-label={next ?? 'Next step'} data-testid="step-next" onclick={onnext}>
			<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M12.5 3v10M3 3.2v9.6L10.5 8z" fill="currentColor" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" stroke-linecap="round" /></svg>
		</button>
		<button type="button" class="step" disabled={!current} title={current ?? 'Current step'} aria-label={current ?? 'Current step'} data-testid="step-current" onclick={oncurrent}>
			<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M13.5 3v10M1.8 3.4v9.2L7.2 8zM7.4 3.4v9.2L12.8 8z" fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round" stroke-linecap="round" /></svg>
		</button>
	</span>
	<button type="button" class="button only" aria-pressed={executedOnly} data-testid="executed-only" onclick={() => ontoggle(!executedOnly)}>
		<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M8 2v9M4.5 7.5L8 11l3.5-3.5M3 14h10" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" /></svg>
		Executed only
	</button>
	<span class="sr-only" role="status" aria-live="polite" data-testid="step-announce">{announce}</span>
</span>

<style>
	.follow {
		display: inline-flex;
		align-items: center;
		gap: 0.5rem;
	}

	.group {
		display: inline-flex;
	}

	.step,
	.only {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 0.3125rem;
		min-height: var(--control-h);
	}

	.step {
		min-width: var(--control-h);
		padding-inline: 0.375rem;
		border: var(--edge-width) solid var(--divider);
		background: var(--page);
		color: inherit;
		cursor: pointer;
	}

	.step:first-child {
		border-radius: 6px 0 0 6px;
	}

	.step:last-child {
		border-radius: 0 6px 6px 0;
	}

	.step + .step {
		margin-left: -1px;
	}

	.step:hover:not(:disabled) {
		background: var(--surface-hover, var(--divider));
	}

	.step:disabled {
		opacity: 0.4;
		cursor: default;
	}

	.only[aria-pressed='true'] {
		background: var(--surface-hover, var(--divider));
		border-color: currentColor;
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
</style>

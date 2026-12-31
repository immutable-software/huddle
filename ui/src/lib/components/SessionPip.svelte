<script lang="ts">
	import StateIcon from '$lib/components/StateIcon.svelte';
	import { subAgentsTip, type SessionState } from '$lib/sessions';

	/**
	 * The status pip of a session (IMM-3735, lifted out of the side list's row so every list draws it one way): a solid
	 * dot per state, the branded H while working or starting, Ready (solid) or Asleep (hollow ring) for an idle one by
	 * whether it holds a pod (IMM-3640), and the count of working sub-agents as a badge on the working pip (IMM-3711).
	 * The words are the caller's (`label`, `tip`) since they come from the row's own data. The design of an idle parent
	 * with working sub-agents (IMM-3734) lands here, once, for every list.
	 */
	let {
		state,
		pod = '',
		subs = 0,
		label,
		tip = ''
	}: {
		state: SessionState;
		/** The pod pip of an idle session: ready (holds a pod) or asleep (none); '' for any other state. */
		pod?: 'ready' | 'asleep' | '';
		/** How many sub-agents work now; shown on a working pip. */
		subs?: number;
		/** The accessible name. */
		label: string;
		/** The tooltip of the pip itself. */
		tip?: string;
	} = $props();
</script>

<span class="pip" role="img" data-state={state} data-pod={pod || undefined} aria-label={label} title={tip || undefined}>{#if state === 'working' || state === 'starting'}<StateIcon state="running" size={12} stroke={3} />{/if}{#if state === 'working' && subs > 0}<span class="subs" data-testid="row-subagents" title={subAgentsTip(subs)}>{subs}</span>{/if}</span>

<style>
	.pip {
		flex: none;
		position: relative;
		width: 0.6rem;
		height: 0.6rem;
		border-radius: 50%;
		background: var(--pip-idle);
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}

	/* The 12px H is a hair larger than the 9.6px box; it overflows evenly so
	   the pip keeps its footprint and the row does not shift. */
	.pip :global(svg) {
		display: block;
		flex: none;
	}

	/* IMM-3711: the count is a badge on the working pip, taking no layout space, so the avatar stays in line with
	   rows that have none. */
	.subs {
		position: absolute;
		top: -0.45rem;
		right: -0.55rem;
		min-width: 0.8rem;
		padding: 0 0.15rem;
		border-radius: 0.5rem;
		font-size: 0.6rem;
		font-weight: 600;
		line-height: 0.8rem;
		text-align: center;
		font-variant-numeric: tabular-nums;
		color: var(--page);
		background: var(--ink-dim);
		pointer-events: none;
	}

	.pip[data-state='idle'],
	.pip[data-state='stopped'] {
		background: var(--pip-idle);
	}

	.pip[data-state='needs-input'] {
		background: var(--pip-needs-input);
	}

	/* Working and starting show the branded H (IMM-2897), which takes its colour
	   from --tone like the rest of the row, so no pip background on those. */
	.pip[data-state='working'],
	.pip[data-state='starting'] {
		background: none;
		--tone: var(--tone-green);
	}

	/* IMM-3640: Ready is a solid dot of its own colour, Asleep a hollow ring. */
	.pip[data-state='idle'][data-pod='ready'] {
		background: var(--pip-ready);
	}

	.pip[data-state='idle'][data-pod='asleep'] {
		background: none;
		box-shadow: inset 0 0 0 1.5px var(--pip-asleep);
	}

	.pip[data-state='unread'] {
		background: var(--pip-unread);
	}

	.pip[data-state='failed'],
	.pip[data-state='interrupted'] {
		background: var(--pip-failed);
	}
</style>

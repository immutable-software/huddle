<script lang="ts">
	import StateIcon from '$lib/components/StateIcon.svelte';
	import { podPipTip, subAgentsTip, type SessionState } from '$lib/sessions';

	/**
	 * The status pip of a session, drawn one way in the side list, the session header and Settings > Activity
	 * (IMM-3735, IMM-3736, design option C in docs/design/session-status-pips.md).
	 *
	 * The inner pip is always the session's own state: the branded H while working or starting, a solid dot per other
	 * state, Ready (solid) or Asleep (hollow ring) for an idle one by whether it holds a pod (IMM-3640). A halo, a slowly
	 * turning dashed ring with the count of working sub-agents on it, says sub-agents are working; it shows at 1 or more,
	 * around whatever the own state is (the H included), and never at 0. A sub-agent waiting for a person is the
	 * needs-input pip, which wins, so no halo there; an ended session (failed, interrupted, stopped) has none either.
	 * The accessible name says both ("Working, 2 sub-agents working"). Under prefers-reduced-motion the halo does not
	 * turn (the ring and the count remain).
	 */
	let {
		state,
		pod = '',
		subs = 0,
		text
	}: {
		/** The session's own state. */
		state: SessionState;
		/** The pod pip of an idle session: ready (holds a pod) or asleep (none); '' for any other state. */
		pod?: 'ready' | 'asleep' | '';
		/** How many sub-agents work now (the session itself excluded). */
		subs?: number;
		/** The words of the own state, from the caller's data ("Working", "Idle, last turn failed"). */
		text: string;
	} = $props();

	const halo = $derived(subs > 0 && state !== 'needs-input' && state !== 'failed' && state !== 'interrupted' && state !== 'stopped');
	const podTip = $derived(podPipTip({ pod }));
	const label = $derived(halo ? `${text}, ${subAgentsTip(subs)}` : podTip ? `${text}: ${podTip}` : text);
	const tip = $derived(halo ? label : podTip);
</script>

<span class="pip" role="img" data-testid="session-pip" data-state={state} data-pod={pod || undefined} data-halo={halo ? '' : undefined} aria-label={label} title={tip || undefined}>{#if halo}<svg class="halo" data-testid="pip-halo" viewBox="0 0 24 24" aria-hidden="true" focusable="false"><circle cx="12" cy="12" r="10.5" /></svg>{/if}{#if state === 'working' || state === 'starting'}<StateIcon state="running" size={12} stroke={3} />{/if}{#if halo}<span class="subs" data-testid="pip-halo-count" aria-hidden="true">{subs}</span>{/if}</span>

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

	/* IMM-3736: the halo, a dashed ring around the pip that turns slowly while sub-agents work. It overflows the pip's box
	   (like the H) and takes no layout space, so a row with one is no wider than a row without. */
	.halo {
		position: absolute;
		inset: -0.35rem;
		width: 1.3rem;
		height: 1.3rem;
		fill: none;
		stroke: var(--pip-sub);
		stroke-width: 2;
		stroke-dasharray: 4.4 4.4;
		stroke-linecap: round;
		pointer-events: none;
		transform-origin: center;
		animation: halo-turn 6s linear infinite;
	}

	@keyframes halo-turn {
		to {
			transform: rotate(360deg);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.halo {
			animation: none;
		}
	}

	/* The count sits on the ring (it does not turn with it) and takes no layout space either. */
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

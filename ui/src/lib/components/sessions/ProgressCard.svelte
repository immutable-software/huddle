<script lang="ts">
	import { untrack } from 'svelte';
	import type { ApiClient, LabEvent } from '$lib/api';
	import type { AgentEventJSON } from '$lib/agentEvent';
	import { getSessionProgress, type SessionProgress } from '$lib/api/progress';

	/**
	 * A session's progress gauge (IMM-3672, server IMM-3204), a compact card pinned above the stream: the objective's
	 * title, a green gauge and the value in words. It is read from GET .../progress when the session opens and again
	 * whenever a newer `progress_changed` notice is among `events`, so it updates in place and adds no row to the thread.
	 * `progress` is bindable so the session's cached copy holds it: a session opened from the cache shows the gauge it had
	 * at once, then the read below refreshes it. A failed read keeps what is shown. The card is not there while none is set.
	 */
	let {
		client,
		projectID,
		sessionID,
		events = [],
		progress = $bindable(undefined),
		api = getSessionProgress
	}: {
		client?: ApiClient;
		projectID: string;
		sessionID: string;
		events?: readonly LabEvent[];
		progress?: SessionProgress | null;
		api?: typeof getSessionProgress;
	} = $props();

	// The newest progress_changed notice: reading again whenever it moves, and once on mount.
	const marker = $derived.by(() => {
		for (let i = events.length - 1; i >= 0; i--) {
			const e = events[i];
			if (e.kind === 'notice' && (e.event as AgentEventJSON | undefined)?.notice?.code === 'progress_changed') return e.seq;
		}
		return 0;
	});

	let seq = 0;
	async function load(pid: string, sid: string) {
		const n = ++seq;
		try {
			const got = await api(client, pid, sid);
			if (n === seq) progress = got;
		} catch {
			// The gauge is a convenience: a failed read keeps what is shown, and the next notice reads again.
		}
	}

	$effect(() => {
		void marker;
		const pid = projectID;
		const sid = sessionID;
		untrack(() => void load(pid, sid));
	});

	const percent = $derived(progress ? Math.min(100, Math.max(0, progress.percent)) : 0);
</script>

{#if progress}
	<div class="progress" data-testid="progress-card">
		<div class="head">
			<span class="title" title={progress.title}>{progress.title}</span>
			<span class="label" data-testid="progress-label">{progress.label}</span>
		</div>
		<div class="gauge" role="progressbar" aria-label={progress.title} aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent} aria-valuetext={progress.label}>
			<span class="fill" style:width="{percent}%"></span>
		</div>
	</div>
{/if}

<style>
	.progress {
		display: grid;
		gap: 0.25rem;
		min-width: 0;
		box-sizing: border-box;
		padding: var(--row-pad-y, 0.2rem) var(--row-pad-x, 0.5rem);
		border: var(--edge-width) solid var(--divider);
		border-radius: 0.5rem;
		background: var(--surface);
		font-size: var(--text-ui, inherit);
		font-family: var(--font-ui, inherit);
	}
	.head {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 0.5rem;
		min-width: 0;
	}
	.title {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.label {
		flex: none;
		color: var(--ink-dim);
		font-variant-numeric: tabular-nums;
	}
	.gauge {
		height: 0.4rem;
		border-radius: 999px;
		overflow: hidden;
		background: var(--divider);
	}
	.fill {
		display: block;
		height: 100%;
		border-radius: inherit;
		background: var(--tone-green);
		transition: width 0.3s ease;
	}
	@media (prefers-reduced-motion: reduce) {
		.fill {
			transition: none;
		}
	}
</style>

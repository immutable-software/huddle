<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { heldPermissions, heldQuestions, sessionStream } from '$lib/agentEvent';
	import { visibleEntries, withToolSummary } from '$lib/displayFilter';
	import { foldToolCalls } from '$lib/foldToolCalls';
	import { staleRequests, staleToolCalls } from '$lib/staleRequests';
	import { sessionHref } from '$lib/sessions';
	import SessionStream from '$lib/components/SessionStream.svelte';
	import StreamStatus from '$lib/components/sessions/StreamStatus.svelte';
	import { SessionController } from '$lib/components/sessions/sessionController.svelte';
	import { live, shownMessages } from '$lib/components/sessions/sessionState';

	/**
	 * IMM-3549: a step's agent stream inside the run view's details panel (RunStepPanel's Stream tab), read-only as the
	 * editor's StreamPanel draws it (IMM-3214): the same entries, folded the same way, and its status; no follow-up box,
	 * since a message here would steer an agent the workflow engine drives. One SessionController per session id, made in
	 * an effect whose cleanup destroys it.
	 */
	let { sessionID, projectID, organization, sessionHrefOf = sessionHref }: { sessionID: string; projectID: string; organization?: string; sessionHrefOf?: (id: string) => string } = $props();

	let ctrl = $state<SessionController | null>(null);
	$effect(() => {
		const id = sessionID;
		const c = untrack(() => new SessionController(projectID, organization));
		ctrl = c;
		void c.sync(id);
		return () => {
			c.destroy();
			if (untrack(() => ctrl) === c) ctrl = null;
		};
	});

	const s = $derived(ctrl?.session ?? null);
	const stale = $derived.by(() => {
		if (!s) return { requests: new Map<string, string>(), calls: new Map<string, string>() };
		const ctx = { view: s.view, live: live(s), loaded: s.loaded, gone: s.gone, windowStart: s.windowStart };
		return { requests: staleRequests(s.events, ctx), calls: staleToolCalls(s.events, ctx) };
	});
	const entries = $derived.by(() => {
		if (!s) return [];
		const all = sessionStream(shownMessages(s.messages, s.events, s.hasOlder), s.events, live(s));
		const held = new Set(heldPermissions(s.view).keys());
		return foldToolCalls(withToolSummary(all, visibleEntries(all, null, held), null), stale);
	});
	const href = $derived(sessionHrefOf(sessionID));

	// Follow the newest entry while the reader is at the bottom.
	let body: HTMLElement | undefined = $state();
	let pinned = true;
	function scrolled() {
		if (body) pinned = body.scrollHeight - body.scrollTop - body.clientHeight < 32;
	}
	$effect(() => {
		void entries.length;
		void tick().then(() => {
			if (pinned && body) body.scrollTop = body.scrollHeight;
		});
	});
</script>

<div class="step-stream" bind:this={body} onscroll={scrolled} data-testid="step-stream">
	{#if ctrl?.openError}
		<p class="error" role="alert">{ctrl.openError.message} <a {href}>Open session</a></p>
	{:else if !s}
		<p class="dim" role="status">Loading the session…</p>
	{:else}
		{#if s.error}<p class="error" role="alert">{s.error}</p>{/if}
		{#if s.hasOlder}
			<button type="button" class="older" disabled={s.loadingOlder} onclick={() => void ctrl?.loadOlder()}>{s.loadingOlder ? 'Loading earlier history…' : 'Load earlier history'}</button>
		{/if}
		{#if s.loaded && entries.length === 0}<p class="dim">Nothing from the agent yet.</p>{/if}
		<SessionStream {entries} pending={heldPermissions(s.view)} stale={stale.requests} pendingQuestions={heldQuestions(s.view)} readonly answerHref={href} />
		<StreamStatus {s} readonly {href} />
	{/if}
</div>

<style>
	.step-stream {
		min-height: 0;
		overflow: auto;
		overscroll-behavior: contain;
	}

	.dim {
		margin: 0.375rem 0;
		color: var(--ink-dim);
	}

	.error {
		margin: 0.375rem 0;
		color: var(--red);
		overflow-wrap: anywhere;
	}

	.error a {
		color: var(--accent-text);
	}

	.older {
		display: block;
		margin: 0 auto 0.375rem;
		min-height: 1.75rem;
		padding: 0.125rem 0.375rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--page);
		color: var(--ink);
		font: inherit;
		cursor: pointer;
	}
</style>

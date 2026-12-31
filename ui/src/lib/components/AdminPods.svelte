<script lang="ts">
	import { onMount } from 'svelte';
	import { adminPodsFeed } from '$lib/listingFeed';
	import { ApiError, createApiClient, listAdminPods, problemText, releaseSessionPod, stopSession, type AdminPod, type AdminPods } from '$lib/api';
	import { formatSince } from '$lib/activity';
	import { SESSION_STATE_LABELS, sessionHref, type SessionState } from '$lib/sessions';
	import { buildPodTree, podPipState, type PodTreeRow } from '$lib/adminPodTree';
	import SessionPip from './SessionPip.svelte';
	import { settingsGlyphs } from './settings/settingsGlyphs';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import SettingsAction from './settings/SettingsAction.svelte';

	/**
	 * Settings > Activity, Agent pods (IMM-3677, epic IMM-3645): every live harness pod on the install, one compact row
	 * each (session, organization, project, owner, state, node, memory request), with a total. Metadata only.
	 *
	 * IMM-3735: a sub-agent's row sits under its parent's, indented with a tree branch glyph (a parent with no pod of its
	 * own is a header row: its name, no pod details); the pip is the side list's own (SessionPip); and every row has Stop.
	 * Stop on an idle pod releases it (POST .../release: the session stays idle and resumable, its next message starts a
	 * new pod). Stop on a running, waiting or ending pod asks first, then stops the session (POST .../stop: the run ends
	 * and the session cannot be resumed), as the session view's Stop does.
	 * Global Admin only: the section is part of the Admin's Activity page.
	 */
	type Phase = 'loading' | 'ready' | 'error' | 'forbidden';
	let phase = $state<Phase>('loading');
	let list = $state<AdminPods | null>(null);
	let busy = $state<string | null>(null);
	let notice = $state<string | null>(null);
	let failure = $state<string | null>(null);
	const now = $state({ t: Date.now() });

	const GIB = 1024 ** 3;

	/** 5 GiB, 512 MiB: the largest binary unit that keeps a whole-ish number. */
	function formatMemory(bytes: number): string {
		if (bytes >= GIB / 4) return `${+(bytes / GIB).toFixed(1)} GiB`;
		return `${Math.round(bytes / 1024 ** 2)} MiB`;
	}

	/**
	 * IMM-3738: `live` marks a re-read of the open page (the stream's signal or the slow poll). The server answers it
	 * the same but writes no audit row; a plain read (a fresh open, Try again, a Stop or Release done here) is audited.
	 */
	async function load(live = false) {
		try {
			list = await listAdminPods(createApiClient(), { live });
			now.t = Date.now();
			phase = 'ready';
		} catch (e) {
			phase = e instanceof ApiError && e.status === 403 ? 'forbidden' : 'error';
		}
	}

	/**
	 * IMM-3737: live. The Admin's pods stream says "read again" when a pod starts or ends or a session's state or
	 * sub-agent count changes; the first signal after each (re)connect reads too. Reads are at least MIN_READ_GAP_MS
	 * apart (a burst is one read, the last signal is kept). While the stream is down the list reads every
	 * SLOW_POLL_MS instead, and the stream's return reads at once.
	 */
	const MIN_READ_GAP_MS = 1500;
	const SLOW_POLL_MS = 30_000;
	let lastRead = 0;
	let pending: ReturnType<typeof setTimeout> | null = null;
	let reading = false;
	let again = false;

	/** Every read here is live (a stream signal or the slow poll), except the open's own (`live` false). */
	async function readSoon(live: boolean) {
		if (reading) {
			again = true;
			return;
		}
		reading = true;
		lastRead = Date.now();
		try {
			await load(live);
		} finally {
			reading = false;
		}
		if (again) {
			again = false;
			schedule();
		}
	}

	function schedule() {
		if (pending) return;
		const wait = Math.max(0, MIN_READ_GAP_MS - (Date.now() - lastRead));
		pending = setTimeout(() => {
			pending = null;
			void readSoon(true);
		}, wait);
	}

	onMount(() => {
		let poll: ReturnType<typeof setInterval> | null = null;
		const stopPoll = () => {
			if (poll) clearInterval(poll);
			poll = null;
		};
		const startPoll = () => {
			if (!poll) poll = setInterval(() => void readSoon(true), SLOW_POLL_MS);
		};
		startPoll();
		const off = adminPodsFeed.subscribe(
			() => {
				// A signal means the stream is up.
				stopPoll();
				schedule();
			},
			(live) => (live ? stopPoll() : startPoll())
		);
		// The open's read is plain (audited); every read after it is live.
		void readSoon(false);
		return () => {
			off();
			stopPoll();
			if (pending) clearTimeout(pending);
			pending = null;
		};
	});

	const total = $derived(
		list ? `${list.totals.pods} pod${list.totals.pods === 1 ? '' : 's'}, ${formatMemory(list.totals.memoryRequestBytes)} reserved` : ''
	);

	function stateText(p: AdminPod): string {
		if (p.state === 'idle') return `Idle ${formatSince(p.lastActivityAt, now.t)}`;
		return { running: 'Running', waiting: 'Waiting for a person', ending: 'Ending', unknown: 'No session' }[p.state];
	}

	const rows = $derived(list ? buildPodTree(list.pods) : []);
	/** The running, waiting or ending pod a Stop is being confirmed for. */
	let confirming = $state<AdminPod | null>(null);

	/** The pip's words for the pod's own state (the sub-agent count is the halo's, which the pip words itself). */
	function pipText(state: SessionState, p: AdminPod): string {
		if (p.state === 'ending') return 'Ending';
		if (p.state === 'unknown') return 'No session';
		return SESSION_STATE_LABELS[state];
	}

	/** Stop: an idle pod is released at once; any other asks first (see the header). */
	function stop(p: AdminPod) {
		if (p.state === 'idle') void release(p);
		else confirming = p;
	}

	async function stopRunning() {
		const p = confirming;
		if (!p) return;
		busy = p.name;
		notice = failure = null;
		try {
			await stopSession(createApiClient(), p.projectId, p.sessionId);
			notice = `Stopped ${p.sessionName || 'the session'}.`;
		} catch (e) {
			failure =
				e instanceof ApiError && e.status === 409
					? `${p.sessionName || 'The session'} had already ended or cannot be stopped now.`
					: `Could not stop ${p.sessionName || 'the session'}.${e instanceof ApiError && problemText(e.problem) ? ` ${problemText(e.problem)}` : ''}`;
		} finally {
			confirming = null;
			busy = null;
			await load();
		}
	}

	async function release(p: AdminPod) {
		busy = p.name;
		notice = failure = null;
		try {
			await releaseSessionPod(createApiClient(), p.projectId, p.sessionId);
			notice = `Released the pod of ${p.sessionName || 'the session'}.`;
		} catch (e) {
			failure =
				e instanceof ApiError && e.status === 409
					? `${p.sessionName || 'The session'} is no longer idle, so its pod was kept.`
					: `Could not release the pod of ${p.sessionName || 'the session'}.${e instanceof ApiError && problemText(e.problem) ? ` ${problemText(e.problem)}` : ''}`;
		} finally {
			busy = null;
			await load();
		}
	}
</script>

<section class="pods" aria-labelledby="pods-h">
	<h2 id="pods-h">Agent pods</h2>
	{#if phase === 'loading'}
		<p role="status">Loading agent pods…</p>
	{:else if phase === 'forbidden'}
		<p class="error" role="alert">You do not have access to the agent pods.</p>
	{:else if phase === 'error'}
		<p class="error" role="alert">Could not load the agent pods.</p>
		<div><SettingsAction glyph="resend" label="Try again" onclick={() => load()} /></div>
	{:else if list}
		{#if !list.listed}
			<p class="hint">This install has no cluster, so it has no pods to list.</p>
		{:else}
			<p class="hint total" data-testid="pods-total">{total}</p>
			{#if notice}<p role="status" class="notice">{notice}</p>{/if}
			{#if failure}<p role="alert" class="error">{failure}</p>{/if}
			{#if list.pods.length === 0}
				<p class="hint">No agent pod is running.</p>
			{/if}
			<ul>
				{#each rows as row (row.key)}
					{#if row.pod}
						{@const p = row.pod}
						{@const pip = podPipState(p, row.kidWaiting)}
						<li data-pod={p.name} data-depth={row.depth}>
							{#if row.depth > 0}<span class="branch" aria-hidden="true" style="--depth: {row.depth}">{row.last ? '└' : '├'}</span>{/if}
							<SessionPip state={pip.state} pod={pip.pod} subs={row.subAgents} text={pipText(pip.state, p)} />
							<span class="main">
								{#if p.sessionId && p.sessionName}
									<a class="name" href={sessionHref(p.sessionId)}>{p.sessionName}</a>
								{:else}
									<span class="name">{p.sessionName || p.name}</span>
								{/if}
								<span class="meta">{[p.organizationName, p.projectName, p.ownerName || p.owner].filter(Boolean).join(' / ')}</span>
							</span>
							<span class="state" data-state={p.state}>{stateText(p)}</span>
							<span class="meta tail">{p.node || 'not scheduled'} · {formatMemory(p.memoryRequestBytes)}</span>
							{#if p.state !== 'unknown'}
								<SettingsAction
									glyph="stop"
									label="Stop"
									ariaLabel="Stop {p.sessionName || p.name}"
									disabled={busy !== null}
									onclick={() => stop(p)}
								/>
							{/if}
						</li>
					{:else}
						<li class="header" data-parent-header={row.parentId} data-depth={row.depth}>
							{#if row.depth > 0}<span class="branch" aria-hidden="true" style="--depth: {row.depth}">{row.last ? '└' : '├'}</span>{/if}
							<span class="main">
								<a class="name" href={sessionHref(row.parentId)}>{row.parentName || 'Untitled'}</a>
								<span class="meta">No pod</span>
							</span>
						</li>
					{/if}
				{/each}
			</ul>
		{/if}
	{/if}
</section>

{#if confirming}
	<ConfirmDialog
		title="Stop {confirming.sessionName || confirming.name}?"
		confirmLabel="Stop"
		confirmGlyph={settingsGlyphs.stop}
		busyLabel="Stopping…"
		busy={busy !== null}
		oncancel={() => (confirming = null)}
		onconfirm={stopRunning}
	>
		<p>The session stops. It cannot be resumed.</p>
	</ConfirmDialog>
{/if}

<style>
	.pods {
		display: grid;
		gap: var(--space-xs);
		min-width: 0;
	}

	h2 {
		margin: 0;
	}

	.hint {
		color: var(--ink-dim);
		margin: 0;
	}

	.total {
		color: var(--ink);
	}

	.error {
		color: var(--red);
		margin: 0;
	}

	.notice {
		color: var(--tone-green);
		margin: 0;
	}

	ul {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
	}

	li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs) var(--space-s);
		min-height: var(--row-h);
		padding: var(--row-pad-y) var(--row-pad-x);
		border-bottom: var(--edge-control) solid var(--border);
	}

	.branch {
		color: var(--ink-dim);
		flex: none;
		margin-left: calc((var(--depth) - 1) * var(--space-m));
		margin-right: calc(var(--space-xs) * -1);
		font-family: var(--font-mono, monospace);
	}

	.header .name {
		font-weight: 500;
	}

	.main {
		display: grid;
		min-width: 0;
		flex: 1 1 14rem;
	}

	.name {
		font-weight: 600;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.meta {
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
	}

	.state[data-state='waiting'] {
		color: var(--pip-needs-input);
	}

	.tail {
		white-space: nowrap;
	}

	a:focus-visible {
		outline: 2px solid var(--tone-blue);
		outline-offset: 2px;
	}
</style>

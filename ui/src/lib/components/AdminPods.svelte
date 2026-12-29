<script lang="ts">
	import { onMount } from 'svelte';
	import { ApiError, createApiClient, listAdminPods, problemText, releaseSessionPod, type AdminPod, type AdminPods } from '$lib/api';
	import { formatSince } from '$lib/activity';
	import { sessionHref } from '$lib/sessions';
	import SettingsAction from './settings/SettingsAction.svelte';

	/**
	 * Settings > Activity, Agent pods (IMM-3677, epic IMM-3645): every live harness pod on the install, one compact row
	 * each (session, organization, project, owner, state, node, memory request), with a total and, on an idle pod, the
	 * Release pod action (the session stays idle and resumable; its next message starts a new pod). Metadata only.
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

	async function load() {
		try {
			list = await listAdminPods();
			now.t = Date.now();
			phase = 'ready';
		} catch (e) {
			phase = e instanceof ApiError && e.status === 403 ? 'forbidden' : 'error';
		}
	}

	onMount(load);

	const total = $derived(
		list ? `${list.totals.pods} pod${list.totals.pods === 1 ? '' : 's'}, ${formatMemory(list.totals.memoryRequestBytes)} reserved` : ''
	);

	function stateText(p: AdminPod): string {
		if (p.state === 'idle') return `Idle ${formatSince(p.lastActivityAt, now.t)}`;
		return { running: 'Running', waiting: 'Waiting for a person', ending: 'Ending', unknown: 'No session' }[p.state];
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
		<div><SettingsAction glyph="resend" label="Try again" onclick={load} /></div>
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
				{#each list.pods as p (p.name)}
					<li data-pod={p.name}>
						<span class="pip" data-state={p.state} aria-hidden="true"></span>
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
						{#if p.state === 'idle'}
							<SettingsAction
								glyph="disconnect"
								label="Release pod"
								ariaLabel="Release the pod of {p.sessionName || p.name}"
								disabled={busy !== null}
								onclick={() => release(p)}
							/>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	{/if}
</section>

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

	.pip {
		width: 0.55rem;
		height: 0.55rem;
		border-radius: 50%;
		flex: none;
		background: var(--pip-ready);
	}

	.pip[data-state='idle'] {
		background: transparent;
		box-shadow: inset 0 0 0 1.5px var(--pip-asleep);
	}

	.pip[data-state='waiting'] {
		background: var(--pip-needs-input);
	}

	.pip[data-state='ending'],
	.pip[data-state='unknown'] {
		background: var(--pip-failed);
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

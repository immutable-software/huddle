<script lang="ts">
	import { userDirectory } from '$lib/userDirectory.svelte';
	import { onMount, untrack } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import { ApiError } from '$lib/api';
	import { workflowRunErrorText, workflowRunsRegistry, type WorkflowRunDetail, type WorkflowRunStep } from '$lib/api/workflowRuns';
	import { sessionHref } from '$lib/sessions';
	import { narrow } from '$lib/narrow.svelte';
	import { deriveRunGraph } from '$lib/workflowRunState';
	import WorkflowRunGraph from './WorkflowRunGraph.svelte';
	import WorkflowGateCard from './WorkflowGateCard.svelte';
	import WorkflowRunBreadcrumb from './WorkflowRunBreadcrumb.svelte';
	import WorkflowRunItems from './WorkflowRunItems.svelte';
	import RunModeChip from './RunModeChip.svelte';
	import RunInputsPanel from './RunInputsPanel.svelte';
	import RunPill from './workflowEditor/RunPill.svelte';
	import { tick } from 'svelte';
	import { goto } from '$app/navigation';

	/**
	 * One run (IMM-3036): its status, the inputs it was given, and each step execution in the order it ran, with
	 * the answer chosen, the structured output (collapsed JSON) and a link to the step's own session. While the run
	 * is pending or running the view re-reads it every few seconds, stops once it is final and stops on destroy.
	 * The run's graph (IMM-3174, on the new editor's graph by IMM-3248) is drawn from its snapshot with each step's
	 * state and the path taken; the executions list stays below it. Cancel (confirmed) is for someone who may run workflows.
	 *
	 * IMM-3549: the header is one status line (the run's state as a glyph and word, "Answer gate (N)" while gates wait,
	 * Cancel run) and "Started by ..."; the inputs are a collapsed "Inputs (N)" toggle at the top right whose panel floats
	 * over the graph; the graph starts right under the header and spans the pane. "Answer gate" opens the gate cards in a
	 * panel under the header. Outputs and the step list follow the graph.
	 */
	let {
		projectID,
		runID,
		back,
		canRun = false,
		pollMs = 3000,
		runHref,
		sessionHrefOf = sessionHref,
		chrome = true,
		editorHref,
		onunavailable
	}: {
		projectID: string;
		runID: string;
		/** The run list's link; left out (the dashboard's main pane, IMM-3342) shows no Back to runs link. */
		back?: string;
		canRun?: boolean;
		pollMs?: number;
		runHref?: (runID: string) => string;
		/** A step session's link (IMM-3342): the dashboard passes one that keeps its list filters. */
		sessionHrefOf?: (id: string) => string;
		/**
		 * The page's chrome (IMM-3350): Back to runs, a child run's ancestry breadcrumb and the visible run name heading. On
		 * for the project's Workflows page; off in Home's main pane, where the heading stays for screen readers only.
		 */
		chrome?: boolean;
		/** IMM-3553: the editor page of a workflow (by id), for the Edit workflow link; unset, there is no link. */
		editorHref?: (workflowID: string) => string | undefined;
		/** IMM-3613: told whether the run could not be shown (it is gone, or it could not be read and none is held), for a phone to show its menu instead. */
		onunavailable?: (unavailable: boolean) => void;
	} = $props();

	onMount(() => narrow.watch());
	const reg = $derived(workflowRunsRegistry(projectID));
	let run: WorkflowRunDetail | null = $state(null);
	let missing = $state(false);
	let error: string | null = $state(null);
	let confirming = $state(false);
	let busy = $state(false);
	let cancelError: string | null = $state(null);
	let gateError: string | null = $state(null);
	let gateBusy = $state(false);
	let followSlot: HTMLElement | null = $state(null);

	// A response is applied only if it is the newest request's: a slow older answer never overwrites a newer
	// one (a final state above all), and a change of runID starts a newer request, so an answer for the previous
	// run is dropped too. A tick is skipped while a read is pending.
	let seq = 0;
	let inFlight = false;
	async function refresh() {
		const mine = ++seq;
		const id = runID;
		inFlight = true;
		try {
			const r = await reg.get(id);
			if (mine !== seq) return;
			run = r;
			error = null;
		} catch (e) {
			if (mine !== seq) return;
			if (e instanceof ApiError && e.status === 404) missing = true;
			else error = workflowRunErrorText(e, 'see');
		} finally {
			if (mine === seq) inFlight = false;
		}
	}
	$effect(() => {
		const gone = missing || (!!error && !run);
		untrack(() => onunavailable?.(gone));
		return () => untrack(() => onunavailable?.(false));
	});
	// Mount, and again for another run: start clean, so the old run's body never shows under the new id.
	$effect(() => {
		runID;
		run = null;
		missing = false;
		error = null;
		confirming = false;
		untrack(() => void refresh());
	});

	const live = $derived(['pending', 'running', 'waiting'].includes((run as WorkflowRunDetail | null)?.status ?? ''));
	/** Gates waiting in the runs under this one, read from each waiting child's own run read (IMM-3179). */
	let childGates: { run: WorkflowRunDetail; gate: WorkflowRunStep }[] = $state([]);
	let unread: { id: string; name: string }[] = $state([]);
	async function loadChildGates(top: WorkflowRunDetail) {
		const found: { run: WorkflowRunDetail; gate: WorkflowRunStep }[] = [];
		const missed: { id: string; name: string }[] = [];
		let todo = (top.children ?? []).filter((c) => c.status === 'waiting').map((c) => ({ id: c.id, name: c.workflow_name }));
		for (let n = 0; todo.length > 0 && n < 30; n++) {
			const c = todo.shift() as { id: string; name: string };
			try {
				const r = await reg.get(c.id);
				for (const g of r.steps ?? []) if (g.status === 'waiting') found.push({ run: r, gate: g });
				todo.push(...(r.children ?? []).filter((x) => x.status === 'waiting').map((x) => ({ id: x.id, name: x.workflow_name })));
			} catch {
				missed.push(c);
			}
		}
		if (top.id === runID) {
			childGates = found;
			unread = missed;
		}
	}
	$effect(() => {
		const r = run as WorkflowRunDetail | null;
		if (r && r.waiting_gates > (r.steps ?? []).filter((s) => s.status === 'waiting').length) untrack(() => void loadChildGates(r));
		else {
			childGates = [];
			unread = [];
		}
	});
	const runLink = (id: string) => (runHref ? runHref(id) : `${back ?? ''}${back?.includes('?') ? '&' : '?'}run=${id}`);
	/** The approval gates waiting for an answer (IMM-3179). */
	const gates = $derived(((run as WorkflowRunDetail | null)?.steps ?? []).filter((s) => s.status === 'waiting'));

	async function answer(executionID: string, answerID: string, comment: string, output: Record<string, unknown>, inRun = runID) {
		gateBusy = true;
		gateError = null;
		// Newer than any poll in flight, so a slow older read never hides the answer.
		seq++;
		inFlight = false;
		try {
			const updated = await reg.answerGate(inRun, executionID, { answer_id: answerID, ...(comment ? { comment } : {}), output });
			if (inRun === runID) run = updated;
			else await refresh();
		} catch (e) {
			gateError = workflowRunErrorText(e, 'answer');
			if (e instanceof ApiError && e.status === 409) await refresh();
		} finally {
			gateBusy = false;
		}
	}
	$effect(() => {
		if (!live) return;
		const t = setInterval(() => {
			if (!inFlight) void refresh();
		}, pollMs);
		return () => clearInterval(t);
	});

	async function cancel() {
		busy = true;
		cancelError = null;
		// Newer than any poll in flight, so a slow older read never overwrites the cancelled run.
		seq++;
		inFlight = false;
		try {
			run = await reg.cancel(runID);
			confirming = false;
		} catch (e) {
			cancelError = workflowRunErrorText(e, 'cancel');
			if (e instanceof ApiError && e.status === 409) await refresh();
		} finally {
			busy = false;
		}
	}

	const graph = $derived(run ? deriveRunGraph(run as WorkflowRunDetail) : null);
	// The latest execution of each step: the one whose child runs the view shows.
	const latest = $derived(new Set([...new Map((((run as WorkflowRunDetail | null)?.steps ?? []) as WorkflowRunDetail['steps'] & object).map((x) => [x.step_id, x.id] as const)).values()]));
	const when = (t?: string) => (t ? new Date(t).toLocaleString() : '');
	const pretty = (v: unknown) => JSON.stringify(v, null, 2);
	/** The values of the outputs the workflow declared (IMM-3177), once the run has stored them; none for a workflow that declares none. */
	const declared = $derived.by(() => {
		const r = run as WorkflowRunDetail | null;
		const list = r?.snapshot?.outputs ?? [];
		const values = ((r?.output ?? null) as { output?: Record<string, unknown> } | null)?.output;
		if (list.length === 0 || !values || tooLarge) return [];
		return list.map((o) => ({ name: o.name, label: o.label, value: values[o.name] }));
	});
	/** The values were over the 64 KiB cap and were dropped when the run ended. */
	const tooLarge = $derived.by(() => {
		const out = ((run as WorkflowRunDetail | null)?.output ?? null) as { truncated?: boolean } | null;
		return (((run as WorkflowRunDetail | null)?.snapshot?.outputs ?? []).length > 0) && out?.truncated === true;
	});
	const shown = (v: unknown) => (v === null || v === undefined ? 'No value: its step did not run' : typeof v === 'string' ? v : JSON.stringify(v, null, 2));

	/**
	 * IMM-3557: Escape goes up a level from a child run, when nothing else is open (a step's details, the gates panel, a
	 * dialog, a field). Taken in the capture phase, so the dashboard's own phone Escape (back to the list) sees it used.
	 */
	let up = $state('');
	let panelOpen = $state(false);
	function escapeUp(e: KeyboardEvent) {
		if (e.key !== 'Escape' || e.defaultPrevented || !up || panelOpen || gatesOpen || confirming) return;
		const t = e.target;
		if (t instanceof Element && t.closest('input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="dialog"], dialog')) return;
		e.preventDefault();
		void goto(up);
	}
	$effect(() => {
		window.addEventListener('keydown', escapeUp, true);
		return () => window.removeEventListener('keydown', escapeUp, true);
	});

	/** IMM-3549: the gates waiting anywhere under the run: its own, its children's read so far, and those not read. */
	const gateCount = $derived(gates.length + childGates.length + unread.length);
	let gatesOpen = $state(false);
	let gateButton: HTMLButtonElement | undefined = $state();
	$effect(() => {
		if (gateCount === 0) gatesOpen = false;
	});
	function closeGates() {
		gatesOpen = false;
		void tick().then(() => gateButton?.focus());
	}
	/** The run's own state as the graph's pill shows a step's. */
	const runState = $derived.by(() => {
		const st = (run as WorkflowRunDetail | null)?.status;
		return st === 'running' ? 'running' : st === 'waiting' ? 'waiting' : st === 'finished' ? 'finished' : st === 'failed' ? 'failed' : st === 'cancelled' ? 'cancelled' : 'pending';
	});
</script>

<section class="run" aria-labelledby="run-heading" data-slot="workflow-run">
	{#if chrome && back}<p><a class="back" href={back}>Back to runs</a></p>{/if}
	{#if run && runHref && run.parent_run_id}
		<!-- IMM-3557: a child run keeps the page's top and grows the trail above it, on Home's pane too. -->
		<WorkflowRunBreadcrumb {projectID} {run} back={chrome ? back : undefined} {runHref} bind:up />
	{/if}
	{#if missing}
		<p role="alert">There is no such run in this project.</p>
	{:else if error && !run}
		<p class="error" role="alert">{error}</p>
	{:else if !run}
		<p role="status">Loading run…</p>
	{:else}
		<header class="head">
			<div class="row">
				<h2 id="run-heading" class:visually-hidden={!chrome}>{run.workflow_name}</h2>
				<span class="status" data-status={run.status} data-testid="run-status">
					<RunPill state={runState} glyphOnly /><span class="status-word">{run.status === 'waiting' ? (narrow.current ? 'Waiting' : 'Waiting for approval') : run.status === 'pending' ? 'Pending' : run.status.charAt(0).toUpperCase() + run.status.slice(1)}</span>
				</span>
				<!-- IMM-3236: a run in Auto-accept edits or Auto says so. -->
				<RunModeChip mode={run.permission_mode} />
				{#if gateCount > 0}
					<!-- IMM-3549: the gates waiting under this run open in a panel, so the graph starts right under the header. -->
					<button bind:this={gateButton} type="button" class="button gate-button" data-testid="answer-gates" aria-expanded={gatesOpen} aria-controls="run-gates" onclick={() => (gatesOpen = !gatesOpen)}>
						<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M2.5 14V3M13.5 14V3M2.5 5.5h11M2.5 10h11" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /></svg>
						Answer gate <span class="n">({gateCount})</span>
					</button>
				{/if}
				<!-- IMM-3556: the graph puts the step buttons and Executed only here. -->
				<span class="follow-slot" bind:this={followSlot}></span>
				{#if run.workflow_id && editorHref?.(run.workflow_id)}
					<!-- IMM-3553: the run's own workflow in the editor (a child run's is its own); the pencil alone on a phone. -->
					<a class="button quiet" href={editorHref(run.workflow_id)} data-testid="edit-workflow" aria-label="Edit workflow">
						<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M2.5 13.5l.7-3L11 2.7a1.4 1.4 0 0 1 2 0l.3.3a1.4 1.4 0 0 1 0 2L5.5 12.8z" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" /></svg>
						{#if !narrow.current}Edit workflow{/if}
					</a>
				{/if}
				{#if canRun && live}
					<button type="button" class="button quiet" onclick={() => ((cancelError = null), (confirming = true))}>
						<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><rect x="3.5" y="3.5" width="9" height="9" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.6" /></svg>
						Cancel run
					</button>
				{/if}
				{#if Object.keys(run.inputs ?? {}).length > 0}
					<span class="inputs-slot"><RunInputsPanel inputs={run.inputs} declared={run.snapshot?.inputs ?? []} /></span>
				{/if}
			</div>
			<p class="meta">Started by {userDirectory.person(run.started_by)} on {when(run.created_at)}{run.finished_at ? `, ended ${when(run.finished_at)}` : ''}</p>
			{#if gatesOpen && gateCount > 0}
				<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
				<div id="run-gates" class="gates" role="region" aria-label="Gates waiting for an answer" data-testid="run-gates" onkeydown={(e) => e.key === 'Escape' && closeGates()}>
					<div class="gates-head">
						<strong>Waiting for an answer</strong>
						<button type="button" class="button" onclick={closeGates}>Close</button>
					</div>
					{#each gates as g (g.id)}
						<WorkflowGateCard gate={g} step={(run.snapshot?.steps ?? []).find((x) => x.id === g.step_id)} canAnswer={canRun} busy={gateBusy} error={gateError} onanswer={(a, c, o) => answer(g.id, a, c, o)} />
					{/each}
					{#each childGates as cg (cg.gate.id)}
						<WorkflowGateCard gate={cg.gate} step={(cg.run.snapshot?.steps ?? []).find((x) => x.id === cg.gate.step_id)} where={cg.run.workflow_name} canAnswer={canRun} busy={gateBusy} error={gateError} onanswer={(a, c, o) => answer(cg.gate.id, a, c, o, cg.run.id)} />
					{/each}
					{#each unread as u (u.id)}
						<p class="error" role="status" data-testid="gate-unread">A gate is waiting in {u.name}. <a href={runLink(u.id)}>Open that run</a> to answer it.</p>
					{/each}
				</div>
			{/if}
		</header>
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		{#if run.error}<p class="error" role="alert">{run.error}</p>{/if}
		{#if (run.snapshot?.steps ?? []).length > 0}
			<h3 class="visually-hidden">Graph</h3>
			<WorkflowRunGraph {run} toolbar={followSlot} bind:panelOpen {runHref} {sessionHrefOf} {projectID} read={(id) => reg.get(id)} {pollMs} answer={canRun ? (rid, eid, a, c, o) => answer(eid, a, c, o, rid) : undefined} {gateBusy} {gateError} />
		{/if}
		{#if tooLarge}
			<h3>Outputs</h3>
			<p class="error" role="alert">The outputs are too large to store (over 64 KiB), so none were kept for this run.</p>
		{:else if declared.length > 0}
			<h3>Outputs</h3>
			<dl aria-label="Run outputs">
				{#each declared as o (o.name)}
					<dt>{o.label}</dt>
					<dd><pre class="value" class:none={o.value === null || o.value === undefined}>{shown(o.value)}</pre></dd>
				{/each}
			</dl>
		{/if}
		<h3>Steps</h3>
		{#if (run.steps ?? []).length === 0}
			<p>{live ? 'No step has started yet.' : 'No steps ran.'}</p>
		{:else}
			<ol aria-label="Step executions">
				{#each run.steps ?? [] as s (s.id)}
					<li>
						<p class="step-head"><strong>{s.step_name}</strong> <span class="status" data-status={s.status}>{s.status}</span></p>
						<p class="meta">Answer: {s.answer || 'not answered yet'}</p>
						{#if s.error}<p class="error">{s.error}</p>{/if}
						{#if s.output !== undefined && s.output !== null}
							<details>
								<summary>Output<span class="sr-only"> of {s.step_name}</span></summary>
								<pre>{pretty(s.output)}</pre>
							</details>
						{/if}
						{#if runHref && latest.has(s.id)}
							{@const v = graph?.steps[s.step_id]}
							{#if v?.items && v.items.list.length > 0}
								<WorkflowRunItems items={v.items} name={s.step_name} {runHref} />
							{:else if v?.child}
								<a class="session" href={runHref(v.child.id)}>Open run {v.child.workflowName} ({v.child.status})</a>
							{/if}
						{/if}
						{#if s.session_id}
							<a class="session" href={sessionHrefOf(s.session_id)}>Open session<span class="sr-only"> of {s.step_name}</span></a>
						{/if}
					</li>
				{/each}
			</ol>
		{/if}
	{/if}
</section>

{#if confirming && run}
	<ConfirmDialog title="Cancel this run?" confirmLabel="Cancel run" busyLabel="Cancelling…" cancelLabel="Keep running" {busy} oncancel={() => (confirming = false)} onconfirm={cancel}>
		<p>The current step stops and the run ends as cancelled.</p>
		{#if cancelError}<p class="error" role="alert">{cancelError}</p>{/if}
	</ConfirmDialog>
{/if}

<style>
	.run {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}
	h2,
	h3,
	p {
		margin: 0;
	}
	.back,
	.session {
		display: inline-flex;
		align-items: center;
		min-height: 44px;
	}
	.button {
		display: inline-flex;
		align-items: center;
		gap: 0.3125rem;
		min-height: var(--control-h);
		min-width: 44px;
	}

	.button .n {
		color: var(--ink-dim);
		font-variant-numeric: tabular-nums;
	}

	/* IMM-3549: the header: one status line and the meta line, the inputs toggle at its right end. */
	.head {
		position: relative;
		display: grid;
		gap: 0.1875rem;
		min-width: 0;
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem;
		min-width: 0;
	}

	.follow-slot {
		display: contents;
	}

	.status {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
		font-weight: var(--font-semibold);
	}

	.status[data-status='waiting'] {
		color: var(--tone-amber);
	}

	.status[data-status='running'] {
		color: var(--tone-blue);
	}

	/* At the header's top right, whatever wraps beside it; its panel floats over the graph. */
	.head > .row:first-child {
		padding-right: 7rem;
	}

	.inputs-slot {
		position: absolute;
		top: 0;
		right: 0;
		z-index: 26;
	}

	/* The gates under the header, over the graph, as a panel that scrolls on its own. */
	.gates {
		position: absolute;
		top: 100%;
		left: 0;
		z-index: 25;
		display: grid;
		gap: var(--space-s, 0.5rem);
		width: min(40rem, 100%);
		max-height: 70vh;
		overflow: auto;
		margin-top: 0.25rem;
		padding: 0.625rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-s, var(--radius-xs));
		background: var(--surface-raised);
		box-shadow: 0 2px 12px var(--shadow);
	}

	.gates-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
	}
	.meta {
		color: var(--ink-dim);
		overflow-wrap: anywhere;
	}
	.error {
		color: var(--tone-red);
		overflow-wrap: anywhere;
	}
	.value {
		margin: 0;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	.value.none {
		color: var(--ink-dim);
	}
	.status[data-status='failed'] {
		color: var(--tone-red);
	}

	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
	ol {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--space-s, 0.5rem);
	}
	li {
		display: grid;
		gap: var(--space-xs, 0.25rem);
		padding: var(--space-s, 0.5rem);
		border: var(--edge-width) solid var(--border);
		border-radius: var(--radius-xs);
		min-width: 0;
	}
	summary {
		display: flex;
		align-items: center;
		min-height: 44px;
	}
	pre {
		margin: 0;
		overflow-x: auto;
		max-width: 100%;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	dl {
		margin: 0;
		display: grid;
		gap: var(--space-xs, 0.25rem);
		overflow-wrap: anywhere;
	}
	dd {
		margin: 0;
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

<script lang="ts">
	import { onDestroy, onMount, untrack } from 'svelte';
	import type { WorkflowRunDetail } from '$lib/api/workflowRuns';
	import { narrow } from '$lib/narrow.svelte';
	import { sessionHref } from '$lib/sessions';
	import { deriveRunGraph, stateLabel } from '$lib/workflowRunState';
	import FlowGraph, { type GraphRun } from './workflowEditor/FlowGraph.svelte';
	import type { GateAnswer } from './workflowEditor/RunStepMenu.svelte';
	import RunStepPanel from './workflowEditor/RunStepPanel.svelte';
	import RunPill from './workflowEditor/RunPill.svelte';
	import type { StepRunState } from '$lib/workflowRunState';
	import { ChildRuns } from './workflowEditor/childRuns.svelte';
	import { fromSnapshot } from './workflowEditor/fromSnapshot';
	import { UNTITLED, type StepNode } from './workflowEditor/flow';
	import { runGraph, type CardRun } from './workflowEditor/runGraph';
	import { steps as flowSteps } from './workflowEditor/flow';
	import { loadRunView, saveRunView } from './runViewState';

	/**
	 * A run's picture (IMM-3248, was IMM-3174): the run's own snapshot drawn on the new editor's graph (FlowGraph, run
	 * mode, read-only) through fromSnapshot, each card in its state in the run (runGraph.ts), with the editor's item
	 * strips, output nodes, taken routes and hover menus. Nothing here reads the live workflow: editing it never changes
	 * a run's picture. A for-each body is drawn from its selected item's child run, read and polled (ChildRuns, shared
	 * with the editor page) through `read`; without `read` the bodies show the snapshot's own. A step's details (IMM-3549:
	 * RunStepPanel, was a hover menu) have its output, its error and its session; a gate is answered in the page's gate cards (WorkflowGateCard,
	 * which hold the Workflows: Run gating).
	 *
	 * IMM-3549: the cards are compact (type, state, title, outputs on one line) and the graph fills its pane, scrolling
	 * sideways when a card is wider than it (with fades at the edges that have more). A press on a card opens its details
	 * in RunStepPanel (a side panel, a bottom sheet on a phone): its stream, prompt, times, output or error, a waiting
	 * gate's answers (when `answer` is given) and its child run. A legend of the states leads the Collapse all bar.
	 *
	 * A snapshot fromSnapshot can't represent (it gives `reasons`) is not drawn: a plain ordered list of its steps with
	 * their states and session links stands in, with why, so the page is never blank.
	 */
	let {
		run,
		runHref,
		read,
		pollMs = 3000,
		sessionHrefOf = sessionHref,
		projectID = '',
		organization,
		answer,
		gateBusy = false,
		gateError = null,
		panelOpen = $bindable(false)
	}: {
		run: Pick<WorkflowRunDetail, 'status' | 'snapshot' | 'steps'> & { workflow_id?: string } & { id?: string; children?: WorkflowRunDetail['children'] };
		runHref?: (runID: string) => string;
		/** Reads a child run (a for-each item's) for its body; unset, none is read. */
		read?: (runID: string) => Promise<WorkflowRunDetail>;
		pollMs?: number;
		/** A step session's link (IMM-3342). */
		sessionHrefOf?: (id: string) => string;
		/** IMM-3549: the project (and its organization) the step sessions are in, for the details panel's stream. */
		projectID?: string;
		organization?: string;
		/** IMM-3549: answers a waiting gate from the details panel: the run it waits in, its execution, the answer. Unset, none is offered. */
		answer?: (runID: string, executionID: string, answerID: string, comment: string, output: Record<string, unknown>) => void;
		gateBusy?: boolean;
		gateError?: string | null;
		/** IMM-3557: whether a step's details are open, for the page's Escape (it goes up a level only when none is). */
		panelOpen?: boolean;
	} = $props();

	const built = $derived(fromSnapshot(run.snapshot ?? { steps: [], links: [] }));
	const snapSteps = $derived(run.snapshot?.steps ?? []);
	const drawn = $derived(built.reasons.length === 0 && built.flow.rows.length > 0);
	const states = $derived(deriveRunGraph(run));

	// IMM-3229: each for-each's picked item, by selection key; unpicked shows runGraph's default.
	// IMM-3557: and what was open when the page last went into a child run of this one, restored here.
	const restore = untrack(() => loadRunView(run.id));
	let picks: Record<string, number> = $state(restore?.picks ?? {});
	const kids = new ChildRuns((id) => (read ? read(id) : Promise.reject(new Error('No reader'))), untrack(() => pollMs));
	const shown = $derived(drawn ? runGraph(built.flow, (id) => built.ids.steps.get(id), { ...run, children: run.children ?? null }, { children: kids.children, selected: picks }) : null);
	$effect(() => {
		const follow = read ? (shown?.follow ?? []) : [];
		untrack(() => kids.watch(follow));
	});

	// The time now, ticking each second while the run is live, for the times so far.
	let now = $state(Date.now());
	const live = $derived(['pending', 'running', 'waiting'].includes(run.status));
	$effect(() => {
		if (!live) return;
		now = Date.now();
		const t = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(t);
	});
	onMount(() => narrow.watch());
	onDestroy(() => kids.reset());

	// IMM-3549: the card whose details are open: its step, and the run its executions are of (a body card's item run).
	let opened = $state<{ step: StepNode; run?: string; card: CardRun } | null>(null);
	/** The open card as the latest read has it; the one it was opened with while the graph no longer shows that item. */
	const openCard = $derived.by(() => {
		if (!opened) return null;
		const now = shown?.cards[opened.step.id];
		return now && now.runID === opened.run ? now : opened.card;
	});
	let returnFocus: HTMLElement | null = null;
	let restoredStep = restore?.step === undefined;
	$effect(() => {
		if (restoredStep || !shown) return;
		restoredStep = true;
		const want = restore?.step;
		const step = want ? flowSteps(built.flow).find((x) => x.id === want.id) : undefined;
		const card = want && shown.cards[want.id];
		if (step && card && card.runID === want?.run) untrack(() => (opened = { step, run: card.runID, card }));
	});
	$effect(() => {
		panelOpen = opened !== null;
	});
	$effect(() => {
		saveRunView(run.id, { picks, step: opened ? { id: opened.step.id, run: opened.run } : undefined });
	});
	function openStep(step: StepNode, card: CardRun) {
		if (!opened) returnFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
		opened = { step, run: card.runID, card };
	}
	function closeStep() {
		opened = null;
		const back = returnFocus;
		returnFocus = null;
		if (back?.isConnected) back.focus();
	}
	const gateOf = (card: CardRun): GateAnswer | undefined => {
		const last = card.last;
		if (!answer || card.state !== 'waiting' || !last || last.status !== 'waiting' || last.step_kind !== 'approval') return undefined;
		const runID = card.runID ?? run.id ?? '';
		return { step: card.step, busy: gateBusy, error: gateError, onanswer: (a, c, o) => answer(runID, last.id, a, c, o) };
	};

	const graphRun = $derived<GraphRun | undefined>(
		shown
			? {
					graph: shown,
					now,
					open: openStep,
					opened: opened ? { step: opened.step.id, run: opened.run } : undefined,
					compact: true,
					runHref,
					childErrors: kids.errors,
					answerOf: (id) => built.ids.answers.get(id),
					onitem: (key, index) => (picks = { ...picks, [key]: index })
				}
			: undefined
	);

	// IMM-3549: fades at the sides that have more of the graph, while it scrolls sideways.
	let viewport: HTMLDivElement | undefined = $state();
	let more = $state({ left: false, right: false });
	function measure() {
		const v = viewport;
		if (!v) return;
		more = { left: v.scrollLeft > 1, right: v.scrollLeft + v.clientWidth < v.scrollWidth - 1 };
	}
	$effect(() => {
		const v = viewport;
		if (!v) return;
		measure();
		const ro = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
		ro?.observe(v);
		if (v.firstElementChild) ro?.observe(v.firstElementChild);
		const g = v.querySelector('.graph');
		if (g) ro?.observe(g);
		return () => ro?.disconnect();
	});
	const LEGEND: StepRunState[] = ['running', 'waiting', 'finished', 'failed', 'skipped', 'pending'];
	/**
	 * IMM-3548: a callee's name as this run recorded it, never a live lookup: the snapshot's `called` map (the top run's,
	 * D6), then the step's own recorded name, then a child run's workflow name from the run read; unknown reads "(none)".
	 */
	const calleeName = (id: string): string | undefined =>
		run.snapshot?.called?.[id]?.name ||
		allSteps(snapSteps).find((s) => s.call_workflow_id === id && s.call_workflow_name)?.call_workflow_name ||
		(run.children ?? []).find((c) => c.workflow_id === id)?.workflow_name ||
		undefined;
	const noop = () => {};
	type SnapStep = (typeof snapSteps)[number];
	/** IMM-3549: the snapshot's steps at every depth (a for-each's body holds its own), so a body's Workflow step is named too. */
	function allSteps(list: readonly SnapStep[]): SnapStep[] {
		return list.flatMap((s) => [s, ...allSteps((s.body?.steps ?? []) as SnapStep[])]);
	}

	/** The steps in snapshot order with their state, for the list that stands in when the graph can't be drawn. */
	const ordered = $derived([...snapSteps].sort((a, b) => (a.position ?? 0) - (b.position ?? 0)));
	const sessionOf = (stepID: string) => [...(run.steps ?? [])].reverse().find((e) => e.step_id === stepID && e.session_id)?.session_id;
</script>

{#snippet legend()}
	<ul class="legend" aria-label="States">
		{#each LEGEND as st (st)}<li><RunPill state={st} /></li>{/each}
	</ul>
{/snippet}


{#if states.running.length > 1}
	<p class="parallel" role="status" data-testid="run-parallel">{states.running.length} steps running in parallel: {states.running.map((id) => snapSteps.find((x) => x.id === id)?.name ?? 'a step').join(', ')}.</p>
{/if}
{#if drawn}
	<div class="frame" class:more-left={more.left} class:more-right={more.right}>
	<div class="viewport" bind:this={viewport} onscroll={measure} data-testid="run-graph" role="group" aria-label="Graph of the run. The list of step executions below has the same information.">
		<FlowGraph
			flow={built.flow}
			readonly
			collapseKey={run.workflow_id}
			{calleeName}
			run={graphRun}
			phone={narrow.current}
			onchange={noop}
			ondelete={noop}
			onmove={noop}
			onadd={noop}
			onrowchange={noop}
			onforeach={noop}
			onremoveforeach={noop}
			ongiveoutcomes={noop}
			onthen={noop}
			barStart={legend} />
	</div>
	</div>
	{#if opened && openCard}
		<RunStepPanel step={opened.step} card={openCard} {now} {projectID} {organization} calleeName={opened.step.callWorkflowId ? calleeName(opened.step.callWorkflowId) : undefined} gate={gateOf(openCard)} phone={narrow.current} {runHref} {sessionHrefOf} onclose={closeStep} />
	{/if}
{:else}
	<!-- IMM-3248: the snapshot can't be drawn faithfully, so its steps are listed in order with their states. -->
	<div class="fallback" data-testid="run-steps-fallback">
		{#if built.reasons.length > 0}<p class="note" role="note">{built.reasons.join(' ')} Its steps are listed instead.</p>{/if}
		{#if ordered.length === 0}
			<p>This run's snapshot has no steps.</p>
		{:else}
			<ol aria-label="Steps of the run">
				{#each ordered as s, i (i)}
					{@const v = states.steps[s.id]}
					{@const sid = sessionOf(s.id)}
					<li data-step-state={v?.state}>
						<strong>{s.name || UNTITLED}</strong>
						<span class="state {v?.state}">{v ? stateLabel[v.state] : ''}</span>
						{#if sid}<a href={sessionHrefOf(sid)}>Open session<span class="sr-only"> of {s.name}</span></a>{/if}
					</li>
				{/each}
			</ol>
		{/if}
	</div>
{/if}

<style>
	.parallel {
		margin: 0 0 var(--space-xs, 0.25rem);
		color: var(--ink-dim);
	}
	/* IMM-3549: the graph spans its pane, with no frame and no height cap; a graph wider than the pane scrolls sideways
	   inside it, with a fade at each side that has more. */
	.frame {
		position: relative;
		min-width: 0;
	}

	.viewport {
		position: relative;
		overflow-x: auto;
		overflow-y: hidden;
		min-height: 200px;
		padding-bottom: 0.5rem;
		border-top: var(--edge-width) solid var(--divider);
	}

	.frame::before,
	.frame::after {
		content: '';
		position: absolute;
		top: 2.5rem;
		bottom: 0.5rem;
		z-index: 4;
		width: 2.5rem;
		pointer-events: none;
		opacity: 0;
		transition: opacity 160ms ease;
	}

	.frame::before {
		left: 0;
		background: linear-gradient(90deg, var(--page), transparent);
	}

	.frame::after {
		right: 0;
		background: linear-gradient(270deg, var(--page), transparent);
	}

	.frame.more-left::before,
	.frame.more-right::after {
		opacity: 1;
	}

	.legend {
		display: flex;
		flex-wrap: wrap;
		gap: 0.125rem 0.625rem;
		margin: 0;
		padding: 0.25rem 0 0;
		list-style: none;
		font-size: 0.6875rem;
	}

	.legend li {
		display: inline-flex;
		min-height: 0;
	}
	.fallback {
		display: grid;
		gap: var(--space-xs, 0.25rem);
		min-width: 0;
	}
	.fallback p {
		margin: 0;
	}
	.note {
		color: var(--ink-dim);
		overflow-wrap: anywhere;
	}
	ol {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--space-xs, 0.25rem);
	}
	li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		min-height: 44px;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.state {
		color: var(--ink-dim);
	}
	.state.failed {
		color: var(--tone-red);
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

<script lang="ts">
	import { onDestroy, onMount, untrack } from 'svelte';
	import type { WorkflowRunDetail } from '$lib/api/workflowRuns';
	import { narrow } from '$lib/narrow.svelte';
	import { sessionHref } from '$lib/sessions';
	import { deriveRunGraph, stateLabel } from '$lib/workflowRunState';
	import MinimalGraph from './workflowEditor/MinimalGraph.svelte';
	import ItemStrip from './workflowEditor/ItemStrip.svelte';
	import PassPicker from './workflowEditor/PassPicker.svelte';
	import RunFollow from './workflowEditor/RunFollow.svelte';
	import { runStops } from './workflowEditor/runSteps';
	import StepStateButton from './workflowEditor/StepStateButton.svelte';
	import { graphModel, type GraphScope } from './workflowEditor/graphModel';
	import { routeKey, takenRoute } from './workflowEditor/branches';
	import type { GateAnswer } from './workflowEditor/RunStepMenu.svelte';
	import RunStepPanel from './workflowEditor/RunStepPanel.svelte';
	import { ChildRuns } from './workflowEditor/childRuns.svelte';
	import { fromSnapshot } from './workflowEditor/fromSnapshot';
	import { UNTITLED, bodyOf, type Flow, type Row, type StepNode } from './workflowEditor/flow';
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
	 * IMM-3553: the picture is the minimal graph (MinimalGraph, IMM-3552) with the run on top: a card's state icon trails its
	 * title, the path taken is solid ink with filled port dots and every other line faint dashes, a reached End or Fail is
	 * lit, and a for-each's header holds the pass strip. The graph's seams (cardTrail, cardClass, lineClass, termLit,
	 * portTaken, frameHead) carry it; IMM-3556 adds `only` and `answerOf` to the same graph.
	 *
	 * IMM-3549: the cards are compact (type, state, title, outputs on one line) and the graph fills its pane, scrolling
	 * sideways when a card is wider than it (with fades at the edges that have more). A press on a card opens its details
	 * in RunStepPanel (a side panel, a bottom sheet on a phone): its stream, prompt, times, output or error, a waiting
	 * gate's answers (when `answer` is given) and its child run.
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
		panelOpen = $bindable(false),
		toolbar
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
		/** IMM-3556: where the step buttons and Executed only go (the page's top bar); unset, they sit above the graph. */
		toolbar?: HTMLElement | null;
	} = $props();

	const built = $derived(fromSnapshot(run.snapshot ?? { steps: [], links: [] }));
	const snapSteps = $derived(run.snapshot?.steps ?? []);
	const drawn = $derived(built.reasons.length === 0 && built.flow.rows.length > 0);
	const states = $derived(deriveRunGraph(run));

	// IMM-3229: each for-each's picked item, by selection key; unpicked shows runGraph's default.
	// IMM-3557: and what was open when the page last went into a child run of this one, restored here.
	const restore = untrack(() => loadRunView(run.id));
	let picks: Record<string, number> = $state(restore?.picks ?? {});
	let executedOnly = $state(restore?.executedOnly ?? false);
	const kids = new ChildRuns((id) => (read ? read(id) : Promise.reject(new Error('No reader'))), untrack(() => pollMs));
	const shown = $derived(drawn ? runGraph(built.flow, (id) => built.ids.steps.get(id), { ...run, children: run.children ?? null }, { children: kids.children, selected: picks }) : null);
	// IMM-3556: the order the run's steps ran in needs every pass's run, not only the shown ones.
	const order = $derived(drawn ? runStops(built.flow, (id) => built.ids.steps.get(id), { ...run, children: run.children ?? null }, kids.children) : { stops: [], need: [] });
	$effect(() => {
		const follow = read ? [...(shown?.follow ?? []), ...order.need] : [];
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
	/** IMM-3556: the selection moved by the step buttons (or on opening): the panel does not take focus from the button. */
	let quiet = $state(false);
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
		saveRunView(run.id, { picks, executedOnly, step: opened ? { id: opened.step.id, run: opened.run } : undefined });
	});
	function openStep(step: StepNode, card: CardRun, quietly = false) {
		quiet = quietly;
		// Focus goes back to what opened it: not the page, and not the panel itself (a step button moves the selection with it focused).
		const from = document.activeElement;
		if (from instanceof HTMLElement && from !== document.body && !from.closest('[data-testid="run-step-panel"]')) returnFocus = from;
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

	/** The graph's cards: a Workflow step is titled by what it runs, as the run recorded it; its own name is in the details. */
	const drawnFlow = $derived.by((): Flow => {
		const retitle = (rows: Row[]): Row[] =>
			rows.map((r) => ({
				...r,
				steps: r.steps.map((x) => (x.kind === 'workflow' && x.callWorkflowId ? { ...x, title: `Run workflow: ${calleeName(x.callWorkflowId)?.trim() || '(none)'}` } : x)),
				forEach: r.forEach?.body ? { ...r.forEach, body: retitle(r.forEach.body) } : r.forEach
			}));
		return { rows: retitle(built.flow.rows) };
	});

	/** Every step's route the run took (a step that finished without naming an answer took its own route). */
	const taken = $derived.by(() => {
		const out = new Set<string>();
		if (!shown) return out;
		for (const st of flowSteps(built.flow)) {
			const card = shown.cards[st.id];
			const t = takenRoute(st, card, (id) => built.ids.answers.get(id));
			if (t !== undefined) out.add(routeKey(st.id, t));
			else if (card?.state === 'finished') out.add(routeKey(st.id, null));
		}
		return out;
	});
	const scopes = (m: GraphScope): GraphScope[] => [m, ...m.nodes.flatMap((n) => (n.inner ? scopes(n.inner) : []))];
	const edges = $derived(shown ? scopes(graphModel(drawnFlow)).flatMap((sc) => sc.edges) : []);
	/** The edges the run took: their route was taken, a failed step's way to Fail, or a Start into a step that ran. */
	const takenEdges = $derived(edges.filter((e) => taken.has(e.key.split('>')[0]) || (e.fail && shown?.cards[e.from]?.state === 'failed') || (e.from.endsWith('#start') && started(shown?.cards[e.to]))));
	const takenKeys = $derived(new Set(takenEdges.map((e) => e.key)));
	const reached = $derived(new Set(takenEdges.map((e) => e.to)));
	const lineClass = (key: string) => (takenKeys.has(key) ? 'taken' : 'idle');
	/** The room a card's trail takes: the state icon, the open-run link, a running step's time, a repeated step's count. */
	const trailWidth = (id: string) => {
		const c = shown?.cards[id];
		return c ? 22 + (c.view.child && runHref ? 16 : 0) + (c.state === 'running' || c.loading ? 40 : 0) + (c.rounds > 1 ? 22 : 0) : 0;
	};
	const portTaken = (key: string) => taken.has(key);
	/** A step has started: it ran, or (a call form's Workflow card) its pass did. */
	const started = (c: { last?: unknown; called?: boolean } | undefined) => c?.last !== undefined || c?.called === true;
	/**
	 * IMM-3600: a Repeat's note on its loop line: the round it is in, of the most it may go. The loop line is the one from
	 * the row's last step; the rows are matched by the step whose id it leaves.
	 */
	const repeatNote = $derived.by(() => {
		const out = new Map<string, string>();
		if (!shown) return out;
		const walkRows = (rows: Row[]) => {
			for (const r of rows) {
				if (r.forEach) walkRows(bodyOf(r.forEach));
				const st = r.repeat ? shown.rows[r.id] : undefined;
				const last = r.steps[r.steps.length - 1];
				if (st?.kind === 'repeat' && last && st.rounds > 0) out.set(last.id, `round ${st.rounds} of ${st.max}`);
			}
		};
		walkRows(built.flow.rows);
		return out;
	});
	/** A loop line's key is the route key of the step it leaves, then maybe the target. */
	const lineLabel = (key: string) => {
		for (const [id, note] of repeatNote) if (key.startsWith(`${id}:`) || key.startsWith(`${id}>`)) return note;
		return undefined;
	};
	/** Start is lit once anything ran; End and Fail once a taken route leads to them. */
	const termLit = (id: string) => (id.endsWith('#start') ? Object.values(shown?.cards ?? {}).some(started) : reached.has(id));
	const isOpened = (id: string) => opened !== null && opened.step.id === id && shown?.cards[id]?.runID === opened.run;
	const cardClass = (id: string) => {
		const c = shown?.cards[id];
		return c ? `run-${c.state}${isOpened(id) ? ' opened' : ''}` : undefined;
	};
	const frameClass = (rowId: string) => {
		const st = shown?.rows[rowId];
		return st?.kind === 'foreach' && st.card ? `run-${st.card.state}` : undefined;
	};
	const stepOf = (id: string) => flowSteps(built.flow).find((x) => x.id === id);
	function openById(id: string | null, quietly = false) {
		const card = id ? shown?.cards[id] : undefined;
		const step = id ? stepOf(id) : undefined;
		if (step && card) openStep(step, card, quietly);
	}

	// IMM-3556: following the run: the steps in the order they ran, and the one open.
	const stops = $derived(order.stops);
	const at = $derived(opened ? stops.findIndex((s) => s.id === opened!.step.id && s.runID === opened!.run) : -1);
	const nameOf = (i: number) => {
		const s = stops[i];
		const pass = s?.passes.at(-1);
		return s ? `${stepOf(s.id)?.title || UNTITLED}${pass ? ` (pass ${pass.index + 1})` : ''}` : '';
	};
	/** Opens a stop, switching the passes it is in to show it. */
	function selectStop(i: number) {
		const s = stops[i];
		if (!s) return;
		if (s.passes.length > 0) picks = { ...picks, ...Object.fromEntries(s.passes.map((p) => [p.key, p.index])) };
		openById(s.id, true);
	}
	/** Choosing a pass shows it and selects its first step. */
	function choosePass(key: string | undefined, index: number) {
		if (!key) return;
		picks = { ...picks, [key]: index };
		const first = stops.findIndex((s) => s.passes.some((p) => p.key === key && p.index === index));
		if (first >= 0) selectStop(first);
	}
	// Each level opens with its first step selected, unless the page went into a child run and back (restored above).
	let autoOpened = restore !== undefined;
	$effect(() => {
		if (autoOpened || !shown || stops.length === 0) return;
		autoOpened = true;
		untrack(() => selectStop(0));
	});
	const last = $derived(stops.length - 1);
	const prevLabel = $derived(at > 0 ? `Previous step: ${nameOf(at - 1)}` : undefined);
	const nextLabel = $derived(at < last && stops.length > 0 ? `Next step: ${nameOf(at + 1)}` : undefined);
	const currentLabel = $derived(at !== last && stops.length > 0 ? `Current step: ${nameOf(last)}` : undefined);
	/** Executed only: the steps that ran in what is shown, each keeping the one answer it gave. */
	const only = $derived(executedOnly && shown ? new Set(Object.entries(shown.cards).filter(([, c]) => c.last !== undefined).map(([id]) => id)) : undefined);
	const answerOf = $derived.by(() => {
		if (!executedOnly) return undefined;
		return (id: string): string | null | undefined => {
			const c = shown?.cards[id];
			return c?.last?.answer?.trim() || (c?.state === 'finished' ? null : undefined);
		};
	});
	/** Moves a node into another element (the page's top bar), and takes it out again when it goes. */
	function portal(node: HTMLElement, target: HTMLElement | null | undefined) {
		const move = (t: HTMLElement | null | undefined) => t && t.appendChild(node);
		move(target);
		return { update: move, destroy: () => node.remove() };
	}
	const itemsOf = (rowId: string) => {
		const r = shown?.rows[rowId];
		return r?.kind === 'foreach' ? r : undefined;
	};

	// IMM-3549: fades at the sides that have more of the graph, while it scrolls sideways.
	let viewport: HTMLDivElement | undefined = $state();
	let more = $state({ left: false, right: false });
	/** The graph's own pane is what scrolls (MinimalGraph). */
	const paneOf = () => viewport?.querySelector<HTMLElement>('[data-testid="minimal-graph"]');
	function measure() {
		const v = paneOf();
		if (!v) return;
		more = { left: v.scrollLeft > 1, right: v.scrollLeft + v.clientWidth < v.scrollWidth - 1 };
	}
	$effect(() => {
		const v = paneOf();
		if (!v) return;
		measure();
		v.addEventListener('scroll', measure, { passive: true });
		const ro = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
		ro?.observe(v);
		if (v.firstElementChild) ro?.observe(v.firstElementChild);
		return () => {
			v.removeEventListener('scroll', measure);
			ro?.disconnect();
		};
	});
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

{#snippet trail(step: StepNode)}
	{@const card = shown?.cards[step.id]}
	{#if card}
		{@const child = step.kind === 'workflow' ? card.view.child : undefined}
		{#if child && runHref}<a class="open-run" href={runHref(child.id)} title="Open the run of {child.workflowName}" aria-label="Open the run of {child.workflowName}" data-testid="open-child-run"><svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6.5 3H3.5A1.5 1.5 0 0 0 2 4.5v8A1.5 1.5 0 0 0 3.5 14h8a1.5 1.5 0 0 0 1.5-1.5v-3M9 2h5v5M14 2L7.5 8.5" /></svg></a>{/if}
		<StepStateButton title={step.title} run={card} {now} opened={isOpened(step.id)} onopen={() => openById(step.id)} />
	{/if}
{/snippet}

{#snippet passes(rowId: string)}
	{@const r = itemsOf(rowId)}
	{#if r}
		{@const list = r.items?.list ?? []}
		<span class="runline" data-testid="frame-run" data-run-state={r.card?.state}>
			{#if list.length > 0}
				{#if list.length > 5}
					<PassPicker items={list} selected={r.selected} label="Passes of {rowId}" onselect={(i) => choosePass(r.key, i)} />
				{:else}
					<ItemStrip items={list} selected={r.selected} label="Passes of {rowId}" phone={narrow.current} compact onselect={(i) => choosePass(r.key, i)} />
				{/if}
				{#if r.selected !== undefined}<span data-testid="pass-of">Pass {r.selected + 1} of {r.items?.total ?? list.length}</span>{/if}
			{:else if r.card}
				{r.card.label}
			{/if}
			{#if r.waiting}
				{#if runHref}<a class="frame-link" href={runHref(r.waiting.runID)} data-testid="frame-run-waiting">Pass {r.waiting.index + 1} needs an answer</a>{:else}<span data-testid="frame-run-waiting">Pass {r.waiting.index + 1} needs an answer</span>{/if}
			{/if}
			{#if r.call?.runID && runHref}<a class="frame-link" href={runHref(r.call.runID)} data-testid="open-item-run">Open pass {r.call.index + 1}</a>{/if}
		</span>
	{/if}
{/snippet}


{#if states.running.length > 1}
	<p class="parallel" role="status" data-testid="run-parallel">{states.running.length} steps running in parallel: {states.running.map((id) => snapSteps.find((x) => x.id === id)?.name ?? 'a step').join(', ')}.</p>
{/if}
{#if drawn}
	<span class="follow-bar" use:portal={toolbar}>
		<RunFollow prev={prevLabel} next={nextLabel} current={currentLabel} {executedOnly} announce={opened ? `Selected step: ${at >= 0 ? nameOf(at) : opened.step.title}` : ''} onprev={() => selectStop(at - 1)} onnext={() => selectStop(at + 1)} oncurrent={() => selectStop(last)} ontoggle={(on) => (executedOnly = on)} />
	</span>
	<div class="frame" class:more-left={more.left} class:more-right={more.right}>
	<div class="viewport" bind:this={viewport} data-testid="run-graph" role="group" aria-label="Graph of the run. The list of step executions below has the same information.">
		<MinimalGraph
			flow={drawnFlow}
			readonly
			selected={null}
			onselect={(id) => openById(id)}
			{only}
			{answerOf}
			cardTrail={trail}
			{cardClass}
			{lineClass}
			{termLit}
			{portTaken}
			{trailWidth}
			{lineLabel}
			{frameClass}
			frameHead={passes} />
	</div>
	</div>
	{#if opened && openCard}
		<RunStepPanel step={opened.step} card={openCard} {now} {projectID} {organization} calleeName={opened.step.callWorkflowId ? calleeName(opened.step.callWorkflowId) : undefined} gate={gateOf(openCard)} phone={narrow.current} {runHref} {sessionHrefOf} autofocus={!quiet} onclose={closeStep} />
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
	.follow-bar {
		display: contents;
	}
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
		min-width: 0;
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

	.runline {
		display: inline-flex;
		align-items: center;
		gap: 0.375rem;
		min-width: 0;
		font-weight: normal;
	}

	.runline[data-run-state='running'] {
		color: var(--tone-blue);
	}

	.runline[data-run-state='waiting'] {
		color: var(--tone-amber);
	}

	.runline[data-run-state='failed'] {
		color: var(--red);
	}

	.frame-link {
		color: inherit;
	}

	:global(.open-run) {
		display: inline-flex;
		flex: none;
		margin-left: auto;
		margin-right: -0.25rem;
		color: var(--ink-dim);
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

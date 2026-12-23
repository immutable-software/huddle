<script lang="ts">
	import { tick } from 'svelte';
	import { inertOutside } from '$lib/inertOutside';
	import { sessionHref } from '$lib/sessions';
	import KindLabel from './KindLabel.svelte';
	import RunPill from './RunPill.svelte';
	import RunStepMenu, { type GateAnswer } from './RunStepMenu.svelte';
	import StepStream from './StepStream.svelte';
	import { elapsed, type CardRun } from './runGraph';
	import { isGate, isWorkflowStep, UNTITLED, type StepNode } from './flow';

	/**
	 * IMM-3549: a step's details in the run view, opened by a press on its compact card: a floating panel at the right of
	 * the page (a bottom sheet on a phone, modal there), as the editor's stream panel floats. Its tabs: Stream (the step's
	 * agent session, read-only), Details (its prompt, times, output or error, and a waiting gate's answers: RunStepMenu)
	 * and Child run (a Workflow step's run). Esc or Close closes it; focus goes into it on open and back on close.
	 */
	let {
		step,
		card,
		now,
		projectID,
		organization,
		calleeName,
		gate,
		phone = false,
		runHref,
		sessionHrefOf = sessionHref,
		autofocus = true,
		onclose
	}: {
		step: StepNode;
		card: CardRun;
		now: number;
		projectID: string;
		organization?: string;
		/** A Workflow step's callee, as the run recorded it. */
		calleeName?: string;
		gate?: GateAnswer;
		phone?: boolean;
		runHref?: (runID: string) => string;
		sessionHrefOf?: (id: string) => string;
		/** IMM-3556: take focus on opening and on another step; off when the step buttons moved the selection. */
		autofocus?: boolean;
		onclose: () => void;
	} = $props();

	const kind = $derived(isGate(step) ? 'approval' : isWorkflowStep(step) ? 'workflow' : 'prompt');
	const title = $derived(step.title || UNTITLED);
	const session = $derived(card.last?.session_id || undefined);
	const child = $derived(card.view.child);
	type Tab = 'stream' | 'details' | 'child';
	const tabs = $derived<{ id: Tab; label: string }[]>([...(session ? [{ id: 'stream' as Tab, label: 'Stream' }] : []), { id: 'details', label: 'Details' }, ...(child ? [{ id: 'child' as Tab, label: 'Child run' }] : [])]);
	/** A running step with a session opens on its stream; anything else on its details. */
	let tab = $state<Tab>('details');
	let lastKey = '';
	$effect(() => {
		const key = `${step.id}:${card.runID ?? ''}`;
		if (key === lastKey) return;
		lastKey = key;
		tab = card.state === 'running' && session ? 'stream' : 'details';
	});
	const shownTab = $derived(tabs.some((t) => t.id === tab) ? tab : 'details');

	let panel: HTMLElement | undefined = $state();
	let heading: HTMLElement | undefined = $state();
	$effect(() => {
		void step.id;
		if (autofocus) void tick().then(() => heading?.focus({ preventScroll: true }));
	});
	$effect(() => {
		if (!phone || !panel) return;
		return inertOutside(panel);
	});
	function keydown(e: KeyboardEvent) {
		if (e.key === 'Escape' && !e.defaultPrevented) {
			e.preventDefault();
			e.stopPropagation();
			onclose();
			return;
		}
		// Arrow keys move between the tabs (the tablist pattern).
		if ((e.key === 'ArrowRight' || e.key === 'ArrowLeft') && e.target instanceof HTMLElement && e.target.getAttribute('role') === 'tab') {
			e.preventDefault();
			const i = tabs.findIndex((t) => t.id === shownTab);
			const next = tabs[(i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length];
			tab = next.id;
			void tick().then(() => panel?.querySelector<HTMLElement>(`[data-tab="${next.id}"]`)?.focus());
		}
	}
	const time = (iso: string | undefined) => (iso ? new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '');
</script>

{#if phone}<button type="button" class="scrim" aria-label="Close the details of {title}" tabindex="-1" onclick={onclose}></button>{/if}
<div bind:this={panel} class="step-panel" class:sheet={phone} role="dialog" aria-modal={phone ? 'true' : undefined} aria-labelledby="step-panel-title" data-testid="run-step-panel" data-run-state={card.state} tabindex="-1" onkeydown={keydown}>
	<header class="head">
		<div class="line">
			<KindLabel {kind} />
			<RunPill state={card.state} detail={card.state === 'running' ? elapsed(card.last?.started_at, undefined, now) : card.last?.finished_at ? `${time(card.last.started_at)} to ${time(card.last.finished_at)}` : ''} rounds={card.rounds} />
			<button type="button" class="close" onclick={onclose}>
				<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" fill="none" /></svg>
				Close
			</button>
		</div>
		<h2 id="step-panel-title" tabindex="-1" bind:this={heading}>{kind === 'workflow' ? `Run workflow: ${calleeName || '(none)'}` : title}</h2>
		{#if kind === 'workflow'}<p class="sub">Step: {title}</p>{/if}
	</header>
	{#if card.last?.error}
		<p class="err" role="alert" data-testid="run-step-panel-error">{card.last.error}</p>
	{/if}
	<div class="tabs" role="tablist" aria-label="Details of {title}">
		{#each tabs as t (t.id)}
			<button type="button" role="tab" id="step-tab-{t.id}" data-tab={t.id} aria-selected={shownTab === t.id} aria-controls="step-tabpanel" tabindex={shownTab === t.id ? 0 : -1} class="tab" onclick={() => (tab = t.id)}>{t.label}</button>
		{/each}
	</div>
	<div class="body" id="step-tabpanel" role="tabpanel" aria-labelledby="step-tab-{shownTab}" data-testid="run-step-panel-{shownTab}">
		{#if shownTab === 'stream' && session}
			<StepStream sessionID={session} {projectID} {organization} {sessionHrefOf} />
		{:else if shownTab === 'child' && child}
			<dl class="facts">
				<dt>Workflow</dt>
				<dd>{child.workflowName}</dd>
				<dt>Status</dt>
				<dd>{child.status}</dd>
			</dl>
			{#if child.error}<p class="error">{child.error}</p>{/if}
			{#if runHref}<a class="link" href={runHref(child.id)}>Open child run</a>{/if}
		{:else}
			{#if step.prompt.trim() && kind !== 'workflow'}
				<section class="prompt" aria-label={kind === 'approval' ? 'Message' : 'Prompt'}>
					<h3>{kind === 'approval' ? 'Message' : 'Prompt'}</h3>
					<p class="prompt-text" data-testid="run-step-panel-prompt">{step.prompt}</p>
				</section>
			{/if}
			<RunStepMenu {title} {card} {now} {gate} showError={false} onstream={session ? () => (tab = 'stream') : undefined} />
		{/if}
	</div>
	{#if session || (child && runHref)}
		<footer class="foot">
			{#if session}<a class="link" href={sessionHrefOf(session)}>Open session</a>{/if}
			{#if child && runHref}<a class="link" href={runHref(child.id)}>Open child run</a>{/if}
		</footer>
	{/if}
</div>

<style>
	.step-panel {
		position: fixed;
		top: var(--step-panel-top, 6rem);
		right: 1rem;
		bottom: 1rem;
		z-index: 40;
		display: flex;
		flex-direction: column;
		width: min(27rem, calc(100vw - 2rem));
		border: 1px solid var(--divider);
		border-radius: var(--radius-s, var(--radius-xs));
		background: var(--surface-raised);
		color: var(--ink);
		box-shadow: 0 2px 12px var(--shadow);
		overflow: hidden;
		font-size: 0.8125rem;
	}

	.step-panel.sheet {
		top: auto;
		left: 0;
		right: 0;
		bottom: 0;
		width: auto;
		height: 72vh;
		border-radius: var(--radius-s, var(--radius-xs)) var(--radius-s, var(--radius-xs)) 0 0;
		font-size: 0.9rem;
	}

	.scrim {
		position: fixed;
		inset: 0;
		z-index: 39;
		border: 0;
		padding: 0;
		background: color-mix(in srgb, var(--ink) 35%, transparent);
	}

	.head {
		display: grid;
		gap: 0.25rem;
		padding: 0.625rem 0.75rem 0.5rem;
		border-bottom: 1px solid var(--divider);
	}

	.line {
		display: flex;
		align-items: center;
		gap: 0.375rem;
		min-width: 0;
		font-size: 0.75rem;
	}

	.close {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
		margin-left: auto;
		min-height: var(--control-h, 1.75rem);
		padding: 0 0.5rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--page);
		color: var(--ink);
		font: inherit;
		cursor: pointer;
	}

	.sheet .close {
		min-height: var(--touch, 44px);
	}

	.close:hover,
	.close:focus-visible {
		background: var(--hover);
	}

	h2 {
		margin: 0;
		font-size: 0.875rem;
		overflow-wrap: anywhere;
	}

	h2:focus {
		outline: none;
	}

	.sub {
		margin: 0;
		color: var(--ink-dim);
	}

	.err {
		margin: 0.5rem 0.75rem 0;
		padding: 0.375rem 0.5rem;
		border-left: 3px solid var(--red);
		border-radius: var(--radius-xs);
		background: color-mix(in srgb, var(--red) 8%, var(--surface-raised));
		overflow-wrap: anywhere;
	}

	.tabs {
		display: flex;
		gap: 0.125rem;
		padding: 0.25rem 0.5rem;
		border-bottom: 1px solid var(--divider);
	}

	.tab {
		min-height: 1.75rem;
		padding: 0.125rem 0.5625rem;
		border: 0;
		border-radius: var(--radius-xs);
		background: none;
		color: var(--ink);
		font: inherit;
		font-size: 0.75rem;
		cursor: pointer;
	}

	.sheet .tab {
		min-height: var(--touch, 44px);
	}

	.tab[aria-selected='true'] {
		background: var(--row-active, var(--hover));
		font-weight: var(--font-semibold);
	}

	.body {
		flex: 1 1 auto;
		min-height: 0;
		overflow: auto;
		display: grid;
		align-content: start;
		gap: 0.5rem;
		padding: 0.625rem 0.75rem;
	}

	.prompt h3 {
		margin: 0 0 0.125rem;
		color: var(--ink-dim);
		font-size: 0.75rem;
		font-weight: var(--font-semibold);
	}

	.prompt-text {
		margin: 0;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		max-height: 14rem;
		overflow: auto;
	}

	.facts {
		display: grid;
		grid-template-columns: auto 1fr;
		gap: 0.125rem 0.5rem;
		margin: 0;
	}

	.facts dt {
		color: var(--ink-dim);
	}

	.facts dd {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.error {
		margin: 0;
		color: var(--red);
		overflow-wrap: anywhere;
	}

	.foot {
		display: flex;
		flex-wrap: wrap;
		gap: 0.75rem;
		padding: 0.5rem 0.75rem;
		border-top: 1px solid var(--divider);
	}

	.link {
		display: inline-flex;
		align-items: center;
		min-height: var(--control-h, 1.75rem);
		color: var(--accent-text);
	}

	.sheet .link {
		min-height: var(--touch, 44px);
	}
</style>

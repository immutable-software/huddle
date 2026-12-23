<script lang="ts">
	import { getContext, tick, untrack } from 'svelte';
	import { inertOutside } from '$lib/inertOutside';
	import StepPrompt from './StepPrompt.svelte';
	import { previewNames } from '$lib/api/outputFields';
	import Outcomes from './Outcomes.svelte';
	import StepSettingsPanel from './StepSettings.svelte';
	import TimeLimitField from './TimeLimitField.svelte';
	import CallPanel from './CallPanel.svelte';
	import StepKindMenu from './StepKindMenu.svelte';
	import YieldToggle from './YieldToggle.svelte';
	import KindLabel from './KindLabel.svelte';
	import PanelRowSettings from './PanelRowSettings.svelte';
	import OutputNode from './OutputNode.svelte';
	import { routeKey } from './branches';
	import { settingsSummary } from './settings';
	import type { ForEachCalls } from './calls';
	import type { Unnamed } from './history';
	import { PROMPT_HELP, type PromptHelp } from './prompts';
	import { fieldNames, PROMOTE_YIELD_HINT, renamedName, YIELD_PROMOTE_HINT } from './variables';
	import { addField, addOutcome, canRepeat, canRouteAny, fieldsOf, GATE_COMMENT, isGate, isWorkflowStep, maxRunsOf, MAX_SHOW_OUTPUTS, promotes, showOutputProblem, thenChoices, timeLimitLabel, UNTITLED, type CardKind, type Flow, type Outcome, type RepeatRoute, type RowChange, type StepChange, type StepNode, type Then } from './flow';

	/**
	 * IMM-3586: a step's prompt, answers and routing, gate fields and settings, edited in a panel that opens when the step is
	 * selected (the minimal card, IMM-3552, keeps only its title and answer ports). The shell follows RunStepPanel: a floating
	 * panel at the right, a bottom sheet on a phone (modal there); Escape or Close closes it and focus goes back to the card
	 * (the element marked `data-step`). The title is edited at the top and announced as the panel's name. The step's values
	 * list stays on the card. Changes are the same `StepChange`s StepCard makes, so the page's handlers take them unchanged.
	 *
	 * IMM-3601: what the old card's menu and row labels offered: Repeat and Remove all outputs, and the settings of the
	 * step's row (a group's or a Repeat's, PanelRowSettings), with the page's row handlers.
	 */
	let {
		step,
		flow,
		readonly = false,
		phone = false,
		calls,
		inBody = false,
		callForm = false,
		runsSetting = false,
		repeatRoute,
		onchange,
		ondelete,
		onthen,
		onkind,
		onyield,
		onrepeat,
		onrowchange,
		ongiveoutcomes,
		onrepeatrounds,
		onrowyield,
		onrowthen,
		onforeach,
		autofocus = true,
		onclose
	}: {
		step: StepNode;
		/** Where an answer may lead (thenChoices) and whether the step may route Any (canRouteAny). */
		flow: Flow;
		readonly?: boolean;
		phone?: boolean;
		/** A Workflow step's call form, as WorkflowStepCard's. */
		calls?: ForEachCalls;
		inBody?: boolean;
		callForm?: boolean;
		/** The Settings show how many times the step may run (as StepCard's). */
		runsSetting?: boolean;
		repeatRoute?: RepeatRoute;
		/** IMM-3201: `unnamed` as StepCard's. */
		onchange: (change: StepChange, unnamed?: Unnamed) => void;
		ondelete: () => void;
		onthen?: (outcomeId: string | null, then: Then) => void;
		onkind?: (kind: CardKind) => void;
		/** In a for-each body: mark the step yield or not. */
		onyield?: (on: boolean) => void;
		/** IMM-3601: wrap the step in a new Repeat; unset (or the step may not repeat, canRepeat) hides it. */
		onrepeat?: () => void;
		/** IMM-3601: the step's row's settings (PanelRowSettings); unset shows them read-only. */
		onrowchange?: (rowId: string, change: RowChange) => void;
		ongiveoutcomes?: (rowId: string) => void;
		onrepeatrounds?: (rowId: string, rounds: number) => void;
		onrowyield?: (rowId: string, on: boolean) => void;
		onrowthen?: (rowId: string, then: Then) => void;
		/** IMM-3587: a for-each over one of the step's list fields, from its outputs (as the old card's); none hides it. */
		onforeach?: (fieldId: string) => void;
		/** IMM-3587: the title takes focus as the panel opens (a step picked with the keyboard); off, focus stays where it is (a card pressed). */
		autofocus?: boolean;
		onclose: () => void;
	} = $props();

	const gate = $derived(isGate(step));
	const workflow = $derived(isWorkflowStep(step));
	const kind = $derived<CardKind>(gate ? 'approval' : workflow ? 'workflow' : 'prompt');
	const name = $derived(step.title || UNTITLED);
	const promptWord = $derived(gate ? 'message' : 'prompt');
	const thens = $derived(onthen ? thenChoices(flow, step.id) : undefined);
	const ownThens = $derived(onthen ? (canRouteAny(flow, step.id) ? thenChoices(flow, step.id) : []) : undefined);
	const help = getContext<PromptHelp | undefined>(PROMPT_HELP);
	const values = $derived(help ? help.values(step.id) : []);

	let panel: HTMLElement | undefined = $state();
	let heading: HTMLInputElement | undefined = $state();
	let announce = $state('');

	// The title takes focus when the panel opens or another step is selected (IMM-3587: only then, not on every edit of
	// the step, which would pull focus out of a field being typed in).
	// IMM-3611: only a change of step, not a re-run of the effect (a new props object, `autofocus` read again) which would
	// pull focus out of a name just added (+ Field, + Answer) and so drop it.
	const stepId = $derived(step.id);
	let focusedFor: string | undefined;
	$effect(() => {
		const id = stepId;
		if (id === focusedFor) return;
		focusedFor = id;
		if (!untrack(() => autofocus)) return;
		void tick().then(() => heading?.focus({ preventScroll: true }));
	});
	// IMM-3556's seam: the title is the panel's name, said again when it changes.
	$effect(() => {
		announce = name;
	});
	$effect(() => {
		if (!phone || !panel) return;
		return inertOutside(panel);
	});
	// Closing hands focus back to the step's card.
	function close() {
		const id = step.id;
		onclose();
		void tick().then(() => document.querySelector<HTMLElement>(`[data-step="${CSS.escape(id)}"]`)?.focus({ preventScroll: true }));
	}
	function keydown(e: KeyboardEvent) {
		if (e.key === 'Escape' && !e.defaultPrevented) {
			e.preventDefault();
			e.stopPropagation();
			close();
		}
	}

	let titleDraft = $state('');
	$effect(() => {
		titleDraft = step.title;
	});
	function commitTitle() {
		const next = titleDraft.trim() || step.title;
		titleDraft = next;
		if (next !== step.title) onchange({ title: next });
	}
	const summaryOn = $derived(!gate && !workflow);
	const summary = $derived([settingsSummary(step.settings), runsSetting && step.maxRuns !== undefined ? `runs at most ${step.maxRuns} times` : '', step.timeLimit !== undefined ? `time limit ${timeLimitLabel(step.timeLimit)}` : ''].filter((x) => !!x).join(' · '));
	const gateFieldOutcomes = $derived<Outcome[]>((step.gateFields ?? []).length > 0 ? [{ id: `gate-fields-${step.id}`, label: null, fields: step.gateFields ?? [] }] : []);
	const gateFieldsChange = (outcomes: Outcome[], unnamed?: Unnamed) => onchange({ gateFields: outcomes.flatMap((o) => o.fields) }, unnamed);
	/**
	 * IMM-3589, as StepCard's: a gate's output has the person's comment already, so no field may be saved under that
	 * name. A saved field keeps the name it was saved under whatever its label, so that name is checked, not the label's.
	 */
	const savedName = (id: string) => help?.savedName?.(id);
	const reserved = (label: string, id: string) => {
		const field = fieldsOf(step).find((f) => f.id === id);
		// IMM-3234: a variable takes the name of its new label (settleVariables); a pinned name is the one it saves under.
		const renamed = field?.variable && field.label.trim() !== label.trim();
		const fieldName = renamed ? renamedName(step, id, label, savedName) : (field?.name ?? savedName(id) ?? previewNames([{ key: 0, name: '', saved: false, label, type: 'text', list: false, description: '' }])[0]);
		if (gate && fieldName === GATE_COMMENT) return 'An approval already keeps the person’s comment: name this field something else.';
		// IMM-3234: renaming a variable is checked as promoting it under the new name, in the server's words.
		return renamed ? (help?.variableProblem?.(step.id, fieldName) ?? '') : '';
	};
	/** IMM-3234: the promote toggle on each field (its name, why it may not be a variable, and why none may on a yielding step); unset with no page to check against. */
	const variables = $derived(
		help?.variableProblem
			? {
					name: (id: string) => fieldNames(step, savedName).get(id) ?? '',
					problem: (id: string) => help.variableProblem!(step.id, fieldNames(step, savedName).get(id) ?? ''),
					blocked: step.yield ? PROMOTE_YIELD_HINT : '',
					saved: (id: string) => savedName(id) !== undefined
				}
			: undefined
	);
	let gateFields: Outcomes | undefined = $state();

	// A gate's shown outputs: picked from the values the step can see or typed, checked as the server would.
	const shown = $derived(step.showOutputs ?? []);
	const shownChoices = $derived(values.filter((v) => ((v.source === 'step' && /^steps\.[^.]+\.output(\.|$)/.test(v.path)) || v.source === 'variable') && !shown.includes(v.path)));
	let shownDraft = $state('');
	let shownError = $state('');
	function addShown(path: string) {
		const why = showOutputProblem(shown, path);
		if (why) {
			shownError = why;
			return;
		}
		shownError = '';
		shownDraft = '';
		onchange({ showOutputs: [...shown, path.trim()] });
	}
	const yieldBlocked = $derived(!step.yield && promotes(step) ? YIELD_PROMOTE_HINT : '');
</script>

{#if phone}<button type="button" class="scrim" aria-label="Close the panel of {name}" tabindex="-1" onclick={close}></button>{/if}
<div bind:this={panel} class="step-panel" class:sheet={phone} role="dialog" aria-modal={phone ? 'true' : undefined} aria-label={name} data-testid="editor-step-panel" tabindex="-1" onkeydown={keydown}>
	<header class="head">
		<div class="line">
			{#if onkind && !readonly}<StepKindMenu {kind} {name} stepId={step.id} onpick={onkind} />{:else}<KindLabel {kind} />{/if}
			{#if onyield}<YieldToggle on={step.yield === true} {name} ontoggle={onyield} blocked={yieldBlocked} />{/if}
			<span class="spacer"></span>
			{#if !readonly}
				<button type="button" class="btn danger" aria-label="Delete {name}" onclick={ondelete}>
					<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M3 4.5h10M6.5 4.5V3h3v1.5M4.5 4.5l.6 8h5.8l.6-8" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" /></svg>
					Delete
				</button>
			{/if}
			<button type="button" class="btn" onclick={close}>
				<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" fill="none" /></svg>
				Close
			</button>
		</div>
		<input id="editor-step-title" bind:this={heading} class="title" bind:value={titleDraft} {readonly} aria-label="Step title" placeholder={UNTITLED} onblur={commitTitle} onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), commitTitle())} />
		<p class="sr-only" role="status" data-testid="editor-step-announce">{announce}</p>
	</header>
	<div class="body">
		{#if workflow}
			{#if callForm && !step.yield}
				<p class="note" data-testid="call-form-note">Not yielding, so this saves as a body step, not the for-each's call. Undo or turn Yield back on to keep the call.</p>
			{/if}
			<CallPanel idPrefix="wfp-{step.id}" {calls} workflowId={step.callWorkflowId ?? null} inputMap={step.inputMap ?? {}} {inBody} {values} stepName={step.title.trim()} pickLabel="Pick a workflow to run" listLabel="Workflows to run" {readonly} onchange={(c) => onchange({ callWorkflowId: c.workflowId, inputMap: c.inputMap })} oncreate={() => calls?.create(step.id) ?? Promise.resolve(null)} />
			{#if !readonly || step.timeLimit !== undefined}
				<TimeLimitField id="wfp-{step.id}-time-limit" value={step.timeLimit} {name} {readonly} onchange={(timeLimit) => onchange({ timeLimit })} />
			{/if}
		{:else}
			<section aria-label={gate ? 'Message' : 'Prompt'}>
				<label class="cap" for="editor-step-prompt">{gate ? 'Message' : 'Prompt'}</label>
				<StepPrompt {step} {gate} {readonly} always id="editor-step-prompt" label={gate ? 'Message' : 'Prompt'} onchange={(prompt) => onchange({ prompt })} />
			</section>
			{#if gate}
				{#if gateFieldOutcomes.length > 0}
					<Outcomes bind:this={gateFields} {readonly} mode="fields" {reserved} {variables} stepTitle={step.title} outcomes={gateFieldOutcomes} onchange={gateFieldsChange} />
				{:else if !readonly}
					<button type="button" class="btn add" onclick={() => onchange({ gateFields: addField([], null).flatMap((o) => o.fields) }, 'add')}>+ Field</button>
				{/if}
				<section class="shown" aria-label="Outputs to show" data-testid="gate-shown">
					<p class="cap">Shows</p>
					{#each shown as path (path)}
						<p class="row"><code title={path}>{path}</code>{#if !readonly}<button type="button" class="btn" aria-label="Stop showing {path}" onclick={() => onchange({ showOutputs: shown.filter((p) => p !== path) })}>Remove</button>{/if}</p>
					{/each}
					{#if !readonly && shown.length < MAX_SHOW_OUTPUTS}
						{#if shownChoices.length > 0}
							<select aria-label="Pick an output to show" onchange={(e) => e.currentTarget.value && addShown(e.currentTarget.value)}>
								<option value="">Pick an earlier output…</option>
								{#each shownChoices as v (v.path)}<option value={v.path}>{v.group}: {v.label}</option>{/each}
							</select>
						{/if}
						<span class="row">
							<input class="field" bind:value={shownDraft} aria-label="Output path to show" aria-invalid={shownError !== ''} placeholder="steps.build.output.url" oninput={() => (shownError = '')} onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), addShown(shownDraft))} />
							<button type="button" class="btn" onclick={() => addShown(shownDraft)}>Add</button>
						</span>
						{#if shownError}<p class="err" role="alert">{shownError}</p>{/if}
					{/if}
				</section>
			{/if}
		{/if}
		<section aria-label={summaryOn ? 'Outputs' : 'Answers'}>
			<p class="cap">{summaryOn ? 'Outputs' : 'Answers'}</p>
			{#if step.outcomes.length === 0 && !readonly}
				<span class="row">
					{#if summaryOn}
						<!-- IMM-3587: as the old card's ghost + Field: the step's first output field. -->
						<button type="button" class="btn add" aria-label="Add a field to {step.title}" onclick={() => onchange({ outcomes: addField([], null) }, 'add')}>+ Field</button>
					{/if}
					<button type="button" class="btn add" aria-label="Add an answer to {name}" onclick={() => onchange({ outcomes: addOutcome(step.outcomes) }, 'add')}>+ Answer</button>
				</span>
			{/if}
			{#if step.outcomes.length > 0 && summaryOn}
				<!-- IMM-3587: a prompt step's outputs as the old card had them: conditions (IMM-3244), promoting a field to a variable
				     (IMM-3234), For each over a list field (IMM-3601) and the step's own route beside them (IMM-3237). -->
				<Outcomes {readonly} {reserved} {variables} stepTitle={step.title} outcomes={step.outcomes} onchange={(outcomes, unnamed) => onchange({ outcomes }, unnamed)} {onforeach} {thens} stepId={step.id} {onthen} own ownThen={step.then} {ownThens} {repeatRoute} />
			{:else if step.outcomes.length > 0}
				<Outcomes {readonly} mode="answers" keepOne={gate} stepTitle={step.title} outcomes={step.outcomes} onchange={(outcomes, unnamed) => onchange({ outcomes }, unnamed)} {thens} stepId={step.id} {onthen} own={!gate} ownThen={step.then} {ownThens} {repeatRoute} />
				{#if gate && !repeatRoute && !thens?.length}
					<!-- IMM-3611, as the old card's note (IMM-3230): outside a Repeat, and unless each answer says where it goes, the run goes on to the next step whatever the answer. -->
					<p class="settings-summary" data-testid="gate-continues">Every answer continues to the next step</p>
				{/if}
			{:else if !gate}
				<!-- IMM-3587: a step with no outputs still has its own (Any) route, as the old card's node on its bottom edge. -->
				<p class="row" data-testid="output-port">
					<OutputNode name="Output of {name}" value={step.then} choices={ownThens} {readonly} route={routeKey(step.id, null)} repeat={repeatRoute ? { back: repeatRoute.first, name: repeatRoute.name } : undefined} onthen={onthen ? (t) => onthen(null, t) : undefined} />
				</p>
			{/if}
		</section>
		<PanelRowSettings {flow} {step} {readonly} {inBody} {onrowchange} {ongiveoutcomes} {onrepeatrounds} {onrowyield} {onrowthen} />
		{#if !readonly && ((onrepeat && canRepeat(flow, step.id)) || (!gate && step.outcomes.length > 0))}
			<section class="row" aria-label="Step actions">
				{#if onrepeat && canRepeat(flow, step.id)}
					<button type="button" class="btn" aria-label="Repeat {name}" title="Run this step again until one of its answers is picked" onclick={onrepeat}><span aria-hidden="true">↻</span> Repeat</button>
				{/if}
				{#if !gate && step.outcomes.length > 0}
					<button type="button" class="btn" aria-label="Remove all outputs of {name}" onclick={() => onchange({ outcomes: [] })}><span aria-hidden="true">−</span> Remove all outputs</button>
				{/if}
			</section>
		{/if}
		{#if summaryOn && readonly}
			<!-- IMM-3587: read-only, the settings are their one-line summary (as the old card's), not the form. -->
			{#if summary}<p class="settings-summary" data-testid="settings-summary">{summary}</p>{/if}
		{:else if summaryOn}
			<StepSettingsPanel id={step.id} settings={step.settings} stepTitle={name} maxRuns={runsSetting ? maxRunsOf(step) : undefined} onmaxruns={(maxRuns) => onchange({ maxRuns })} timeLimit={step.timeLimit} ontimelimit={(timeLimit) => onchange({ timeLimit })} onchange={(settings) => onchange({ settings })} onclose={() => {}} />
		{/if}
	</div>
</div>

<style>
	.step-panel {
		position: fixed;
		/* IMM-3587: a page may keep it below its own floating controls (the editor's toolbar). */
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
		font-size: var(--text-s, 0.8125rem);
	}
	.step-panel.sheet {
		top: auto;
		left: 0;
		right: 0;
		bottom: 0;
		width: auto;
		height: 72vh;
		border-radius: var(--radius-s, var(--radius-xs)) var(--radius-s, var(--radius-xs)) 0 0;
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
		padding: 0.5rem 0.75rem;
		border-bottom: 1px solid var(--divider);
	}
	.line {
		display: flex;
		align-items: center;
		gap: 0.375rem;
	}
	.spacer {
		flex: 1;
	}
	.title {
		width: 100%;
		box-sizing: border-box;
		padding: 0.125rem 0.25rem;
		border: 1px solid transparent;
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		font-weight: var(--font-semibold, 600);
	}
	.title:hover,
	.title:focus-visible {
		border-color: var(--divider);
	}
	.body {
		display: grid;
		/* IMM-3587: one column no wider than the panel: a long prompt line wraps in its field, not past the edge. */
		grid-template-columns: minmax(0, 1fr);
		align-content: start;
		gap: 0.625rem;
		padding: 0.625rem 0.75rem;
		overflow-y: auto;
	}
	.cap {
		margin: 0 0 0.125rem;
		color: var(--ink-dim);
		font-size: var(--text-s, 0.75rem);
	}
	.field {
		box-sizing: border-box;
		width: 100%;
		padding: 0.25rem 0.375rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--surface);
		color: inherit;
		font: inherit;
		resize: vertical;
	}
	.row {
		display: flex;
		align-items: center;
		gap: 0.375rem;
		margin: 0;
	}
	.btn {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
		padding: 0.125rem 0.375rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}
	.btn:hover,
	.btn:focus-visible {
		background: var(--hover);
	}
	.btn.danger {
		color: var(--tone-red, var(--ink));
	}
	.btn.add {
		justify-self: start;
	}
	.note,
	.err {
		margin: 0;
		color: var(--ink-dim);
	}
	.err {
		color: var(--tone-red, var(--ink));
	}
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
	@media (pointer: coarse) {
		.btn {
			min-height: var(--touch, 44px);
		}
	}
	.settings-summary {
		margin: 0;
		color: var(--ink-dim);
		overflow-wrap: anywhere;
	}
</style>

<script lang="ts">
	import { getContext, onMount, untrack } from 'svelte';
	import NamePicker from '$lib/components/NamePicker.svelte';
	import { DRIVER_DEFAULTS, overrideBounds } from '$lib/api/resourceLimits';
	import { DEFAULT_MAX_RUNS, MAX_MAX_RUNS, NO_SETTINGS, type StepSettings } from './flow';
	import { PROMPT_HELP, type PromptHelp } from './prompts';
	import { isAgentTemplate, NO_NAMES, settingsProblem, SKILL_AND_PROFILE, STEP_OPTIONS, trimSettings, type StepOptions } from './settings';
	import TemplateField from './TemplateField.svelte';
	import TimeLimitField from './TimeLimitField.svelte';

	/**
	 * IMM-3243: a prompt step's Settings, opened inline on its card from the card's menu: its skill and profile (picked
	 * from the organization's and the install's, None, or Other for a project's own) and its pod limits, the same
	 * quantities, checks and limits as the classic editor's. A pick saves at once, a typed value when it is left (or on
	 * Enter), each as one undo step; a value the server would refuse is said here and not saved. Esc closes it, leaving
	 * an unsaved value behind. A skill beside a
	 * profile is a warning: it saves, but the run fails, as on the server.
	 *
	 * IMM-3527: the profile, provider and model may each come from a value of the run instead of a name: From a value
	 * turns the field into a template (the step prompt's chips and its `{{` list and Insert value), such as
	 * `{{implementer_model}}`, rendered when the step runs and then checked as a name would be. Name turns it back.
	 */
	let {
		id,
		settings,
		stepTitle,
		maxRuns,
		onmaxruns,
		timeLimit,
		ontimelimit,
		onchange,
		onclose
	}: {
		/** The step's id, so two open panels' fields do not share ids. */
		id: string;
		settings: StepSettings | undefined;
		stepTitle: string;
		/**
		 * IMM-3526: how many times the step may run in one run, shown when set: a step a link loops back to. A change
		 * goes to onmaxruns, the default (3) as undefined, so a step left at it saves nothing.
		 */
		maxRuns?: number;
		onmaxruns?: (next: number | undefined) => void;
		/** IMM-3530: the step's time limit in seconds, undefined for none; a change goes to ontimelimit. Shown with ontimelimit. */
		timeLimit?: number;
		ontimelimit?: (next: number | undefined) => void;
		onchange: (next: StepSettings) => void;
		onclose: () => void;
	} = $props();

	const options = getContext<StepOptions | undefined>(STEP_OPTIONS);
	// IMM-3527: the values the step can read (inputs, earlier steps' outputs, variables), as its prompt offers them.
	const help = getContext<PromptHelp | undefined>(PROMPT_HELP);
	const values = $derived(help?.values(id) ?? []);
	type AgentField = 'profile' | 'provider' | 'model';
	// A field switched to a template before anything is typed in it; one holding a template is one already.
	let fromValue: Record<AgentField, boolean> = $state({ profile: false, provider: false, model: false });
	const templated = (f: AgentField) => fromValue[f] || isAgentTemplate(draft[f]);
	function useValue(f: AgentField, on: boolean) {
		fromValue[f] = on;
		if (!on && isAgentTemplate(draft[f])) {
			draft[f] = '';
			commit();
		}
	}
	function setAgent(f: AgentField, v: string) {
		draft[f] = v;
		commit();
	}
	onMount(() => options?.load());
	const skills = $derived(options?.skills() ?? NO_NAMES);
	const profiles = $derived(options?.profiles() ?? NO_NAMES);
	const ceiling = $derived(options?.ceiling() ?? null);

	const current = $derived(trimSettings({ ...NO_SETTINGS, ...(settings ?? {}) }));
	let draft: StepSettings = $state({ ...NO_SETTINGS });
	// The step's settings as they change (an undo, a save): the fields follow.
	$effect(() => {
		const next = current;
		untrack(() => (draft = { ...next }));
	});

	const problem = $derived(settingsProblem(draft, ceiling));
	const both = $derived(draft.skill.trim() !== '' && draft.profile.trim() !== '');
	const pid = $derived(`settings-${id}`);
	// The most a step may ask for: the server's overrideBounds when the ceiling is readable (the global Admin), else the
	// driver's defaults, which a bare install holds a step to (an image or a ceiling may allow more).
	const bounds = $derived(ceiling ? overrideBounds(ceiling) : null);
	const limitsNote = $derived(
		bounds
			? `Most a step may ask for here: memory limit ${bounds.memory_limit}, memory request ${bounds.memory_request}, ${bounds.cpu_limit} CPU (or the image’s own, when larger).`
			: `The install’s limits apply: by default at most a ${DRIVER_DEFAULTS.memory_limit} memory limit, a ${DRIVER_DEFAULTS.memory_request} memory request and ${DRIVER_DEFAULTS.cpu_limit} CPU, unless the image or the Admin’s ceiling allows more.`
	);
	// The fields' descriptions: the both-names warning and the problem, when shown, and for the limits the rules note.
	const namesDescribed = $derived([both ? `${pid}-both` : '', problem ? `${pid}-error` : ''].filter((x) => x).join(' ') || undefined);
	const limitsDescribed = $derived([`${pid}-note`, problem ? `${pid}-error` : ''].filter((x) => x).join(' '));

	let runsDraft = $state(String(DEFAULT_MAX_RUNS));
	$effect(() => {
		const next = maxRuns;
		untrack(() => (runsDraft = String(next ?? DEFAULT_MAX_RUNS)));
	});
	const runsValue = $derived(Number(String(runsDraft).trim()));
	const runsProblem = $derived(maxRuns === undefined || (Number.isInteger(runsValue) && runsValue >= 1 && runsValue <= MAX_MAX_RUNS) ? '' : `runs at most must be a whole number from 1 to ${MAX_MAX_RUNS}`);

	/** IMM-3526: saves the run cap when it is valid and differs from the step's. */
	function commitRuns() {
		if (maxRuns === undefined || runsProblem || runsValue === maxRuns) return;
		onmaxruns?.(runsValue === DEFAULT_MAX_RUNS ? undefined : runsValue);
	}

	/** Saves the fields when they are valid and differ from the step's. */
	function commit() {
		commitRuns();
		const next = trimSettings(draft);
		if (settingsProblem(next, ceiling)) return;
		if ((Object.keys(next) as (keyof StepSettings)[]).every((k) => next[k] === current[k])) return;
		onchange(next);
	}

	/** Done saves and closes; a value the server would refuse keeps the panel open, saying why. */
	function done() {
		commit();
		if (!problem && !runsProblem) onclose();
	}

	function key(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			onclose();
		} else if (e.key === 'Enter' && e.target instanceof HTMLInputElement) {
			e.preventDefault();
			commit();
		}
	}
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div class="settings" role="group" aria-label="Settings of {stepTitle}" data-testid="step-settings" onchange={commit} onkeydown={key}>
	<div class="field">
		<label for="{pid}-skill">Skill</label>
		<NamePicker id="{pid}-skill" label="Skill" bind:value={draft.skill} names={skills.names} status={skills.status} complete={skills.complete} resetKey={id} describedby={namesDescribed} />
	</div>
	{#snippet agentHead(f: AgentField, label: string)}
		<div class="agent-head">
			<label for="{pid}-{f}">{label}</label>
			{#if templated(f)}
				<button type="button" class="mode" data-testid="settings-{f}-name" onclick={() => useValue(f, false)}><span aria-hidden="true">Aa</span> Name</button>
			{:else}
				<button type="button" class="mode" data-testid="settings-{f}-value" aria-label="{label}: from a value of the run" onclick={() => useValue(f, true)}><span aria-hidden="true">{'{{'}</span> From a value</button>
			{/if}
		</div>
	{/snippet}
	<div class="field">
		{@render agentHead('profile', 'Profile')}
		{#if templated('profile')}
			<TemplateField id="{pid}-profile" label="Profile" value={draft.profile} {values} placeholder="Not set: the project default" onchange={(v) => setAgent('profile', v)} />
		{:else}
			<NamePicker id="{pid}-profile" label="Profile" bind:value={draft.profile} names={profiles.names} status={profiles.status} complete={profiles.complete} resetKey={id} describedby={namesDescribed} />
		{/if}
	</div>
	<div class="agent">
		<div class="field">
			{@render agentHead('provider', 'Provider')}
			{#if templated('provider')}
				<TemplateField id="{pid}-provider" label="Provider" value={draft.provider} {values} placeholder="Not set" onchange={(v) => setAgent('provider', v)} />
			{:else}
				<input id="{pid}-provider" type="text" bind:value={draft.provider} placeholder="The profile’s, else the default" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby="{pid}-agent-note" />
			{/if}
		</div>
		<div class="field">
			{@render agentHead('model', 'Model')}
			{#if templated('model')}
				<TemplateField id="{pid}-model" label="Model" value={draft.model} {values} placeholder="Not set" onchange={(v) => setAgent('model', v)} />
			{:else}
				<input id="{pid}-model" type="text" bind:value={draft.model} placeholder="The profile’s, else the default" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby="{pid}-agent-note" />
			{/if}
		</div>
	</div>
	<p class="note" id="{pid}-agent-note">Empty is the profile’s, else the project default. A provider needs a model. A value of the run is checked when the step runs: one the project does not allow fails the step.</p>
	{#if both}<p class="warning" id="{pid}-both" role="alert" data-testid="settings-both">{SKILL_AND_PROFILE}</p>{/if}
	<div class="limits">
		<div class="field">
			<label for="{pid}-cpu">CPU limit</label>
			<input id="{pid}-cpu" type="text" bind:value={draft.cpu_limit} placeholder="e.g. 2 or 1500m" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={limitsDescribed} />
		</div>
		<div class="field">
			<label for="{pid}-memory">Memory limit</label>
			<input id="{pid}-memory" type="text" bind:value={draft.memory_limit} placeholder="e.g. 4Gi" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={limitsDescribed} />
		</div>
		<div class="field">
			<label for="{pid}-request">Memory request</label>
			<input id="{pid}-request" type="text" bind:value={draft.memory_request} placeholder="e.g. 1Gi" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={limitsDescribed} />
		</div>
	</div>
	{#if maxRuns !== undefined}
		<!-- IMM-3526: a link loops back to this step, so it may run more than once; one run more than this fails the run. -->
		<div class="field runs">
			<label for="{pid}-runs">Runs at most</label>
			<input id="{pid}-runs" type="number" min="1" max={MAX_MAX_RUNS} step="1" bind:value={runsDraft} aria-describedby="{pid}-runs-note" />
		</div>
		<p class="note" id="{pid}-runs-note">Times in one run, 1 to {MAX_MAX_RUNS} (default {DEFAULT_MAX_RUNS}): a link loops back here, and one time more fails the run.</p>
		{#if runsProblem}<p class="error" role="alert" data-testid="settings-runs-error">Not saved: {runsProblem}</p>{/if}
	{/if}
	{#if ontimelimit}
		<!-- IMM-3530: past it the step fails and its session is stopped. -->
		<TimeLimitField id="{pid}-time-limit" value={timeLimit} name={stepTitle} onchange={ontimelimit} />
	{/if}
	<p class="note" id="{pid}-note">Empty inherits from the profile, then the image. {limitsNote} The request may not be over the limit.</p>
	{#if problem}<p class="error" id="{pid}-error" role="alert" data-testid="settings-error">Not saved: {problem}</p>{/if}
	<button type="button" class="done" onclick={done}>Done</button>
</div>

<style>
	.settings {
		display: grid;
		gap: var(--space-xxs);
		padding-top: var(--space-xxs);
		border-top: 1px solid var(--divider);
		font-size: var(--text-s);
	}

	.field {
		display: grid;
		gap: 0.125rem;
		min-width: 0;
	}

	.field label {
		color: var(--ink-dim);
	}

	.field :global(select),
	.field input {
		min-width: 0;
		max-width: 100%;
		font: inherit;
	}

	.field input {
		font-family: var(--font-mono);
	}

	.runs input {
		width: 5rem;
	}

	.agent-head {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: var(--space-xxs);
	}

	.mode {
		padding: 0 0.375rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--page);
		color: var(--ink-dim);
		font: inherit;
		cursor: pointer;
	}

	.mode span {
		font-family: var(--font-mono);
	}

	.mode:hover,
	.mode:focus-visible {
		background: var(--hover);
		color: var(--ink);
	}

	.agent,
	.limits {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(6rem, 1fr));
		gap: var(--space-xxs);
	}

	.note {
		margin: 0;
		color: var(--ink-dim);
	}

	.warning {
		margin: 0;
		color: var(--tone-amber);
	}

	.error {
		margin: 0;
		color: var(--red);
	}

	.done {
		justify-self: end;
		min-height: 2rem;
		padding: 0.125rem 0.5625rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--page);
		color: var(--ink);
		font: inherit;
		cursor: pointer;
	}

	.done:hover,
	.done:focus-visible {
		background: var(--hover);
	}

	@media (pointer: coarse) {
		.done {
			min-height: var(--touch, 44px);
		}

		.field :global(select),
		.field input {
			min-height: var(--touch, 44px);
		}
	}
</style>

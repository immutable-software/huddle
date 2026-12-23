<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import { RUN_MODE_NAMES } from '$lib/components/RunModeChip.svelte';
	import { ApiError, getProjectPermissionMode, problemText, type PermissionMode } from '$lib/api';
	import { initialValues, inputType, isChanged, rowControl, rowValueText, serverInputProblems, splitInputs, stepValue, valueProblem } from '$lib/workflowInputValues';
	import { workflowRunErrorText, workflowRunsRegistry, type ProjectWorkflow, type WorkflowRunDetail } from '$lib/api/workflowRuns';

	/**
	 * The form that starts a run (IMM-3036): a field for each input the workflow declares, required ones marked.
	 * Start calls the API; a refusal (422: a missing input, or the warning that stops the workflow) stays in the
	 * form in the server's words so the person can fix it or give up.
	 * IMM-3212: the editor's Run sets `requireInputs` (Start waits for every required input) and `beforeStart` (its
	 * save queue flushed first: a reason back means no start, and the reason is shown).
	 * IMM-3236: a Permission mode choice under the inputs. Its first option is the project default, named when the
	 * caller may read it (`canReadMode`, PermissionRules: Read); Auto-accept edits and Auto are offered disabled, with
	 * the reason, to a caller without PermissionRules: Create (`canChooseMode`). `permission_mode` is sent only when
	 * something other than the default is picked, and a 403 shows in the server's words.
	 * IMM-3528: a control for each input's type, prefilled with its default: a select for a choice, a number field
	 * (min, max, whole numbers) and a checkbox for a yes/no. A value that cannot be right is shown beside its field,
	 * and the server's per-input refusal is too.
	 * IMM-3576: settings rows (owner decision 2026-12-23). The header names the workflow and its description; a required
	 * input without a default is a full field at the top (the first focused); every other input and the Permission mode
	 * are rows in one Options list: the label left, the current value right (a default muted, a changed value bold).
	 * A tap opens the row's control in place with its description under it, one row open at a time: segments for a
	 * choice of up to 4 options, a select for more, a stepper for a number, a switch for a yes/no, a text field for text.
	 * Reset to defaults puts every row (and the mode) back. A row with a problem shows it under the row, open or not.
	 */
	let {
		projectID,
		workflow,
		onstarted,
		oncancel,
		requireInputs = false,
		beforeStart,
		canReadMode = false,
		canChooseMode = false
	}: {
		projectID: string;
		workflow: ProjectWorkflow;
		onstarted: (run: WorkflowRunDetail) => void;
		oncancel: () => void;
		requireInputs?: boolean;
		beforeStart?: () => Promise<string | null>;
		canReadMode?: boolean;
		canChooseMode?: boolean;
	} = $props();

	const uid = $props.id();
	/** IMM-3236: '' is the project default (nothing sent). */
	let mode: PermissionMode | '' = $state('');
	let projectDefault: PermissionMode | null = $state(null);
	onMount(async () => {
		if (!canReadMode) return;
		try {
			projectDefault = (await getProjectPermissionMode(undefined, projectID)).mode;
		} catch {
			// Unreadable: the option just says "Project default".
		}
	});
	const NEEDS_RIGHT = 'Needs the right to add always-allow rules';

	const declared = $derived(workflow.inputs ?? []);
	const split = $derived(splitInputs(declared));
	// The form is made for one workflow (its parent keys it), so the defaults are read once.
	// svelte-ignore state_referenced_locally
	let values: Record<string, string> = $state(initialValues(workflow.inputs ?? []));
	/** IMM-3528: the server's refusal of one input, by name; cleared when that input is edited. */
	let serverProblems: Record<string, string> = $state({});
	const problem = (i: (typeof declared)[number]) => serverProblems[i.name] ?? valueProblem(i, values[i.name] ?? '');
	let busy = $state(false);
	let error: string | null = $state(null);
	/** IMM-3212: a required input still blank (only when `requireInputs`). */
	const missing = $derived(
		declared.some((i) => (requireInputs && i.required && (i.default ?? '') === '' && (values[i.name] ?? '').trim() === '') || valueProblem(i, values[i.name] ?? '') !== '')
	);

	/** IMM-3576: the one open row (an input's name, or `mode`), or null. */
	let openRow: string | null = $state(null);
	const toggle = (key: string) => (openRow = openRow === key ? null : key);
	let form: HTMLElement | undefined = $state();
	onMount(() => form?.querySelector<HTMLElement>('input, select')?.focus());
	const edit = (name: string, v: string) => {
		values[name] = v;
		delete serverProblems[name];
	};
	const dirty = $derived(mode !== '' || split.rows.some((i) => isChanged(i, values[i.name])));
	function reset() {
		const start = initialValues(declared);
		for (const i of split.rows) {
			edit(i.name, start[i.name] ?? '');
		}
		mode = '';
	}
	const MODES: { value: PermissionMode | ''; label: string; needs?: boolean }[] = [
		{ value: '', label: 'Default' },
		{ value: 'ask', label: 'Ask' },
		{ value: 'accept_edits', label: 'Accept edits', needs: true },
		{ value: 'auto', label: 'Auto', needs: true }
	];
	const modeText = $derived(mode === '' ? (projectDefault ? `Project default (${RUN_MODE_NAMES[projectDefault]})` : 'Project default') : RUN_MODE_NAMES[mode]);

	async function start() {
		// IMM-3212: a second click before the button shows busy starts nothing more.
		if (busy) return;
		busy = true;
		error = null;
		serverProblems = {};
		try {
			if (beforeStart) {
				const why = await beforeStart();
				if (why !== null) {
					error = `The run was not started: the workflow's edits are not saved. ${why}`;
					return;
				}
			}
			// A blank optional input is left out, as a person who skipped it.
			const given: Record<string, string> = {};
			for (const i of declared) if ((values[i.name] ?? '') !== '') given[i.name] = values[i.name];
			const registry = workflowRunsRegistry(projectID);
			onstarted(await (mode === '' ? registry.start(workflow.id, given) : registry.start(workflow.id, given, { permissionMode: mode })));
		} catch (e) {
			// IMM-3236: a 403 with the server's reason (a mode the person may not choose) is shown in its words.
			const why = e instanceof ApiError && e.status === 403 ? problemText(e.problem) : '';
			error = why !== '' ? `That run was not started: ${why}` : workflowRunErrorText(e, 'start');
			if (e instanceof ApiError && e.status === 422) serverProblems = serverInputProblems(problemText(e.problem));
		} finally {
			busy = false;
		}
	}
</script>

<ConfirmDialog title="Run workflow" confirmLabel="Start run" busyLabel="Starting…" danger={false} {busy} confirmDisabled={missing} width="32rem" {oncancel} onconfirm={start}>
	<div bind:this={form} class="form">
		<header>
			<strong class="wf">{workflow.name}</strong>
			{#if workflow.description}<span class="wfd">{workflow.description}</span>{/if}
		</header>
		{#if declared.length === 0}<p>This workflow takes no inputs.</p>{/if}
		{#each split.fields as i (i.name)}
			{@const t = inputType(i)}
			{@const bad = problem(i)}
			{@const describedby = [i.description ? `run-input-${i.name}` : '', bad ? `run-input-${i.name}-bad` : ''].filter(Boolean).join(' ') || undefined}
			<label class="field">
				<span class="flabel">{i.label}<span class="req"> (required)</span></span>
				{#if t === 'choice'}
					<select
						value={values[i.name] ?? ''}
						onchange={(e) => edit(i.name, e.currentTarget.value)}
						required
						aria-required="true"
						aria-invalid={bad ? true : undefined}
						aria-describedby={describedby}
					>
						<option value="">Choose…</option>
						{#each i.options ?? [] as o (o)}<option value={o}>{o}</option>{/each}
					</select>
				{:else if t === 'number'}
					<input
						type="number"
						inputmode={i.integer ? 'numeric' : 'decimal'}
						min={i.min ?? undefined}
						max={i.max ?? undefined}
						step={i.integer ? 1 : 'any'}
						value={values[i.name] ?? ''}
						oninput={(e) => edit(i.name, e.currentTarget.value)}
						required
						aria-required="true"
						aria-invalid={bad ? true : undefined}
						aria-describedby={describedby}
					/>
				{:else}
					<input type="text" value={values[i.name] ?? ''} oninput={(e) => edit(i.name, e.currentTarget.value)} required aria-required="true" aria-describedby={describedby} />
				{/if}
				{#if i.description}<small id="run-input-{i.name}">{i.description}</small>{/if}
				{#if bad}<small class="bad" id="run-input-{i.name}-bad" role="alert">{bad}</small>{/if}
			</label>
		{/each}

		{#snippet row(key: string, label: string, value: string, changed: boolean, bad: string, badID: string, control: Snippet)}
			<li class="row" class:open={openRow === key}>
				<button type="button" class="rowbtn" aria-expanded={openRow === key} aria-controls="{uid}-{key}" onclick={() => toggle(key)}>
					<span class="rl">{label}</span>
					<span class="rv" class:changed class:badv={bad !== ''}>{value}</span>
					<span class="chev" aria-hidden="true">{openRow === key ? '▾' : '›'}</span>
				</button>
				{#if openRow === key}<div class="panel" id="{uid}-{key}">{@render control()}</div>{/if}
				{#if bad}<small class="bad rowbad" id={badID} role="alert">{bad}</small>{/if}
			</li>
		{/snippet}

		<div class="opthead">
			<h3>Options</h3>
			<button type="button" class="reset" onclick={reset} disabled={!dirty}>Reset to defaults</button>
		</div>
		<ul class="rows" aria-label="Options">
			{#each split.rows as i (i.name)}
				{@const bad = problem(i)}
				{@const kind = rowControl(i)}
				{@const v = values[i.name] ?? ''}
				{#snippet control()}
					{#if kind === 'segments'}
						{@const opts = [...(i.required ? [] : ['']), ...(i.options ?? [])]}
						<div class="segs" role="radiogroup" aria-label={i.label} aria-invalid={bad ? true : undefined}>
							{#each opts as o (o)}
								<button type="button" role="radio" aria-checked={v === o} class:on={v === o} onclick={() => edit(i.name, o)}>{o === '' ? 'none' : o}</button>
							{/each}
						</div>
					{:else if kind === 'select'}
						<select aria-label={i.label} value={v} onchange={(e) => edit(i.name, e.currentTarget.value)} aria-invalid={bad ? true : undefined}>
							{#if !i.required || v === ''}<option value="">None</option>{/if}
							{#each i.options ?? [] as o (o)}<option value={o}>{o}</option>{/each}
						</select>
					{:else if kind === 'stepper'}
						<div class="stepper">
							<button type="button" aria-label="Decrease {i.label}" onclick={() => edit(i.name, stepValue(i, v, -1))}>−</button>
							<input
								type="number"
								aria-label={i.label}
								inputmode={i.integer ? 'numeric' : 'decimal'}
								min={i.min ?? undefined}
								max={i.max ?? undefined}
								step={i.integer ? 1 : 'any'}
								value={v}
								oninput={(e) => edit(i.name, e.currentTarget.value)}
								aria-invalid={bad ? true : undefined}
							/>
							<button type="button" aria-label="Increase {i.label}" onclick={() => edit(i.name, stepValue(i, v, 1))}>+</button>
						</div>
					{:else if kind === 'switch'}
						<button type="button" role="switch" class="switch" aria-checked={v === 'true'} aria-label={i.label} onclick={() => edit(i.name, v === 'true' ? 'false' : 'true')}>
							<span class="knob"></span>
						</button>
					{:else}
						<input type="text" aria-label={i.label} value={v} oninput={(e) => edit(i.name, e.currentTarget.value)} />
					{/if}
					{#if i.description}<small id="run-input-{i.name}">{i.description}</small>{/if}
				{/snippet}
				{@render row(i.name, i.label, rowValueText(i, v), isChanged(i, v), bad, `run-input-${i.name}-bad`, control)}
			{/each}
			{#snippet modeControl()}
				<div class="segs" role="radiogroup" aria-label="Permission mode" aria-describedby="{uid}-mode-says">
					{#each MODES as m (m.value)}
						{@const off = m.needs === true && !canChooseMode}
						<button type="button" role="radio" aria-checked={mode === m.value} class:on={mode === m.value} disabled={off} title={off ? NEEDS_RIGHT : undefined} onclick={() => (mode = m.value)}>{m.label}</button>
					{/each}
				</div>
				<small id="{uid}-mode-says" data-testid="run-mode-says"
					>{#if mode === 'auto'}Every step session allows each tool call its agent asks for, with no prompt, including commands and file changes.{:else if !canChooseMode}Auto-accept edits and Auto: {NEEDS_RIGHT.toLowerCase()} in this project.{:else}Every step session of the run starts in this mode.{/if}</small
				>
			{/snippet}
			{@render row('mode', 'Permission mode', modeText, mode !== '', '', '', modeControl)}
		</ul>
		{#if error}<p class="error" role="alert">{error}</p>{/if}
	</div>
</ConfirmDialog>

<style>
	.form {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}
	header {
		display: grid;
		gap: 2px;
	}
	.wf {
		overflow-wrap: anywhere;
	}
	.wfd {
		color: var(--ink-dim);
	}
	.field {
		display: grid;
		gap: var(--space-xs, 0.25rem);
	}
	.field input,
	.field select {
		min-width: 0;
	}
	.flabel {
		font-weight: 600;
	}
	.req,
	small {
		color: var(--ink-dim);
	}
	.opthead {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: var(--space-s, 0.5rem);
	}
	h3 {
		margin: 0;
		font-size: inherit;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--ink-dim);
	}
	.reset {
		border: 0;
		background: none;
		color: var(--accent, inherit);
		cursor: pointer;
		padding: 0;
	}
	.reset:disabled {
		color: var(--ink-dim);
		cursor: default;
	}
	.rows {
		list-style: none;
		margin: 0;
		padding: 0;
		border: var(--edge-width, 1px) solid var(--border);
		border-radius: var(--radius-m, 0.5rem);
		overflow: hidden;
	}
	.row + .row {
		border-top: var(--edge-width, 1px) solid var(--border);
	}
	.row.open {
		background: var(--surface-alt, color-mix(in srgb, var(--accent, currentColor) 8%, transparent));
	}
	.rowbtn {
		display: flex;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		width: 100%;
		min-height: var(--control-h, 2rem);
		padding: 0 var(--space-s, 0.5rem);
		border: 0;
		background: none;
		color: inherit;
		font: inherit;
		text-align: left;
		cursor: pointer;
	}
	.rl {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.rv {
		min-width: 0;
		max-width: 55%;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		color: var(--ink-dim);
	}
	.rv.changed {
		color: inherit;
		font-weight: 700;
	}
	.rv.badv {
		color: var(--tone-red);
	}
	.chev {
		color: var(--ink-dim);
	}
	.panel {
		display: grid;
		gap: var(--space-xs, 0.25rem);
		padding: 0 var(--space-s, 0.5rem) var(--space-s, 0.5rem);
	}
	.panel input[type='text'],
	.panel select {
		min-width: 0;
	}
	.rowbad {
		display: block;
		padding: 0 var(--space-s, 0.5rem) var(--space-xs, 0.25rem);
	}
	.segs {
		display: flex;
		border: var(--edge-width, 1px) solid var(--border);
		border-radius: var(--radius-s, 0.4rem);
		overflow: hidden;
	}
	.segs button {
		flex: 1;
		min-height: var(--control-h, 2rem);
		border: 0;
		border-left: var(--edge-width, 1px) solid var(--border);
		background: var(--surface);
		color: inherit;
		font: inherit;
		cursor: pointer;
	}
	.segs button:first-child {
		border-left: 0;
	}
	.segs button.on {
		font-weight: 700;
		background: color-mix(in srgb, var(--accent, currentColor) 14%, var(--surface));
	}
	.segs button:disabled {
		color: var(--ink-dim);
		cursor: not-allowed;
	}
	.stepper {
		display: inline-flex;
		align-items: stretch;
		justify-self: start;
	}
	.stepper input {
		width: 5rem;
		text-align: center;
	}
	.stepper button {
		min-width: var(--control-h, 2rem);
	}
	.switch {
		justify-self: start;
		position: relative;
		width: 2.5rem;
		height: 1.4rem;
		padding: 0;
		border: var(--edge-width, 1px) solid var(--border);
		border-radius: 999px;
		background: var(--surface);
		cursor: pointer;
	}
	.switch .knob {
		position: absolute;
		top: 2px;
		left: 2px;
		width: calc(1.4rem - 8px);
		height: calc(1.4rem - 8px);
		border-radius: 50%;
		background: var(--ink-dim);
		transition: transform 0.12s;
	}
	.switch[aria-checked='true'] {
		background: color-mix(in srgb, var(--accent, currentColor) 30%, var(--surface));
	}
	.switch[aria-checked='true'] .knob {
		transform: translateX(1.1rem);
		background: var(--accent, currentColor);
	}
	small.bad,
	.error {
		color: var(--tone-red);
		overflow-wrap: anywhere;
	}
</style>

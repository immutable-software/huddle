<script lang="ts">
	import OutputNode from './OutputNode.svelte';
	import YieldMark from './YieldMark.svelte';
	import YieldToggle from './YieldToggle.svelte';
	import { allRows, MAX_MAX_RUNS, modeOf, repeatLast, repeatRounds, thenChoices, unrepeat, untilChoices, untilOf, UNTITLED, WAIT_FOR, WAIT_FOR_HINT, waitForOf, type Flow, type RowChange, type StepNode, type Then, type WaitFor } from './flow';

	/**
	 * IMM-3601: the settings of the row a selected step is in, in the editor step panel: a group's mode, its fan-in rule,
	 * its join's Yield and route; a Repeat's until answer, round limit and Stop repeating. The same controls and words as
	 * FlowGraph's row labels (IMM-3193, IMM-3194, IMM-3228, IMM-3526, IMM-3567), which the minimal graph has no room for.
	 * A step alone in a plain row (or in a for-each's body as its only step) shows nothing.
	 */
	let {
		flow,
		step,
		readonly = false,
		inBody = false,
		onrowchange,
		ongiveoutcomes,
		onrepeatrounds,
		onrowyield,
		onrowthen
	}: {
		flow: Flow;
		step: StepNode;
		readonly?: boolean;
		/** The step is in a for-each's body: a parallel group's join may yield there. */
		inBody?: boolean;
		onrowchange?: (rowId: string, change: RowChange) => void;
		ongiveoutcomes?: (rowId: string) => void;
		onrepeatrounds?: (rowId: string, rounds: number) => void;
		onrowyield?: (rowId: string, on: boolean) => void;
		/** A parallel group's own route (its join's Any); none hides it. */
		onrowthen?: (rowId: string, then: Then) => void;
	} = $props();

	const row = $derived(allRows(flow.rows).find((r) => !r.forEach && r.steps.some((s) => s.id === step.id)));
	const rp = $derived(row?.repeat ? row : undefined);
	const group = $derived(row && !row.repeat && row.steps.length > 1 ? row : undefined);
	const until = $derived(rp ? untilOf(rp) : null);
	const choices = $derived(rp ? untilChoices(rp) : []);
	const lastTitle = $derived((rp && repeatLast(rp)?.title) || UNTITLED);
	const rounds = $derived(rp ? repeatRounds(rp) : 0);
	const mode = $derived(group ? modeOf(group) : 'parallel');
	const rule = $derived(group ? waitForOf(group) : 'all_succeed');
	const edit = $derived(!readonly && !!onrowchange);
</script>

{#if rp}
	<section class="row-settings" class:missing={!until} role="group" aria-label="Repeat settings" data-testid="panel-repeat">
		<p class="cap"><span aria-hidden="true">↻</span> Repeat of {rp.steps.length === 1 ? '1 step' : `${rp.steps.length} steps`}</p>
		<p class="line">
			<span>Until</span>
			{#if choices.length > 0}
				<select aria-label="Repeat until" value={until?.id ?? ''} disabled={!edit} onchange={(e) => onrowchange?.(rp.id, { repeat: { untilOutcomeId: e.currentTarget.value || null } })}>
					{#if !until}<option value="" disabled>pick an output</option>{/if}
					{#each choices as o (o.id)}<option value={o.id}>{o.label?.trim() || 'Unnamed output'}</option>{/each}
				</select>
			{:else}
				<span class="dim">give {lastTitle} outputs</span>
				{#if edit && ongiveoutcomes}
					<button type="button" class="btn" aria-label="Give {lastTitle} the outputs Done and Try again" onclick={() => ongiveoutcomes(rp.id)}><span aria-hidden="true">+</span> Add outputs</button>
				{/if}
			{/if}
		</p>
		<p class="line">
			{#if edit && onrepeatrounds}
				<span>At most</span>
				<input class="rounds" type="number" min="1" max={MAX_MAX_RUNS} step="1" value={rounds} aria-label="Repeat at most, times (1 to {MAX_MAX_RUNS})" title="Each step here runs at most this many times in one run: one time more fails the run" onchange={(e) => { const n = Number(e.currentTarget.value); if (Number.isInteger(n) && n >= 1 && n <= MAX_MAX_RUNS) onrepeatrounds(rp.id, n); else e.currentTarget.value = String(rounds); }} />
				<span>times</span>
			{:else}
				<span title="Each step here runs at most {rounds} times in one run: one time more fails the run">At most {rounds} times</span>
			{/if}
			<span class="dim">· round {rounds + 1} fails the run</span>
		</p>
		{#if edit}
			<button type="button" class="btn" aria-label={rp.steps.length > 1 ? `Stop repeating these ${rp.steps.length} steps` : `Stop repeating ${lastTitle}`} onclick={() => onrowchange?.(rp.id, unrepeat(rp))}>
				<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" fill="none" /></svg>
				Stop repeating
			</button>
		{/if}
	</section>
{:else if group}
	<section class="row-settings" role="group" aria-label="How this group runs" data-testid="panel-group">
		<p class="cap">Group of {group.steps.length} steps</p>
		<p class="line">
			<button type="button" class="btn mode" aria-pressed={mode === 'parallel'} aria-label="Parallel" disabled={!edit} title="Parallel: run these steps at the same time" onclick={() => onrowchange?.(group.id, { mode: 'parallel' })}><span aria-hidden="true">⇉</span> Parallel</button>
			<!-- IMM-3193: a sequential group has no fan-in, so it drops the rule. -->
			<button type="button" class="btn mode" aria-pressed={mode === 'sequential'} aria-label="Sequential" disabled={!edit} title="Sequential: run these steps one after another, left to right" onclick={() => onrowchange?.(group.id, { mode: 'sequential', waitFor: undefined, joinYield: undefined })}><span aria-hidden="true">→</span> Sequential</button>
			{#if inBody && mode === 'parallel'}
				<!-- IMM-3228: in a body, a parallel group's join may yield its branch summary. -->
				{#if edit && onrowyield}
					<YieldToggle on={group.joinYield === true} name="the join of {group.steps.map((s) => s.title.trim() || UNTITLED).join(', ')}" what="join" ontoggle={(on) => onrowyield(group.id, on)} />
				{:else if group.joinYield}
					<YieldMark />
				{/if}
			{/if}
		</p>
		{#if mode === 'parallel'}
			<label class="line">
				<span>Continue when</span>
				<select aria-label="Continue when" value={rule} disabled={!edit} title={WAIT_FOR_HINT[rule]} aria-describedby="panel-wait-for-hint-{group.id}" onchange={(e) => onrowchange?.(group.id, { waitFor: e.currentTarget.value as WaitFor })}>
					{#each WAIT_FOR as w (w.value)}<option value={w.value} title={WAIT_FOR_HINT[w.value]}>{w.label}</option>{/each}
				</select>
				<span class="sr-only" id="panel-wait-for-hint-{group.id}">{WAIT_FOR_HINT[rule]}</span>
			</label>
			{#if onrowthen}
				<!-- IMM-3567: the group's own route, once its branches are done. -->
				<p class="line"><span>Then</span><OutputNode name="Output of the parallel group" value={group.then} choices={thenChoices(flow, group.id)} {readonly} onthen={(t) => onrowthen(group.id, t)} /></p>
			{/if}
		{/if}
	</section>
{/if}

<style>
	.row-settings {
		display: grid;
		gap: 0.25rem;
		padding: 0.375rem 0.5rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
	}
	.row-settings.missing {
		border-color: var(--tone-amber, var(--divider));
	}
	.cap {
		margin: 0;
		color: var(--ink-dim);
	}
	.line {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.375rem;
		margin: 0;
	}
	.dim {
		color: var(--ink-dim);
	}
	.rounds {
		width: 3.5rem;
		padding: 0.0625rem 0.25rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: var(--surface);
		color: inherit;
		font: inherit;
	}
	select {
		font: inherit;
	}
	.btn {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
		justify-self: start;
		padding: 0.125rem 0.375rem;
		border: 1px solid var(--divider);
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}
	.btn:hover:not(:disabled),
	.btn:focus-visible {
		background: var(--hover);
	}
	.btn.mode[aria-pressed='true'] {
		border-color: var(--accent);
		background: color-mix(in srgb, var(--accent) 12%, transparent);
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
</style>

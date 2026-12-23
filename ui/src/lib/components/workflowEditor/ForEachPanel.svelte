<script lang="ts">
	import { tick } from 'svelte';
	import { inertOutside } from '$lib/inertOutside';
	import ForEachBody from './ForEachBody.svelte';
	import StopAnswerPicker from './StopAnswerPicker.svelte';
	import TimeLimitField from './TimeLimitField.svelte';
	import YieldMark from './YieldMark.svelte';
	import YieldToggle from './YieldToggle.svelte';
	import OutputNode from './OutputNode.svelte';
	import type { ForEachCalls } from './calls';
	import { callFormView } from './serverFlow';
	import { bodyOf, forEachSource, forEachWarning, MAX_CONCURRENCY, thenChoices, yieldNames, UNTITLED, type Flow, type Row, type RowChange, type Then } from './flow';

	/**
	 * IMM-3602: a for-each's settings, in the shell of the step panel (EditorStepPanel: a floating panel at the right, a
	 * bottom sheet on a phone), opened by selecting the frame's header on the minimal graph. The controls and words are
	 * FlowGraph's for-each label (IMM-3525, IMM-3530, IMM-3567) and ForEachBody's call form (IMM-3191, IMM-3228), which the
	 * frame header has no room for. Escape or Close hands focus back to the frame's header (`data-fhead`).
	 */
	let {
		row,
		flow,
		calls,
		readonly = false,
		phone = false,
		inBody = false,
		onrowchange,
		onrowyield,
		onrowthen,
		onremoveforeach,
		onunyieldcall,
		onclose
	}: {
		/** The for-each's row (`row.forEach` set). */
		row: Row;
		flow: Flow;
		calls?: ForEachCalls;
		readonly?: boolean;
		phone?: boolean;
		/** The for-each is in another for-each's body: it may yield to it. */
		inBody?: boolean;
		onrowchange: (rowId: string, change: RowChange) => void;
		onrowyield?: (rowId: string, on: boolean) => void;
		/** The for-each's own route (its Any, once all items are done); none hides it. */
		onrowthen?: (rowId: string, then: Then) => void;
		onremoveforeach?: (rowId: string) => void;
		onunyieldcall?: (rowId: string) => void;
		onclose: () => void;
	} = $props();

	const fe = $derived(row.forEach!);
	const source = $derived(forEachSource(flow, row));
	const listName = $derived(source?.field.label || 'a missing list');
	const warning = $derived(forEachWarning(flow, row));
	const view = $derived(callFormView({ ...row, forEach: fe }));
	const callForm = $derived(bodyOf(view.forEach).length === 0 && view.forEach.workflowId !== null);
	const yielded = $derived(yieldNames(view.forEach));
	const name = $derived(fe.name.trim() || 'For each');

	let panel: HTMLElement | undefined = $state();
	let heading: HTMLInputElement | undefined = $state();
	let nameDraft = $state('');
	$effect(() => {
		nameDraft = fe.name;
	});
	// IMM-3587: only when another for-each is shown, not on every edit of this one.
	const rowId = $derived(row.id);
	$effect(() => {
		void rowId;
		void tick().then(() => heading?.focus({ preventScroll: true }));
	});
	$effect(() => {
		if (!phone || !panel) return;
		return inertOutside(panel);
	});
	function commitName() {
		const next = nameDraft.trim() || fe.name;
		nameDraft = next;
		if (next !== fe.name) onrowchange(row.id, { forEach: { ...fe, name: next } });
	}
	function close() {
		const id = row.id;
		onclose();
		void tick().then(() => document.querySelector<HTMLElement>(`[data-fhead="${CSS.escape(id)}"]`)?.focus({ preventScroll: true }));
	}
	function keydown(e: KeyboardEvent) {
		if (e.key === 'Escape' && !e.defaultPrevented) {
			e.preventDefault();
			e.stopPropagation();
			close();
		}
	}
</script>

{#if phone}<button type="button" class="scrim" aria-label="Close the panel of {name}" tabindex="-1" onclick={close}></button>{/if}
<div bind:this={panel} class="step-panel" class:sheet={phone} role="dialog" aria-modal={phone ? 'true' : undefined} aria-label="For each settings" data-testid="foreach-panel" tabindex="-1" onkeydown={keydown}>
	<header class="head">
		<div class="line">
			<span class="kind"><span aria-hidden="true">⟳</span> For each</span>
			<span class="list" title={source ? `${source.field.label}, from ${source.step.title || UNTITLED}` : 'The list this ran over is gone, or is no longer a list'}>{source?.field.label || 'missing list'}</span>
			<span class="spacer"></span>
			{#if !readonly && onremoveforeach}
				<button type="button" class="btn danger" aria-label="Remove for each over {listName}" onclick={() => onremoveforeach(row.id)}>
					<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" fill="none" /></svg>
					Remove for each
				</button>
			{/if}
			<button type="button" class="btn" onclick={close}>
				<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" fill="none" /></svg>
				Close
			</button>
		</div>
		<input bind:this={heading} class="title" bind:value={nameDraft} {readonly} aria-label="For each name" placeholder="For each" onblur={commitName} onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), commitName())} />
	</header>
	<div class="body">
		<section class="settings" role="group" aria-label="For each settings">
			<p class="line">
				<span>Items at a time</span>
				<select aria-label="Items at a time" value={fe.concurrency} disabled={readonly} onchange={(e) => onrowchange(row.id, { forEach: { ...fe, concurrency: Number(e.currentTarget.value) } })}>
					{#each Array.from({ length: MAX_CONCURRENCY }, (_, i) => i + 1) as n (n)}<option value={n}>{n} at a time</option>{/each}
				</select>
			</p>
			<!-- IMM-3525: the answer that ends the for-each early, picked from what an item can end on. -->
			<p class="line"><StopAnswerPicker forEach={view.forEach} {calls} {readonly} onchange={(stopAnswer) => onrowchange(row.id, { forEach: { ...fe, stopAnswer } })} /></p>
			<!-- IMM-3530: how long the whole fan-out may run; past it the open items are cancelled. -->
			<p class="line"><TimeLimitField id="fe-{row.id}-time-limit" value={fe.timeLimit} {name} {readonly} onchange={(timeLimit) => onrowchange(row.id, { forEach: { ...fe, timeLimit } })} /></p>
			{#if inBody}
				<!-- IMM-3228: a nested for-each may yield its own output to the for-each around it. -->
				<p class="line">
					{#if !readonly && onrowyield}
						<YieldToggle on={fe.yield === true} {name} what="for-each" ontoggle={(on) => onrowyield(row.id, on)} />
					{:else if fe.yield}
						<YieldMark />
					{/if}
				</p>
			{/if}
			<p class="line dim">
				<span title="After an item fails no more start, and the for-each fails">Continue when all succeed</span>
				{#if !callForm}
					<span aria-hidden="true">·</span>
					{#if yielded.length > 0}
						<span data-testid="foreach-yields" title="Each finished execution of {yielded.join(', ')} adds to the for-each's output">Yields: {yielded.join(', ')}</span>
					{:else}
						<span data-testid="foreach-yields" title="Mark a step in the body Yield to add its output to the for-each's output">Yields nothing</span>
					{/if}
				{/if}
			</p>
			<!-- IMM-3567: the for-each's own route, once all its items are done. -->
			{#if onrowthen}
				<p class="line"><span>Then</span><OutputNode name="Output of {name}" value={row.then} choices={thenChoices(flow, row.id)} {readonly} onthen={(t) => onrowthen(row.id, t)} /></p>
			{/if}
		</section>
		<ForEachBody rowId={row.id} forEach={view.forEach} {warning} {calls} {readonly} onunyield={!readonly && onunyieldcall ? () => onunyieldcall(row.id) : undefined} onpick={(next) => onrowchange(row.id, { forEach: view.pick(next) })} />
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
		flex-wrap: wrap;
		align-items: center;
		gap: 0.375rem;
		margin: 0;
	}
	.spacer {
		flex: 1;
	}
	.kind,
	.list {
		color: var(--ink-dim);
	}
	.list {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		max-width: 10rem;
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
	.settings {
		display: grid;
		gap: 0.25rem;
	}
	.dim {
		color: var(--ink-dim);
	}
	select {
		font: inherit;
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
	@media (pointer: coarse) {
		.btn {
			min-height: var(--touch, 44px);
		}
	}
</style>

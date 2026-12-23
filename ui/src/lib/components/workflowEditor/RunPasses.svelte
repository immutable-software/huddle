<script lang="ts">
	import ItemStrip from './ItemStrip.svelte';
	import PassPicker from './PassPicker.svelte';
	import type { RowRun } from './runGraph';

	/**
	 * IMM-3609: a for-each's header in a run (the pass strip, which pass is drawn, a pass waiting for an answer, the link to
	 * the pass's run), as MinimalGraph's `frameHead`. Shared by the run view and the editor's run mode.
	 */
	let {
		rowId,
		row,
		phone = false,
		runHref,
		errors,
		onpick
	}: {
		rowId: string;
		row: Extract<RowRun, { kind: 'foreach' }> | undefined;
		phone?: boolean;
		runHref?: (runID: string) => string;
		/** IMM-3229: why a child run could not be read, by run id (EditorRunState `childErrors`), noted on the pass shown. */
		errors?: Readonly<Record<string, string>>;
		/** The pass chosen: the row's selection key and the item's index. */
		onpick: (key: string | undefined, index: number) => void;
	} = $props();
	const list = $derived(row?.items?.list ?? []);
	const picked = $derived(row?.selected === undefined ? undefined : list.find((i) => i.index === row.selected));
	const why = $derived(picked?.runID ? errors?.[picked.runID] : undefined);
</script>

{#if row}
	<span class="runline" data-testid="frame-run" data-run-state={row.card?.state}>
		{#if list.length > 0}
			{#if list.length > 5}
				<PassPicker items={list} selected={row.selected} label="Passes of {rowId}" onselect={(i) => onpick(row.key, i)} />
			{:else}
				<ItemStrip items={list} selected={row.selected} label="Passes of {rowId}" {phone} compact onselect={(i) => onpick(row.key, i)} />
			{/if}
			{#if row.selected !== undefined}<span data-testid="pass-of">Pass {row.selected + 1} of {row.items?.total ?? list.length}</span>{/if}
		{:else if row.card}
			{row.card.label}
		{/if}
		{#if row.waiting}
			{#if runHref}<a class="frame-link" href={runHref(row.waiting.runID)} data-testid="frame-run-waiting">Pass {row.waiting.index + 1} needs an answer</a>{:else}<span data-testid="frame-run-waiting">Pass {row.waiting.index + 1} needs an answer</span>{/if}
		{/if}
		{#if row.call?.runID && runHref}<a class="frame-link" href={runHref(row.call.runID)} data-testid="open-item-run">Open pass {row.call.index + 1}</a>{/if}
		{#if picked && why}<span class="warn" role="alert" data-testid="child-run-error">Couldn't read item {picked.index + 1}'s run. {why}</span>{/if}
	</span>
{/if}

<style>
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

	.warn {
		color: var(--tone-red, var(--red));
	}

	.frame-link {
		color: inherit;
	}
</style>

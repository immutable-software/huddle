<script lang="ts" module>
	/** A column of a SettingsTable in table mode. `compare` makes it sortable from its header. */
	export type SettingsColumn<T> = {
		key: string;
		label: string;
		compare?: (a: T, b: T) => number;
	};

	export type SortDir = 'ascending' | 'descending';
</script>

<script lang="ts" generics="T">
	import { tick, type Snippet } from 'svelte';

	/**
	 * The list on a settings page (IMM-3390, docs/design-guidelines.md "Settings pages"): one bordered surface of
	 * compact rows (`--row-h`), each thing's text first and its actions at the right, an empty line in place of the
	 * rows, a load error in place of the rows, and a row action's error above them (focused when it appears).
	 *
	 * Without `columns` it is a list (`role=list`, one `row` snippet per item). With `columns` it is a `<table>`: one
	 * `cell` snippet per column, and a column with `compare` sorts from its header button. `onsort` takes the sort
	 * over (a server-side sort): the rows are then shown in the order given.
	 */
	let {
		label,
		items,
		key,
		row,
		columns,
		cell,
		actions,
		actionsLabel = 'Actions',
		detail,
		detailOpen,
		detailId,
		rowTestId,
		empty,
		error = null,
		actionError = null,
		sortKey = $bindable(null),
		sortDir = $bindable('ascending'),
		onsort
	}: {
		/** The accessible name of the list or table. */
		label: string;
		items: T[];
		key: (item: T) => string;
		/** List mode: the row's text. */
		row?: Snippet<[T]>;
		/** Table mode: the columns, then `cell` draws each. */
		columns?: SettingsColumn<T>[];
		cell?: Snippet<[T, SettingsColumn<T>]>;
		/** The row's actions, at its right. */
		actions?: Snippet<[T]>;
		/** Table mode: the visually hidden header of the actions column. */
		actionsLabel?: string;
		/** Table mode: an expanded row's content, a full-width row under its item when `detailOpen` says so. */
		detail?: Snippet<[T]>;
		detailOpen?: (item: T) => boolean;
		/** The id of the detail row, for the expander's `aria-controls`. */
		detailId?: (item: T) => string;
		/** A `data-testid` for each row. */
		rowTestId?: string;
		/** What an empty list shows: a line of text, or a snippet. */
		empty: string | Snippet;
		/** A failed load: shown in place of the rows. */
		error?: string | null;
		/** A failed row action: shown above the rows and focused. */
		actionError?: string | null;
		sortKey?: string | null;
		sortDir?: SortDir;
		onsort?: (key: string, dir: SortDir) => void;
	} = $props();

	let actionErrorEl: HTMLElement | undefined = $state();

	$effect(() => {
		if (actionError) tick().then(() => actionErrorEl?.focus());
	});

	const sorted = $derived.by(() => {
		if (!columns || onsort || sortKey === null) return items;
		const col = columns.find((c) => c.key === sortKey);
		if (!col?.compare) return items;
		const cmp = col.compare;
		const out = [...items].sort(cmp);
		return sortDir === 'descending' ? out.reverse() : out;
	});

	function sortBy(c: SettingsColumn<T>) {
		const dir: SortDir = sortKey === c.key && sortDir === 'ascending' ? 'descending' : 'ascending';
		sortKey = c.key;
		sortDir = dir;
		onsort?.(c.key, dir);
	}
</script>

<div class="settings-table">
	{#if actionError}
		<p class="settings-error" role="alert" tabindex="-1" bind:this={actionErrorEl}>{actionError}</p>
	{/if}
	{#if error}
		<p class="settings-error" role="alert">{error}</p>
	{:else if items.length === 0}
		{#if typeof empty === 'string'}
			<p class="settings-empty">{empty}</p>
		{:else}
			<div class="settings-empty">{@render empty()}</div>
		{/if}
	{:else if columns}
		<div class="settings-scroll">
			<table aria-label={label}>
				<thead>
					<tr>
						{#each columns as c (c.key)}
							<th scope="col" aria-sort={c.compare ? (sortKey === c.key ? sortDir : 'none') : undefined}>
								{#if c.compare}
									<button type="button" class="settings-sort" onclick={() => sortBy(c)}>
										{c.label}<span class="settings-sort-glyph" aria-hidden="true"
											>{sortKey === c.key ? (sortDir === 'ascending' ? '▲' : '▼') : '↕'}</span
										>
									</button>
								{:else}
									{c.label}
								{/if}
							</th>
						{/each}
						{#if actions}<th scope="col" class="settings-actions-head"><span class="sr-only">{actionsLabel}</span></th>{/if}
					</tr>
				</thead>
				<tbody>
					{#each sorted as item (key(item))}
						<tr data-testid={rowTestId}>
							{#each columns as c (c.key)}
								<td>{@render cell?.(item, c)}</td>
							{/each}
							{#if actions}<td class="settings-actions-cell"><div class="settings-row-actions">{@render actions(item)}</div></td>{/if}
						</tr>
						{#if detail && detailOpen?.(item)}
							<tr class="settings-detail" id={detailId?.(item)}>
								<td colspan={columns.length + (actions ? 1 : 0)}>{@render detail(item)}</td>
							</tr>
						{/if}
					{/each}
				</tbody>
			</table>
		</div>
	{:else}
		<ul class="settings-rows" aria-label={label}>
			{#each items as item (key(item))}
				<li class="settings-row" data-testid={rowTestId}>
					<div class="settings-row-main">{@render row?.(item)}</div>
					{#if actions}<div class="settings-row-actions">{@render actions(item)}</div>{/if}
				</li>
			{/each}
		</ul>
	{/if}
</div>

<style>
	.settings-table {
		display: grid;
		gap: var(--space-xs);
		min-width: 0;
		max-width: 44rem;
	}

	.settings-error {
		margin: 0;
		color: var(--red);
		overflow-wrap: anywhere;
	}

	.settings-empty {
		margin: 0;
		color: var(--ink-dim);
	}

	.settings-rows,
	.settings-scroll {
		border: var(--edge-width) solid var(--border);
		border-radius: var(--radius-m);
		background: var(--surface);
		box-shadow: var(--shadow-card);
		min-width: 0;
	}

	.settings-rows {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.settings-scroll {
		overflow-x: auto;
	}

	.settings-row {
		display: flex;
		align-items: center;
		gap: var(--space-s) var(--space-m);
		min-height: var(--row-h);
		padding: var(--row-pad-y) var(--row-pad-x);
		min-width: 0;
	}

	.settings-row + .settings-row {
		border-top: 1px solid var(--divider);
	}

	/* Name, then ids, then a meta line: an item that does not fit takes a line of its own. */
	.settings-row-main {
		flex: 1 1 12rem;
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0 var(--space-s);
		min-width: 0;
	}

	.settings-row-main > :global(*) {
		min-width: 0;
		max-width: 100%;
	}

	.settings-row-actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-xxs);
		flex-shrink: 0;
		margin-left: auto;
	}

	.settings-table :global(.name) {
		font-weight: var(--font-semibold);
		overflow-wrap: anywhere;
	}

	.settings-table :global(.mono) {
		color: var(--ink-dim);
		font-family: var(--font-mono);
		overflow-wrap: anywhere;
	}

	.settings-table :global(.meta) {
		flex-basis: 100%;
		font-size: var(--text-s);
		color: var(--ink-dim);
	}

	table {
		width: 100%;
		border-collapse: collapse;
	}

	th,
	td {
		text-align: left;
		vertical-align: middle;
		padding: var(--row-pad-y) var(--row-pad-x);
		height: var(--row-h);
	}

	th {
		font-weight: var(--font-semibold);
		color: var(--ink-dim);
		white-space: nowrap;
	}

	tbody tr {
		border-top: 1px solid var(--divider);
	}

	/* An expanded row sits with its item: no divider between them, and the height follows its content. */
	tbody tr.settings-detail {
		border-top: 0;
	}

	.settings-detail td {
		height: auto;
		padding-top: 0;
	}

	.settings-actions-cell {
		width: 1%;
		white-space: nowrap;
	}

	.settings-sort {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
		min-height: var(--control-h);
		padding: 0;
		border: 0;
		background: none;
		font: inherit;
		color: inherit;
		cursor: pointer;
	}

	.settings-sort-glyph {
		font-size: 0.8em;
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip: rect(0 0 0 0);
		white-space: nowrap;
	}

	/* On a phone the actions go under the text, so the text has the row's full width. */
	@media (max-width: 520px) {
		.settings-row {
			flex-wrap: wrap;
		}

		.settings-row-actions {
			margin-left: 0;
			justify-content: flex-start;
		}
	}
</style>

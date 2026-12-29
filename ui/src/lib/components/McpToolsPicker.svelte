<script lang="ts">
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';

	/**
	 * The "Select tools…" dialog (IMM-3638): a filter, Select all / none for the filtered set, and one item per tool
	 * (the checkbox on the name line, the description on its own line below, clamped to two lines and expandable).
	 * The list scrolls inside the dialog; the buttons stay in view. A selected name the server no longer lists is
	 * grouped under "No longer offered". `onapply` gets the chosen names.
	 */
	let {
		serverName,
		catalog,
		selected,
		readonly = false,
		oncancel,
		onapply
	}: {
		serverName: string;
		catalog: { name: string; description?: string }[];
		selected: string[];
		readonly?: boolean;
		oncancel: () => void;
		onapply: (names: string[]) => void;
	} = $props();

	// Seeded once from the choice when the dialog opens: it is a draft until Use selection.
	// svelte-ignore state_referenced_locally
	let ticked = $state<string[]>([...selected]);
	let filter = $state('');
	let expanded = $state<string[]>([]);

	const q = $derived(filter.trim().toLowerCase());
	const shown = $derived(
		q ? catalog.filter((t) => t.name.toLowerCase().includes(q) || (t.description ?? '').toLowerCase().includes(q)) : catalog
	);
	const missing = $derived(ticked.filter((n) => !catalog.some((t) => t.name === n)));
	const missingShown = $derived(q ? missing.filter((n) => n.toLowerCase().includes(q)) : missing);

	function tick(name: string, on: boolean) {
		ticked = on ? (ticked.includes(name) ? ticked : [...ticked, name]) : ticked.filter((n) => n !== name);
	}
	function selectAll() {
		const add = shown.map((t) => t.name).filter((n) => !ticked.includes(n));
		ticked = [...ticked, ...add];
	}
	function selectNone() {
		const drop = new Set([...shown.map((t) => t.name), ...missingShown]);
		ticked = ticked.filter((n) => !drop.has(n));
	}
	function toggle(name: string) {
		expanded = expanded.includes(name) ? expanded.filter((n) => n !== name) : [...expanded, name];
	}
</script>

<ConfirmDialog
	title="Select tools of {serverName}"
	confirmLabel="Use selection"
	confirmGlyph="✓"
	cancelLabel={readonly ? 'Close' : 'Cancel'}
	cancelGlyph="✕"
	busyLabel="Saving…"
	danger={false}
	hideConfirm={readonly}
	confirmDisabled={ticked.length === 0}
	width="36rem"
	{oncancel}
	onconfirm={() => onapply(ticked)}
>
	<div class="picker" role="group" aria-label="Select tools of {serverName}">
		<input class="filter" type="search" placeholder="Filter tools" aria-label="Filter tools" bind:value={filter} />
		<div class="bar">
			<span class="meta" role="status">{shown.length} of {catalog.length} tools · {ticked.length} selected</span>
			{#if !readonly}
				<button type="button" class="button" onclick={selectAll} disabled={shown.length === 0}><span aria-hidden="true">☑</span> Select all</button>
				<button type="button" class="button" onclick={selectNone}><span aria-hidden="true">☐</span> Select none</button>
			{/if}
		</div>
		<ul class="names" aria-label="Tools">
			{#each shown as t (t.name)}
				<li>
					<label class="head">
						<input type="checkbox" checked={ticked.includes(t.name)} disabled={readonly} onchange={(e) => tick(t.name, e.currentTarget.checked)} />
						<code>{t.name}</code>
					</label>
					{#if t.description}
						<p class="desc" class:open={expanded.includes(t.name)}>{t.description}</p>
						<button type="button" class="more" aria-expanded={expanded.includes(t.name)} onclick={() => toggle(t.name)}>
							<span aria-hidden="true">{expanded.includes(t.name) ? '▴' : '▾'}</span>
							{expanded.includes(t.name) ? 'Less' : 'More'}<span class="sr-only"> of {t.name}</span>
						</button>
					{/if}
				</li>
			{/each}
		</ul>
		{#if shown.length === 0 && missingShown.length === 0}
			<p class="meta">{catalog.length === 0 ? 'The server returned no tools.' : 'No tool matches the filter.'}</p>
		{/if}
		{#if missingShown.length > 0}
			<h3 class="group">No longer offered</h3>
			<ul class="names" aria-label="No longer offered">
				{#each missingShown as n (n)}
					<li>
						<label class="head">
							<input type="checkbox" checked disabled={readonly} onchange={(e) => tick(n, e.currentTarget.checked)} />
							<code>{n}</code>
						</label>
						<p class="desc">The server does not list this tool now.</p>
					</li>
				{/each}
			</ul>
		{/if}
		{#if ticked.length === 0}<p class="meta">Select at least one tool, or go back and choose All tools.</p>{/if}
	</div>
</ConfirmDialog>

<style>
	.picker {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}
	.filter {
		width: 100%;
		box-sizing: border-box;
		min-height: var(--control-h);
	}
	.bar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-s, 0.5rem);
	}
	.bar .meta {
		flex: 1 1 auto;
	}
	.names {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		max-height: min(50vh, 22rem);
		overflow-y: auto;
		min-width: 0;
	}
	.names li {
		padding: var(--space-xs, 0.25rem) 0;
		border-bottom: 1px solid var(--line);
		min-width: 0;
	}
	.head {
		display: flex;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		min-height: var(--row-h);
	}
	.head input {
		width: 1.25rem;
		height: 1.25rem;
		flex: none;
	}
	.head code {
		overflow-wrap: anywhere;
	}
	.desc {
		margin: 0 0 0 1.75rem;
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
	}
	.desc.open {
		display: block;
		-webkit-line-clamp: unset;
		line-clamp: unset;
	}
	.more {
		margin: 0 0 0 1.75rem;
		padding: 0;
		border: 0;
		background: none;
		color: var(--ink-dim);
		font: inherit;
		font-size: var(--text-s);
		cursor: pointer;
	}
	.group {
		margin: 0;
		font-size: var(--text-s);
		color: var(--ink-dim);
		font-weight: 600;
	}
	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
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

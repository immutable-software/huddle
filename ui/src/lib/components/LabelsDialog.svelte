<script lang="ts">
	import { onMount, tick } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import { LABEL_COLORS, type Label, type LabelColor } from '$lib/api/labels';
	import type { LabelRow, SessionLabels } from '$lib/sessionLabels.svelte';

	/**
	 * The label picker (IMM-3302). For one session (`bulk` off) it is a checkbox list of the project's labels: ticking
	 * one puts it on the session, unticking takes it off. For the selected sessions (`bulk`) a label is chosen to add
	 * to all of them (a bulk attach never removes). A search narrows the list, `New label...` makes a label of the
	 * project (a name and a colour of the tone palette) and puts it on the session or sessions at once, and with
	 * `canManage` (the caller holds project Patch) each label can be renamed, recoloured or deleted. A change shows at
	 * once and is put back with a message when the server refuses (the store does that).
	 */
	let {
		store,
		rows,
		projectID,
		projectName = '',
		bulk = false,
		canManage = false,
		restoreFocus,
		onclose
	}: {
		store: SessionLabels;
		/** The session (one) or sessions (all of the project) to label. */
		rows: readonly LabelRow[];
		projectID: string;
		projectName?: string;
		bulk?: boolean;
		/** The caller may create, rename, recolour and delete the project's labels. */
		canManage?: boolean;
		/** Where focus goes on close when the control that opened the picker is gone. */
		restoreFocus?: () => HTMLElement | null | undefined;
		onclose: () => void;
	} = $props();

	let query = $state('');
	let busy = $state(false);
	let creating = $state(false);
	let newName = $state('');
	let newColor = $state<LabelColor>('blue');
	let editing = $state<string | null>(null);
	let editName = $state('');
	let editColor = $state<LabelColor>('blue');
	let confirming = $state<string | null>(null);
	let searchEl = $state<HTMLInputElement>();
	let nameEl = $state<HTMLInputElement>();

	// The catalogue is read again as the picker opens: labels made or changed elsewhere since the page loaded.
	onMount(() => {
		void store.load(projectID);
	});

	const labels = $derived(store.projectLabels(projectID));
	const shown = $derived(labels.filter((l) => l.name.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase())));
	const has = (l: Label) => rows.length > 0 && rows.every((r) => store.labelsOf(r).some((x) => x.id === l.id));
	const countOn = (l: Label) => rows.filter((r) => store.labelsOf(r).some((x) => x.id === l.id)).length;
	const title = $derived(bulk ? `Add a label to ${rows.length} session${rows.length === 1 ? '' : 's'}` : 'Labels');

	async function pick(l: Label, on: boolean) {
		if (busy) return;
		busy = true;
		try {
			if (bulk) {
				const done = await store.attachMany(rows, l);
				if (done === rows.length) onclose();
			} else await store.toggle(rows[0], l, on);
		} finally {
			busy = false;
		}
	}

	async function startCreate() {
		creating = true;
		newName = query.trim();
		await tick();
		nameEl?.focus();
	}

	async function create() {
		const name = newName.trim();
		if (busy || name === '') return;
		busy = true;
		try {
			const made = await store.create(projectID, name, newColor);
			if (!made) return;
			creating = false;
			newName = '';
			query = '';
			if (bulk) {
				const done = await store.attachMany(rows, made);
				if (done === rows.length) onclose();
			} else await store.toggle(rows[0], made, true);
		} finally {
			busy = false;
		}
	}

	function startEdit(l: Label) {
		editing = l.id;
		confirming = null;
		editName = l.name;
		editColor = (LABEL_COLORS as readonly string[]).includes(l.color) ? (l.color as LabelColor) : 'gray';
	}

	async function save(l: Label) {
		const name = editName.trim();
		if (busy || name === '') return;
		busy = true;
		try {
			const change: { name?: string; color?: LabelColor } = {};
			if (name !== l.name) change.name = name;
			if (editColor !== l.color) change.color = editColor;
			if (Object.keys(change).length === 0 || (await store.update(projectID, l, change))) editing = null;
		} finally {
			busy = false;
		}
	}

	async function remove(l: Label) {
		if (busy) return;
		busy = true;
		try {
			if (await store.remove(projectID, l)) {
				confirming = null;
				editing = null;
			}
		} finally {
			busy = false;
		}
	}
</script>

{#snippet swatches(value: LabelColor, set: (c: LabelColor) => void, name: string)}
	<span class="swatches" role="radiogroup" aria-label="{name} colour">
		{#each LABEL_COLORS as c (c)}
			<button type="button" role="radio" class="swatch" data-tone={c} aria-checked={value === c} aria-label={c} title={c} onclick={() => set(c)}></button>
		{/each}
	</span>
{/snippet}

<ConfirmDialog {title} confirmLabel="Done" busyLabel="Working..." hideConfirm cancelLabel="Close" danger={false} {restoreFocus} oncancel={onclose} onconfirm={onclose}>
	{#if projectName}<p class="project">{projectName}</p>{/if}
	<input class="search" type="search" bind:this={searchEl} bind:value={query} placeholder="Search labels..." aria-label="Search labels" autocomplete="off" />
	{#if store.notice}<p class="error" role="alert" data-testid="labels-notice">{store.notice}</p>{/if}
	<ul class="list" aria-label="Labels">
		{#each shown as l (l.id)}
			<li data-label={l.id}>
				{#if editing === l.id}
					<div class="edit">
						<input bind:value={editName} aria-label="Label name" maxlength="40" onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), void save(l))} />
						{@render swatches(editColor, (c) => (editColor = c), 'Label')}
						<div class="row">
							<button type="button" class="button" disabled={busy || editName.trim() === ''} onclick={() => save(l)}>Save</button>
							<button type="button" class="button" onclick={() => (editing = null)}>Cancel</button>
							{#if confirming === l.id}
								<button type="button" class="button danger" disabled={busy} onclick={() => remove(l)}>Confirm delete</button>
							{:else}
								<button type="button" class="button danger" onclick={() => (confirming = l.id)}>Delete</button>
							{/if}
						</div>
						{#if confirming === l.id}<p class="hint">Deleting {l.name} takes it off every session that has it.</p>{/if}
					</div>
				{:else}
					<span class="line">
						{#if bulk}
							<button type="button" class="pick" disabled={busy} onclick={() => pick(l, true)}>
								<span class="dot" data-tone={l.color} aria-hidden="true"></span>{l.name}
								{#if countOn(l) > 0}<span class="hint">on {countOn(l)} of {rows.length}</span>{/if}
							</button>
						{:else}
							<label class="pick">
								<input type="checkbox" checked={has(l)} disabled={busy} onchange={(e) => pick(l, e.currentTarget.checked)} />
								<span class="dot" data-tone={l.color} aria-hidden="true"></span>{l.name}
							</label>
						{/if}
						{#if canManage}<button type="button" class="button small" aria-label="Edit label {l.name}" onclick={() => startEdit(l)}>Edit</button>{/if}
					</span>
				{/if}
			</li>
		{:else}
			<li class="hint">{labels.length === 0 ? 'This project has no labels yet.' : 'No label matches.'}</li>
		{/each}
	</ul>
	{#if canManage}
		{#if creating}
			<div class="edit" role="group" aria-label="New label">
				<input bind:this={nameEl} bind:value={newName} aria-label="New label name" placeholder="Label name" maxlength="40" onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), void create())} />
				{@render swatches(newColor, (c) => (newColor = c), 'New label')}
				<div class="row">
					<button type="button" class="button" disabled={busy || newName.trim() === ''} onclick={create}>Create</button>
					<button type="button" class="button" onclick={() => (creating = false)}>Cancel</button>
				</div>
			</div>
		{:else}
			<button type="button" class="button new" onclick={startCreate}>New label...</button>
		{/if}
	{/if}
</ConfirmDialog>

<style>
	.project {
		font-size: var(--text-s, 0.85rem);
	}

	.search,
	.edit input {
		width: 100%;
		min-height: var(--touch, 44px);
		padding: 0 0.6rem;
		font: inherit;
		color: var(--ink);
		background: var(--surface);
		border: var(--edge-control) solid var(--border);
		border-radius: 0.35rem;
	}

	.list {
		display: grid;
		gap: 0.15rem;
		max-height: 16rem;
		margin: 0;
		padding: 0;
		overflow-y: auto;
		list-style: none;
	}

	.line,
	.row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.4rem;
	}

	.row {
		justify-content: flex-start;
		flex-wrap: wrap;
	}

	.pick {
		flex: 1 1 auto;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 0.5rem;
		min-height: var(--touch, 44px);
		padding: 0 0.4rem;
		font: inherit;
		color: var(--ink);
		text-align: left;
		background: none;
		border: 0;
		border-radius: 0.35rem;
		cursor: pointer;
		overflow-wrap: anywhere;
	}

	.pick:hover {
		background: color-mix(in srgb, currentColor 10%, transparent);
	}

	.pick input {
		width: 1.1rem;
		height: 1.1rem;
	}

	.dot,
	.swatch {
		flex: none;
		width: 0.75rem;
		height: 0.75rem;
		border-radius: 50%;
		background: var(--tone-gray);
	}

	.swatch {
		width: 1.6rem;
		height: 1.6rem;
		padding: 0;
		border: var(--edge-control) solid var(--border);
		cursor: pointer;
	}

	.swatch[aria-checked='true'] {
		outline: 2px solid var(--ink);
		outline-offset: 2px;
	}

	[data-tone='blue'] { background: var(--tone-blue); }
	[data-tone='green'] { background: var(--tone-green); }
	[data-tone='amber'] { background: var(--tone-amber); }
	[data-tone='purple'] { background: var(--tone-purple); }
	[data-tone='teal'] { background: var(--tone-teal); }
	[data-tone='pink'] { background: var(--tone-pink); }
	[data-tone='gray'] { background: var(--tone-gray); }
	[data-tone='red'] { background: var(--tone-red); }
	[data-tone='orange'] { background: var(--tone-orange); }

	.swatches {
		display: flex;
		flex-wrap: wrap;
		gap: 0.4rem;
	}

	.edit {
		display: grid;
		gap: var(--space-xs);
	}

	.button {
		min-height: var(--touch, 44px);
	}

	.button.danger {
		color: var(--tone-red);
	}

	.hint {
		font-size: var(--text-s, 0.85rem);
		color: var(--ink-dim);
	}

	.error {
		color: var(--tone-red);
	}
</style>

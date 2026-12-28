<script lang="ts">
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { settingsGlyphs } from '$lib/components/settings/settingsGlyphs';
	import { mcpHeaderProblem } from '$lib/mcpRules';
	import { MCP_HEADERS_MAX, type McpHeaderRow } from '$lib/mcpHeaders';

	/**
	 * The Headers list of an MCP server's form (IMM-3623, IMM-3625): one row per header, never wrapping: the name and
	 * the value truncated with an ellipsis (a secret value as dots), a Secret toggle and a trash button. Tapping a row
	 * (or Add header) opens a dialog with Name, Value, a Secret toggle, Save and Cancel; Escape or Cancel closes it with
	 * nothing changed and focus goes back to the row. A secret value is write-only: a stored one shows as blank, and
	 * leaving it blank keeps it. Turning Secret off or on for a stored row forgets the stored value.
	 *
	 * With `refs` (a project server, IMM-3624) a secret row names a secret the project's sessions receive instead of
	 * holding a value: its field takes the secret's name, offered from `secretNames`, and the value is never typed here.
	 */
	let {
		rows = $bindable(),
		idPrefix,
		disabled = false,
		refs = false,
		secretNames = []
	}: {
		rows: McpHeaderRow[];
		idPrefix: string;
		disabled?: boolean;
		refs?: boolean;
		secretNames?: string[];
	} = $props();

	/** The open dialog: the row's index (null for a new header) and the draft being edited. */
	let dialog = $state<{ index: number | null; draft: McpHeaderRow } | null>(null);
	let dialogError = $state<string | null>(null);

	function openAdd() {
		dialog = { index: null, draft: { name: '', value: '', secret: false, stored: false } };
		dialogError = null;
	}

	function openEdit(i: number) {
		dialog = { index: i, draft: { ...rows[i] } };
		dialogError = null;
	}

	function close() {
		dialog = null;
		dialogError = null;
	}

	function remove(i: number) {
		rows = rows.filter((_, j) => j !== i);
	}

	/** Secret changes what the value field means (a value or a secret's name), so a change starts it empty. */
	function flip(r: McpHeaderRow, secret: boolean): McpHeaderRow {
		return { ...r, secret, stored: false, value: r.stored || refs ? '' : r.value };
	}

	function setSecret(i: number, secret: boolean) {
		rows = rows.map((r, j) => (j === i ? flip(r, secret) : r));
	}

	function save() {
		if (!dialog) return;
		const name = dialog.draft.name.trim();
		const problem = mcpHeaderProblem(name);
		if (problem) {
			dialogError = problem;
			return;
		}
		const clash = rows.findIndex((r, j) => j !== dialog!.index && r.name.trim().toLowerCase() === name.toLowerCase());
		if (clash >= 0) {
			dialogError = `${name} is listed twice.`;
			return;
		}
		const next = { ...dialog.draft, name };
		rows = dialog.index === null ? [...rows, next] : rows.map((r, j) => (j === dialog!.index ? next : r));
		close();
	}

	function shown(r: McpHeaderRow): string {
		if (r.secret && !refs) return r.stored || r.value !== '' ? '••••••••' : '';
		return r.value;
	}
</script>

<fieldset class="headers">
	<legend>Headers</legend>
	{#each rows as row, i (i)}
		<div class="hrow">
			<button
				type="button"
				class="hmain"
				aria-label="Edit header {row.name}"
				{disabled}
				onclick={() => openEdit(i)}
			>
				<span class="hname">{row.name}</span>
				<span class="hvalue" class:dots={row.secret && !refs}>{shown(row)}</span>
			</button>
			<button
				type="button"
				class="icon"
				class:on={row.secret}
				aria-pressed={row.secret}
				aria-label="Secret {row.name}"
				title="Secret"
				{disabled}
				onclick={() => setSecret(i, !row.secret)}
			>
				<span aria-hidden="true">{settingsGlyphs.secret}</span>
			</button>
			<button type="button" class="icon" aria-label="Remove header {row.name}" title="Remove" {disabled} onclick={() => remove(i)}>
				<span aria-hidden="true">{settingsGlyphs.trash}</span>
			</button>
		</div>
	{/each}
	{#if refs}
		<datalist id="{idPrefix}-secrets">
			{#each secretNames as n (n)}<option value={n}></option>{/each}
		</datalist>
	{/if}
	<div>
		<SettingsAction glyph="add" label="Add header" disabled={disabled || rows.length >= MCP_HEADERS_MAX} onclick={openAdd} />
	</div>
</fieldset>

{#if dialog}
	{@const d = dialog.draft}
	<ConfirmDialog
		title={dialog.index === null ? 'Add header' : 'Edit header'}
		confirmLabel="Save"
		confirmGlyph={settingsGlyphs.save}
		cancelGlyph={settingsGlyphs.cancel}
		danger={false}
		busyLabel="Saving…"
		oncancel={close}
		onconfirm={save}
	>
		<div class="dfield">
			<label for="{idPrefix}-dname">Name</label>
			<input
				id="{idPrefix}-dname"
				type="text"
				value={d.name}
				oninput={(e) => (dialog!.draft.name = e.currentTarget.value)}
				placeholder="X-Api-Key"
				maxlength="64"
				autocomplete="off"
				autocapitalize="off"
				spellcheck="false"
			/>
		</div>
		<div class="dfield">
			{#if refs && d.secret}
				<label for="{idPrefix}-dvalue">Secret name</label>
				<input
					id="{idPrefix}-dvalue"
					type="text"
					value={d.value}
					oninput={(e) => (dialog!.draft.value = e.currentTarget.value)}
					placeholder="SECRET_NAME"
					list="{idPrefix}-secrets"
					autocomplete="off"
					autocapitalize="characters"
					spellcheck="false"
				/>
			{:else}
				<label for="{idPrefix}-dvalue">Value</label>
				<input
					id="{idPrefix}-dvalue"
					type={d.secret ? 'password' : 'text'}
					value={d.value}
					oninput={(e) => (dialog!.draft.value = e.currentTarget.value)}
					placeholder={d.secret && d.stored ? 'set, blank keeps it' : ''}
					autocomplete="off"
					autocapitalize="off"
					spellcheck="false"
				/>
			{/if}
		</div>
		<button
			type="button"
			class="button dsecret"
			aria-pressed={d.secret}
			onclick={() => (dialog!.draft = flip(dialog!.draft, !dialog!.draft.secret))}
		>
			<span aria-hidden="true">{settingsGlyphs.secret}</span> Secret
		</button>
		{#if dialogError}<p class="derror" role="alert">{dialogError}</p>{/if}
	</ConfirmDialog>
{/if}

<style>
	.headers {
		display: grid;
		gap: var(--space-xs, 0.25rem);
		min-width: 0;
		margin: 0;
		padding: 0;
		border: 0;
	}

	legend {
		font-weight: var(--font-semibold);
		padding: 0;
	}

	/* One line each, at the stream's small size: a name and a value that do not fit are cut with an ellipsis. */
	.hrow {
		display: flex;
		flex-wrap: nowrap;
		align-items: center;
		gap: var(--space-xs, 0.25rem);
		min-width: 0;
		font-size: var(--text-s);
	}

	.hmain {
		display: flex;
		flex: 1 1 0;
		align-items: center;
		gap: 0.5rem;
		min-width: 0;
		min-height: var(--control-h);
		padding: 0 var(--control-pad-x, 0.6rem);
		border: var(--edge-width, 1px) solid var(--border);
		border-radius: var(--radius-s, 4px);
		background: var(--surface);
		color: var(--ink);
		font: inherit;
		text-align: left;
		cursor: pointer;
	}

	.hname,
	.hvalue {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.hname {
		flex: 0 1 40%;
		font-weight: var(--font-semibold);
	}

	.hvalue {
		flex: 1 1 0;
		color: var(--ink-dim);
	}

	.hvalue.dots {
		letter-spacing: 0.05em;
	}

	.icon {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--control-h);
		min-height: var(--control-h);
		padding: 0;
		border: var(--edge-width, 1px) solid var(--border);
		border-radius: var(--radius-s, 4px);
		background: var(--surface);
		color: var(--ink);
		font: inherit;
		cursor: pointer;
	}

	.icon.on,
	.dsecret[aria-pressed='true'] {
		background: var(--surface-raised);
		border-color: var(--accent-text);
		color: var(--accent-text);
	}

	.headers :global(.button),
	.dsecret {
		min-height: var(--control-h);
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
	}

	.dsecret {
		justify-self: start;
	}

	.dfield {
		display: grid;
		gap: var(--space-xxs, 0.15rem);
	}

	.dfield label {
		font-weight: var(--font-semibold);
	}

	.dfield input {
		box-sizing: border-box;
		width: 100%;
		min-width: 0;
	}

	.derror {
		color: var(--tone-red) !important;
	}
</style>

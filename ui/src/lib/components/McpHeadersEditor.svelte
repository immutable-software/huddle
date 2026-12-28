<script lang="ts">
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { MCP_HEADERS_MAX, type McpHeaderRow } from '$lib/mcpHeaders';

	/**
	 * The Headers list of an MCP server's form (IMM-3623): rows of name, value and a Secret toggle, with add and remove.
	 * A secret value is typed into a password field and is write-only: a stored one shows as blank, and leaving it blank
	 * keeps it. Turning Secret off or on for a stored row forgets the stored value, so a new one must be entered.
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

	function add() {
		rows = [...rows, { name: '', value: '', secret: false, stored: false }];
	}

	function remove(i: number) {
		rows = rows.filter((_, j) => j !== i);
	}

	function setSecret(i: number, secret: boolean) {
		// With refs the field changes meaning (a value or a secret's name), so it starts empty.
		rows = rows.map((r, j) => (j === i ? { ...r, secret, stored: false, value: r.stored || refs ? '' : r.value } : r));
	}
</script>

<fieldset class="headers">
	<legend>Headers</legend>
	<p class="note" id="{idPrefix}-note">
		{#if refs}
			Sent on every request to the server, for example an API key for a gateway. A secret header sends the value of a
			project or organization secret, named here; the value is never shown.
		{:else}
			Sent on every request to the server, for example an API key for a gateway. A secret value is write-only: once saved it
			is never shown again.
		{/if}
	</p>
	{#each rows as row, i (i)}
		<div class="hrow">
			<input
				type="text"
				class="hname"
				bind:value={row.name}
				aria-label="Header {i + 1} name"
				placeholder="X-Api-Key"
				maxlength="64"
				autocomplete="off"
				autocapitalize="off"
				spellcheck="false"
				{disabled}
			/>
			{#if refs && row.secret}
				<input
					type="text"
					class="hvalue"
					bind:value={row.value}
					aria-label="Header {i + 1} secret name"
					placeholder="SECRET_NAME"
					list="{idPrefix}-secrets"
					autocomplete="off"
					autocapitalize="characters"
					spellcheck="false"
					{disabled}
				/>
			{:else}
				<input
					type={row.secret ? 'password' : 'text'}
					class="hvalue"
					bind:value={row.value}
					aria-label="Header {i + 1} value"
					placeholder={row.secret && row.stored ? 'set, blank keeps it' : 'value'}
					autocomplete="off"
					autocapitalize="off"
					spellcheck="false"
					{disabled}
				/>
			{/if}
			<label class="hsecret">
				<input type="checkbox" checked={row.secret} onchange={(e) => setSecret(i, e.currentTarget.checked)} {disabled} />
				<span>Secret<span class="sr-only"> header {i + 1}</span></span>
			</label>
			<SettingsAction glyph="remove" label="Remove" ariaLabel="Remove header {i + 1}" {disabled} onclick={() => remove(i)} />
		</div>
	{/each}
	{#if refs}
		<datalist id="{idPrefix}-secrets">
			{#each secretNames as n (n)}<option value={n}></option>{/each}
		</datalist>
	{/if}
	<div>
		<SettingsAction glyph="add" label="Add header" disabled={disabled || rows.length >= MCP_HEADERS_MAX} onclick={add} />
	</div>
</fieldset>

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

	.note {
		margin: 0;
		color: var(--ink-dim);
		font-size: 0.85rem;
	}

	.hrow {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs, 0.25rem);
		min-width: 0;
	}

	.hrow input[type='text'],
	.hrow input[type='password'] {
		font: inherit;
		min-height: 44px;
		color: var(--ink);
		box-sizing: border-box;
		min-width: 0;
	}

	.hname {
		flex: 1 1 9rem;
		max-width: 14rem;
	}

	.hvalue {
		flex: 2 1 12rem;
		max-width: 20rem;
	}

	.hsecret {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
	}

	.headers :global(.button) {
		min-height: var(--control-h);
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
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

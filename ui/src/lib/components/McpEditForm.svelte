<script lang="ts">
	import { untrack } from 'svelte';
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsField from '$lib/components/settings/SettingsField.svelte';
	import McpOAuthSwitch from '$lib/components/McpOAuthSwitch.svelte';
	import McpHeadersEditor from '$lib/components/McpHeadersEditor.svelte';
	import { headerInputsOf, headerRowsOf, mcpHeadersProblem, type McpHeaderOut, type McpHeaderIn, type McpHeaderRow } from '$lib/mcpHeaders';
	import { mcpUrlProblem } from '$lib/mcpRules';
	import McpTestButton from '$lib/components/McpTestButton.svelte';
	import type { McpTestBody, McpTestResult } from '$lib/api/mcpTest';

	/** The fields of an MCP server a patch may change (the same body at every tier). */
	export type McpEditPatch = {
		url?: string;
		transport?: 'http' | 'sse';
		auth_kind?: 'oauth' | 'none';
		headers?: McpHeaderIn[];
	};

	/**
	 * The Edit server form (IMM-3635), shared by the personal, project, organization and install lists. It reuses the
	 * Add form's fields: address, OAuth switch, transport and headers; the name is shown read-only (the tools are named
	 * after it). Save sends only what changed, through the tier's PATCH route. It says before Save what a change costs:
	 * a new address drops an OAuth connection and needs secret header values entered again, and so does turning OAuth
	 * off or on. A stored secret header left blank keeps its value while the address is unchanged.
	 */
	let {
		server,
		refs = false,
		secretNames = [],
		busy = false,
		error = null,
		onsave,
		oncancel,
		ontest = undefined
	}: {
		server: {
			name: string;
			url: string;
			transport: string;
			auth_kind: string;
			oauth_connected?: boolean;
			headers?: McpHeaderOut[] | null;
		};
		/** A project server: its secret headers name a secret. */
		refs?: boolean;
		secretNames?: string[];
		busy?: boolean;
		/** The server's refusal, shown above the buttons. */
		error?: string | null;
		onsave: (patch: McpEditPatch) => void | Promise<void>;
		oncancel: () => void;
		/** The tier's Test route for this server (IMM-3636); omitted, there is no Test button. */
		ontest?: (body: McpTestBody) => Promise<McpTestResult>;
	} = $props();

	// The form opens on the server as it is then; a later list reload does not reset what was typed.
	const start = untrack(() => ({
		url: server.url,
		transport: (server.transport === 'sse' ? 'sse' : 'http') as 'http' | 'sse',
		oauth: server.auth_kind === 'oauth',
		rows: headerRowsOf(server.headers, refs)
	}));
	let url = $state(start.url);
	let transport = $state<'http' | 'sse'>(start.transport);
	let oauth = $state(start.oauth);
	let rows: McpHeaderRow[] = $state(start.rows.map((r) => ({ ...r })));
	let touched = $state(false);
	let formError: string | null = $state(null);

	const urlProblem = $derived(touched || url !== start.url ? mcpUrlProblem(url.trim()) : null);
	const moved = $derived(url.trim() !== start.url);
	const authChanged = $derived(oauth !== start.oauth);
	const rowsChanged = $derived(JSON.stringify(rows) !== JSON.stringify(start.rows));
	const dropsOAuth = $derived(!!server.oauth_connected && (moved || authChanged));
	const shownError = $derived(formError ?? error);

	/** The form's values for the Test button: all of them, so a blank stored secret uses the stored value server-side. */
	function testBody(): McpTestBody | string {
		const u = url.trim();
		const urlIssue = mcpUrlProblem(u);
		if (urlIssue) return urlIssue;
		const problem = mcpHeadersProblem(rows, oauth ? 'oauth' : 'none', moved, refs);
		if (problem) return problem;
		return { url: u, transport, auth_kind: oauth ? 'oauth' : 'none', headers: headerInputsOf(rows, refs) };
	}

	async function submit() {
		formError = null;
		touched = true;
		if (mcpUrlProblem(url.trim())) return;
		const problem = mcpHeadersProblem(rows, oauth ? 'oauth' : 'none', moved, refs);
		if (problem) {
			formError = problem;
			return;
		}
		const patch: McpEditPatch = {};
		if (moved) patch.url = url.trim();
		if (transport !== start.transport) patch.transport = transport;
		if (authChanged) patch.auth_kind = oauth ? 'oauth' : 'none';
		// A new address needs the headers sent too, or its secret ones are dropped.
		if (rowsChanged || moved) patch.headers = headerInputsOf(rows, refs);
		if (Object.keys(patch).length === 0) {
			oncancel();
			return;
		}
		await onsave(patch);
	}
</script>

<div class="edit">
	<h3>Edit <code>{server.name}</code></h3>
	<SettingsForm
		label="Edit {server.name}"
		onsubmit={submit}
		{busy}
		submitLabel="Save"
		busyLabel="Saving…"
		submitGlyph="save"
		{oncancel}
		error={shownError}
		novalidate
	>
		<SettingsField id="mcp-edit-name" label="Name" help="The name cannot change: the server’s tools are named after it.">
			{#snippet children(describedby)}
				<input id="mcp-edit-name" type="text" value={server.name} readonly aria-describedby={describedby} />
			{/snippet}
		</SettingsField>
		<SettingsField id="mcp-edit-url" label="Server address" help="An http or https address." error={urlProblem}>
			{#snippet children(describedby)}
				<input
					id="mcp-edit-url"
					type="text"
					inputmode="url"
					bind:value={url}
					onblur={() => (touched = true)}
					autocomplete="off"
					autocapitalize="off"
					spellcheck="false"
					aria-invalid={urlProblem ? 'true' : undefined}
					aria-describedby={describedby}
				/>
			{/snippet}
		</SettingsField>
		<McpOAuthSwitch checked={oauth} disabled={busy} onchange={(on) => (oauth = on)} />
		<McpHeadersEditor bind:rows idPrefix="mcp-edit-headers" disabled={busy} {refs} {secretNames} />
		<SettingsField id="mcp-edit-transport" label="Transport">
			{#snippet children()}
				<select id="mcp-edit-transport" value={transport} onchange={(e) => (transport = e.currentTarget.value === 'sse' ? 'sse' : 'http')} disabled={busy}>
					<option value="http">Streamable HTTP</option>
					<option value="sse">SSE</option>
				</select>
			{/snippet}
		</SettingsField>
		{#snippet extra()}
			{#if ontest}<McpTestButton body={testBody} send={ontest} disabled={busy} />{/if}
		{/snippet}
		{#if moved}
			<p class="warn" role="note">
				A new address {dropsOAuth ? 'signs the server out (connect it again after saving) and ' : ''}needs every secret header value entered again.
			</p>
		{:else if authChanged && dropsOAuth}
			<p class="warn" role="note">Changing the sign-in signs the server out. Connect it again after saving.</p>
		{/if}
	</SettingsForm>
</div>

<style>
	.edit {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
		max-width: 30rem;
	}
	.edit h3 {
		margin: 0;
	}
	.warn {
		margin: 0;
		padding: var(--space-s) var(--space-m);
		border-left: 3px solid var(--tone-amber);
		background: var(--surface);
	}
	.edit :global(input[type='text']),
	.edit :global(select) {
		font: inherit;
		min-height: var(--control-h);
	}
</style>

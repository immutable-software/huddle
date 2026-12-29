<script lang="ts">
	import { onMount } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import McpToolsPicker from '$lib/components/McpToolsPicker.svelte';
	import { getMcpTools, setMcpTools, type McpToolsView } from '$lib/api/mcpServers';
	import { problemText, ApiError } from '$lib/api';

	/**
	 * Which of one MCP server's tools the project's sessions load (IMM-2870), in a dialog (IMM-3631).
	 * Two radios (IMM-3638): All tools (the default) and Select tools…, which opens McpToolsPicker. A list stores exactly those names, so a tool the
	 * server adds later stays out until it is ticked. The tools come from the
	 * server itself, so they are fetched when the dialog opens, never with the
	 * server list (listing dials the remote server). Everyone may look; the
	 * controls need `canManage` (ProjectMCPServers: Patch) and the API still decides.
	 */
	let {
		projectID,
		serverID,
		serverName,
		canManage = false,
		onclose,
		onreach
	}: {
		projectID: string;
		serverID: string;
		serverName: string;
		canManage?: boolean;
		onclose: () => void;
		/** What reading the tools showed: the error that made the server unreachable, or undefined when it answered. */
		onreach?: (error: string | undefined, count: number) => void;
	} = $props();

	let loading = $state(true);
	let saving = $state(false);
	let error = $state<string | null>(null);
	// The stored choice, and the server's own list read when the panel opened.
	let saved = $state<{ all: boolean; selected: string[] } | null>(null);
	let catalog = $state<{ name: string; description?: string }[]>([]);
	let catalogError = $state<string | undefined>(undefined);
	// The draft: every tool, or the ticked names.
	let all = $state(true);
	let ticked = $state<string[]>([]);

	// A saved name the server no longer lists stays on screen, so the stale choice can be seen and removed.
	const missing = $derived(ticked.filter((n) => !catalog.some((t) => t.name === n)));
	const dirty = $derived(
		saved !== null && (all !== saved.all || (!all && (ticked.length !== saved.selected.length || ticked.some((n) => !saved?.selected.includes(n)))))
	);
	const canSave = $derived(canManage && !saving && dirty && (all || ticked.length > 0));

	function adopt(v: { all: boolean; selected: string[] }) {
		saved = { all: v.all, selected: [...v.selected] };
		all = v.all;
		ticked = [...v.selected];
	}

	function describe(e: unknown, what: string): string {
		return e instanceof ApiError ? problemText(e.problem) || `Could not ${what} (${e.status}).` : `Could not ${what}.`;
	}

	onMount(async () => {
		try {
			const v = await getMcpTools(undefined, projectID, serverID);
			catalog = v.tools ?? [];
			catalogError = v.tools_error;
			adopt(v);
			onreach?.(v.tools_error || undefined, (v.tools ?? []).length);
		} catch (e) {
			error = describe(e, 'read the tools');
		} finally {
			loading = false;
		}
	});

	// Choosing Select tools… opens the picker; cancelling the first pick goes back to All tools.
	let picking = $state(false);
	let before = $state(true);
	function chooseSelect() {
		before = all;
		all = false;
		picking = true;
	}
	function applyPick(names: string[]) {
		ticked = names;
		picking = false;
	}
	function cancelPick() {
		picking = false;
		if (!all && ticked.length === 0 && before) all = true;
	}

	async function save() {
		saving = true;
		error = null;
		try {
			// The answer to a PUT has no tools: the list that is showing stays.
			adopt(await setMcpTools(undefined, projectID, serverID, all ? null : ticked));
			onclose();
		} catch (e) {
			error = describe(e, 'save');
		} finally {
			saving = false;
		}
	}
</script>

<ConfirmDialog
	title="Tools of {serverName}"
	confirmLabel="Save tools"
	confirmGlyph="✓"
	cancelLabel={canManage ? 'Cancel' : 'Close'}
	cancelGlyph="✕"
	busyLabel="Saving…"
	danger={false}
	busy={saving}
	hideConfirm={!canManage}
	confirmDisabled={!canSave}
	width="32rem"
	oncancel={onclose}
	onconfirm={save}
>
	<div class="panel" role="group" aria-label="Tools of {serverName}">
		{#if loading}<p class="meta" role="status">Reading the server's tools…</p>{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		{#if saved}
			{#if catalogError}<p class="error" role="alert">Unreachable: could not list the server's tools ({catalogError}).</p>{/if}
			<div class="choice" role="radiogroup" aria-label="Tools of {serverName}">
				<label class="check">
					<input type="radio" name="tools-{serverID}" checked={all} disabled={!canManage || saving} onchange={() => (all = true)} />
					<span>All tools<span class="sr-only"> of {serverName}</span></span>
				</label>
				<label class="check">
					<input type="radio" name="tools-{serverID}" checked={!all} disabled={!canManage || saving} onchange={chooseSelect} />
					<span title="A tool the server adds later is not loaded until you select it.">Select tools…</span>
				</label>
			</div>
			{#if !all}
				<button type="button" class="button edit" onclick={() => (picking = true)}>
					<span aria-hidden="true">✎</span>
					{canManage ? 'Edit selection' : 'View selection'}
					<span class="meta">({ticked.length} of {catalog.length + missing.length} selected)</span>
				</button>
				{#if ticked.length === 0}<p class="meta">Select at least one tool, or choose All tools.</p>{/if}
			{/if}
			{#if catalog.length === 0 && !catalogError}<p class="meta">The server returned no tools.</p>{/if}
		{/if}
	</div>
</ConfirmDialog>

{#if picking}
	<McpToolsPicker {serverName} {catalog} selected={ticked} readonly={!canManage} oncancel={cancelPick} onapply={applyPick} />
{/if}

<style>
	.panel {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}
	.choice {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-m, 1rem);
	}
	.edit {
		justify-self: start;
	}
	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
	}
	.error {
		margin: 0;
		color: var(--tone-red);
		overflow-wrap: anywhere;
	}
	.check {
		display: flex;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		min-height: var(--row-h);
	}
	.check input {
		width: 1.25rem;
		height: 1.25rem;
		flex: none;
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

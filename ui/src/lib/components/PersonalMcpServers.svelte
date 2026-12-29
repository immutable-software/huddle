<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import McpNameField from '$lib/components/McpNameField.svelte';
	import McpOAuthSwitch from '$lib/components/McpOAuthSwitch.svelte';
	import McpHeadersEditor from '$lib/components/McpHeadersEditor.svelte';
	import McpEditForm, { type McpEditPatch } from '$lib/components/McpEditForm.svelte';
	import McpTestButton from '$lib/components/McpTestButton.svelte';
	import type { McpTestBody } from '$lib/api/mcpTest';
	import McpServerRow, { type McpRowItem } from '$lib/components/McpServerRow.svelte';
	import { askToolsStatuses, mcpStatusOf, type McpToolsStatus } from '$lib/mcpStatus';
	import { settingsGlyphs } from '$lib/components/settings/settingsGlyphs';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { headerInputsOf, headerRowsOf, mcpHeadersProblem, type McpHeaderRow } from '$lib/mcpHeaders';
	import { problemText, ApiError } from '$lib/api';
	import {
		listMcpServers,
		listCatalogue,
		createMcpServer,
		patchMcpServer,
		deleteMcpServer,
		connectMcpServer,
		disconnectMcpServer,
		setMcpClient,
		completeMcpOAuth,
		testMcpServer,
		needsManualClient,
		connectErrorText,
		completeErrorText,
		getMyMcpToolsStatus,
		type McpServer,
		type CatalogueEntry
	} from '$lib/api/personalMcp';
	import { catalogueIcon, catalogueServerName, GOOGLE_TESTING_NOTE, isGoogleUrl, isSharedClientChanged, sameResource } from '$lib/mcpCatalogue';
	import { isSecureAddress, keepPastedAddress } from '$lib/mcpSignIn';
	import { mcpCallbackText, type McpCallback } from '$lib/mcpCallback';
	import { mcpAddress, mcpHost, mcpPersonalNameProblem, mcpUrlProblem, MCP_NAME_MAX, MCP_PERSONAL_PREFIX } from '$lib/mcpRules';

	/**
	 * The signed-in user's own MCP servers (IMM-2750, plan item 4h of the personal organization design): the Connections
	 * section of the account page. Each is the user's own account on that host: only they can see, connect or remove it
	 * (the routes are /api/v1/me/mcp-servers, keyed by the session's subject), and a session they start may use it under
	 * the launch rules of docs/mcp-servers.md. Servers of the organization, project or install tier are managed in their
	 * own realm's settings, not here. Nothing here shows or keeps a token: a client secret is typed into a password
	 * field, sent once and cleared.
	 */
	let {
		callback = null,
		onCallbackHandled,
		navigate = (url: string) => window.location.assign(url)
	}: {
		// The sign-in outcome the callback put in the address (/account?mcp_result=...), shown once.
		callback?: McpCallback | null;
		onCallbackHandled?: () => void;
		// Where the browser is sent to sign in; replaceable for tests.
		navigate?: (url: string) => void;
	} = $props();

	// Text plus a shape, never colour alone.


	let servers: McpServer[] = $state([]);
	let loading = $state(true);
	let listError: string | null = $state(null);
	let actionError: string | null = $state(null);
	let notice: string | null = $state(null);
	let busy = $state(false);

	// The one open question: connect (with the shared-account warning), disconnect or delete.
	let confirm: { kind: 'connect' | 'disconnect' | 'delete'; server: McpServer } | null = $state(null);
	// The manual client form, open for one server.
	let manual: McpServer | null = $state(null);
	// The connect dialog's choice; off each time it opens.
	let allowWrite = $state(false);
	// The connect dialog's redirect choice: sign in by pasting the address back (IMM-2708).
	let pasteBack = $state(false);
	// A paste-back sign-in in progress for one server: the sign-in page to open (null when only finishing one begun earlier).
	let pending: { server: McpServer; authorizeUrl: string | null } | null = $state(null);
	let pasted = $state('');
	let pasteError: string | null = $state(null);
	let clientID = $state('');
	let clientSecret = $state('');
	let clientError: string | null = $state(null);
	let clientTouched = $state(false);

	// The add form.
	let name = $state('');
	let url = $state('');
	let authKind = $state<'oauth' | 'none'>('oauth');
	let transport = $state<'http' | 'sse'>('http');
	let touched = $state({ name: false, url: false });
	let formError: string | null = $state(null);
	let headers: McpHeaderRow[] = $state([]);

	// The Edit form, open for one server (IMM-3635; it holds the headers, IMM-3623).
	let editing: McpServer | null = $state(null);
	let editError: string | null = $state(null);

	const nameProblem = $derived(touched.name ? mcpPersonalNameProblem(name) : null);
	const urlProblem = $derived(touched.url || url !== '' ? mcpUrlProblem(url.trim()) : null);
	const clientIDProblem = $derived(clientTouched && clientID.trim() === '' ? 'Enter the client id.' : null);

	function describe(e: unknown, what: string): string {
		if (e instanceof ApiError) {
			if (e.status === 403) return `You cannot ${what} MCP servers here.`;
			if (e.status === 404) return 'That server is already gone.';
			const text = problemText(e.problem);
			if (text !== '') return text;
			return `The server refused that (${e.status}). Please try again.`;
		}
		return 'Something went wrong. Please try again.';
	}

	async function load() {
		loading = true;
		listError = null;
		try {
			servers = await listMcpServers();
		} catch (e) {
			servers = [];
			listError = 'Could not load your MCP servers. Please try again.';
		} finally {
			loading = false;
		}
	}

	// The catalogue (IMM-3678): the administrator's shared sign-in apps as servers to add. A failed load shows none, and
	// custom servers work as before.
	let catalogue: CatalogueEntry[] = $state([]);
	async function loadCatalogue() {
		try {
			catalogue = await listCatalogue();
		} catch {
			catalogue = [];
		}
	}

	onMount(() => {
		void loadCatalogue();
		void load();
	});

	// Each server's status from loading its tools on the server (IMM-3684): "N tools", "Unreachable" or "Sign in again",
	// never an unverified "Connected". Asked once per server and edit, without blocking the page; cached briefly there.
	let toolsErrors: Record<string, string> = $state({});
	let toolCounts: Record<string, number> = $state({});
	let reauth: Record<string, boolean> = $state({});
	const statusAsked = new Set<string>();
	function applyToolsStatus(id: string, st: McpToolsStatus | undefined) {
		const { [id]: _e, ...errs } = toolsErrors;
		toolsErrors = st?.error ? { ...errs, [id]: st.error } : errs;
		const { [id]: _c, ...cnts } = toolCounts;
		toolCounts = st?.count !== undefined ? { ...cnts, [id]: st.count } : cnts;
		const { [id]: _r, ...re } = reauth;
		reauth = st?.reauth ? { ...re, [id]: true } : re;
	}
	$effect(() => {
		askToolsStatuses(servers, statusAsked, (s) => s.enabled, (id) => getMyMcpToolsStatus(undefined, id), applyToolsStatus);
	});

	// The callback's message, once, then the page may drop it from the URL.
	let callbackNote: { ok: boolean; text: string } | null = $state(null);
	$effect(() => {
		const c = callback;
		if (!c) return;
		untrack(() => {
			callbackNote = { ok: c.result === 'connected', text: mcpCallbackText(c) };
			onCallbackHandled?.();
		});
	});

	function resetForm() {
		name = '';
		url = '';
		authKind = 'oauth';
		transport = 'http';
		touched = { name: false, url: false };
		formError = null;
		headers = [];
	}

	/** The add form's values for the Test button (IMM-3636), or the problem that stops it. */
	function addTestBody(): McpTestBody | string {
		const u = url.trim();
		touched.url = true;
		const urlIssue = mcpUrlProblem(u);
		if (urlIssue) return urlIssue;
		const problem = mcpHeadersProblem(headers, authKind);
		if (problem) return problem;
		return { url: u, transport, auth_kind: authKind, headers: headerInputsOf(headers) };
	}

	async function add(event: SubmitEvent) {
		event.preventDefault();
		formError = null;
		actionError = null;
		notice = null;
		touched = { name: true, url: true };
		if (nameProblem || urlProblem) return;
		const headersProblem = mcpHeadersProblem(headers, authKind);
		if (headersProblem) {
			formError = headersProblem;
			return;
		}
		const input = {
			name,
			url: url.trim(),
			transport,
			auth_kind: authKind,
			oauth_callback: 'web' as const,
			enabled: true,
			...(headers.length > 0 ? { headers: headerInputsOf(headers) } : {})
		};
		busy = true;
		try {
			const made = await createMcpServer(undefined, input);
			resetForm();
			notice = made.auth_kind === 'oauth' ? `${made.name} added. Connect it to sign in.` : `${made.name} added.`;
			await load();
		} catch (e) {
			formError = describe(e, 'change');
		} finally {
			busy = false;
		}
	}

	// Choosing a catalogue entry: the user's own my_<name> server at the entry's url, then straight to Connect. A server
	// the user already has at that url is connected instead of added again.
	async function addFromCatalogue(entry: CatalogueEntry) {
		formError = null;
		actionError = null;
		notice = null;
		callbackNote = null;
		const have = servers.find((s) => s.auth_kind === 'oauth' && sameResource(s.url, entry.url));
		if (have) {
			ask('connect', have);
			return;
		}
		busy = true;
		let made: McpServer;
		try {
			made = await createMcpServer(undefined, {
				name: catalogueServerName(entry.name, new Set(servers.map((s) => s.name))),
				url: entry.url,
				transport: 'http',
				auth_kind: 'oauth',
				oauth_callback: 'web',
				enabled: true
			});
		} catch (e) {
			actionError = `Could not add ${entry.name}. ${describe(e, 'change')}`;
			busy = false;
			return;
		}
		busy = false;
		await load();
		ask('connect', servers.find((s) => s.id === made.id) ?? made);
	}

	function ask(kind: 'connect' | 'disconnect' | 'delete', server: McpServer) {
		actionError = null;
		notice = null;
		callbackNote = null;
		manual = null;
		allowWrite = false;
		pasteBack = server.oauth_callback === 'loopback';
		confirm = { kind, server };
	}

	async function connect(server: McpServer) {
		busy = true;
		actionError = null;
		// Set once the setting has been changed, which signs the server out whatever happens next.
		let settingChanged = false;
		try {
			// The redirect choice is the server's setting: change it first, which signs the server out.
			if (pasteBack !== (server.oauth_callback === 'loopback')) {
				const next = await patchMcpServer(undefined, server.id, { oauth_callback: pasteBack ? 'loopback' : 'web' });
				servers = servers.map((s) => (s.id === next.id ? next : s));
				server = next;
				settingChanged = true;
			}
			const { authorize_url } = await connectMcpServer(undefined, server.id, { allow_write: allowWrite });
			// Only ever send the browser to a secure address.
			if (!isSecureAddress(authorize_url)) {
				confirm = null;
				actionError = 'The server offered a sign-in address that is not a plain https address, so it was not opened.';
				return;
			}
			if (server.oauth_callback === 'loopback') {
				// The provider sends the browser to an address that cannot load: the person opens the page
				// themselves (a link they tap, which a phone allows) and pastes that address back.
				confirm = null;
				openPending(server, authorize_url);
				return;
			}
			navigate(authorize_url);
		} catch (e) {
			confirm = null;
			if (needsManualClient(e)) {
				openManual(server);
			} else {
				actionError = connectErrorText(e);
				if (settingChanged) {
					// Not reverted: the person chose it. But it signed the server out, so say so.
					actionError = `The sign-in method was changed and ${server.name} is now signed out, but the sign-in could not be started. ${actionError} Press Connect again.`;
					await load();
				} else if (e instanceof ApiError && e.status === 404) await load();
			}
		} finally {
			busy = false;
		}
	}

	function openPending(server: McpServer, authorizeUrl: string | null) {
		manual = null;
		pasted = '';
		pasteError = null;
		notice = null;
		pending = { server, authorizeUrl };
	}

	async function finishPasteBack(event: SubmitEvent) {
		event.preventDefault();
		const p = pending;
		if (!p) return;
		pasteError = null;
		if (pasted.trim() === '') {
			pasteError = 'Paste the address your browser showed after you signed in.';
			return;
		}
		busy = true;
		try {
			await completeMcpOAuth(undefined, p.server.id, pasted.trim());
		} catch (e) {
			pasteError = completeErrorText(e);
			// A plain 422 (a mistyped address, or no state in it) does not burn the sign-in, so the
			// value stays to be corrected. Any other answer has used or lost the single-use code: not kept.
			if (!keepPastedAddress(e)) pasted = '';
			// A sign-in that is gone cannot be finished here: say so where the form was, and let Connect start another.
			if (e instanceof ApiError && (e.status === 404 || e.status === 410)) {
				actionError = pasteError;
				pending = null;
			}
			busy = false;
			return;
		}
		pasted = '';
		pending = null;
		busy = false;
		notice = `${p.server.name} connected.`;
		await load();
	}

	function openEdit(server: McpServer) {
		manual = null;
		pending = null;
		notice = null;
		editError = null;
		editing = server;
	}

	function closeEdit() {
		editing = null;
		editError = null;
	}

	async function saveEdit(patch: McpEditPatch) {
		const server = editing;
		if (!server) return;
		busy = true;
		try {
			const next = await patchMcpServer(undefined, server.id, patch);
			servers = servers.map((s) => (s.id === next.id ? next : s));
		} catch (e) {
			editError = describe(e, 'change');
			if (e instanceof ApiError && e.status === 404) await load();
			busy = false;
			return;
		}
		// Secret values have been sent; they are not kept.
		closeEdit();
		busy = false;
		notice = `${server.name} saved. Sessions started from now on use it.`;
	}

	function openManual(server: McpServer) {
		manual = server;
		clientID = '';
		clientSecret = '';
		clientError = null;
		clientTouched = false;
	}

	async function saveClient(event: SubmitEvent) {
		event.preventDefault();
		const server = manual;
		if (!server) return;
		clientTouched = true;
		clientError = null;
		if (clientID.trim() === '') return;
		busy = true;
		try {
			await setMcpClient(undefined, server.id, {
				client_id: clientID.trim(),
				...(clientSecret !== '' ? { client_secret: clientSecret } : {})
			});
		} catch (e) {
			clientError = describe(e, 'change');
			busy = false;
			return;
		}
		// The secret has been sent; it is not kept.
		clientSecret = '';
		manual = null;
		busy = false;
		await load();
		// The warning comes before every Connect, this one too.
		ask('connect', servers.find((s) => s.id === server.id) ?? server);
	}

	async function disconnect(server: McpServer) {
		busy = true;
		try {
			await disconnectMcpServer(undefined, server.id);
			confirm = null;
			notice = `${server.name} disconnected. Sessions started from now on cannot use it until it is connected again.`;
			await load();
		} catch (e) {
			confirm = null;
			actionError = describe(e, 'change');
			if (e instanceof ApiError && e.status === 404) await load();
		} finally {
			busy = false;
		}
	}

	async function remove(server: McpServer) {
		busy = true;
		try {
			await deleteMcpServer(undefined, server.id);
			confirm = null;
			if (manual?.id === server.id) manual = null;
			notice = `${server.name} deleted. A running session keeps the servers it started with.`;
			await load();
		} catch (e) {
			confirm = null;
			actionError = describe(e, 'delete');
			if (e instanceof ApiError && e.status === 404) await load();
		} finally {
			busy = false;
		}
	}

	async function toggle(server: McpServer, enabled: boolean) {
		busy = true;
		actionError = null;
		notice = null;
		try {
			const next = await patchMcpServer(undefined, server.id, { enabled });
			servers = servers.map((s) => (s.id === next.id ? next : s));
		} catch (e) {
			actionError = describe(e, 'change');
			await load();
		} finally {
			busy = false;
		}
	}

	// Brings a confirm into view and puts focus on its safe button.
	function reveal(node: HTMLElement) {
		node.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
		node.querySelector('button')?.focus();
	}

	// The ⋯ menu of a row (IMM-3631): the sign-in actions, Headers and Delete.
	function menuItems(s: McpServer): McpRowItem[] {
		const out: McpRowItem[] = [];
		if (s.auth_kind === 'oauth') {
			out.push({ id: 'connect', label: s.oauth_connected ? 'Reconnect' : 'Connect', glyph: settingsGlyphs.connect, run: () => ask('connect', s) });
			if (s.oauth_callback === 'loopback') out.push({ id: 'paste', label: 'Paste address', glyph: settingsGlyphs.paste, run: () => openPending(s, null) });
			if (s.oauth_connected) out.push({ id: 'disconnect', label: 'Disconnect', glyph: settingsGlyphs.disconnect, run: () => ask('disconnect', s) });
		}
		out.push({ id: 'edit', label: 'Edit', glyph: settingsGlyphs.edit, run: () => openEdit(s) });
		out.push({ id: 'delete', label: 'Delete', glyph: settingsGlyphs.remove, danger: true, run: () => ask('delete', s) });
		return out;
	}

	// Brings a form into view and puts focus on its first field (or its first button when it has none).
	function revealInput(node: HTMLElement) {
		node.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
		(node.querySelector('input') ?? node.querySelector('button'))?.focus();
	}
</script>

<section class="mcp" aria-labelledby="mcp-heading">
	<h2 id="mcp-heading">Connections</h2>
	{#if callbackNote}
		<p class={callbackNote.ok ? 'notice' : 'error'} role={callbackNote.ok ? 'status' : 'alert'}>
			<span aria-hidden="true">{callbackNote.ok ? '✓' : '✕'}</span>
			{callbackNote.text}
		</p>
	{/if}
	{#if actionError}
		<p class="error" role="alert">{actionError}</p>
	{/if}
	{#if notice}
		<p class="notice" role="status">{notice}</p>
	{/if}

	{#if loading}
		<p role="status">Loading MCP servers…</p>
	{:else if listError}
		<p class="error" role="alert">{listError}</p>
	{:else if servers.length === 0}
		<p class="empty">You have no personal MCP servers yet.</p>
	{:else}
		<ul class="list" aria-label="Your MCP servers">
			{#each servers as s (s.id)}
				<li class="row">
					<McpServerRow
						name={s.name}
						host={mcpAddress(s.url)}
						status={mcpStatusOf(s, toolsErrors[s.id], s.enabled, reauth[s.id])}
						toolCount={toolCounts[s.id]}
						enabled={s.enabled}
						dim={!s.enabled}
						{busy}
						items={menuItems(s)}
						onswitch={(on) => toggle(s, on)}
						onopen={() => openEdit(s)}
					/>
					{#if s.auth_kind === 'oauth' && !s.oauth_connected && isSharedClientChanged(s.status_detail)}
						<p class="row-note" role="status">
							<span>{s.status_detail}</span>
							<button type="button" class="button primary" disabled={busy} onclick={() => ask('connect', s)}>
								<span aria-hidden="true">{settingsGlyphs.connect}</span> Connect
							</button>
						</p>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}

	{#if confirm}
		<!-- A fixed dialog over the page, so it is on screen wherever the button that opened it sits (IMM-2803). -->
		{#if confirm.kind === 'connect'}
			<ConfirmDialog
				title="{confirm.server.oauth_connected ? 'Reconnect' : 'Connect'} {confirm.server.name}?"
				confirmLabel="Connect"
				busyLabel="Connecting…"
				danger={false}
				{busy}
				oncancel={() => (confirm = null)}
				onconfirm={() => confirm && connect(confirm.server)}
			>
				<p class="warning" role="note">
					Sessions you start will act as you on {mcpHost(confirm.server.url)}. Nobody else can use this connection.
				</p>
				<label class="check">
					<input type="checkbox" bind:checked={allowWrite} disabled={busy} />
					<span>Allow changes (write access)</span>
				</label>
				<p class="meta">Off, the agent can only read. On, it may also change things on {mcpHost(confirm.server.url)}.</p>
				<label class="check">
					<input type="checkbox" bind:checked={pasteBack} disabled={busy} />
					<span>Sign in by pasting the address back</span>
				</label>
				<p class="meta">
					For a provider that refuses Huddle’s own callback address. You sign in, your browser shows a page that cannot be reached,
					and you paste that page’s address here. Changing this signs the server out.
				</p>
				{#if pasteBack}
					<p>You will open the sign-in page, then paste an address back here.</p>
				{:else}
					<p>You will be sent to the server to sign in, then brought back here.</p>
				{/if}
			</ConfirmDialog>
		{:else if confirm.kind === 'disconnect'}
			<ConfirmDialog
				title="Disconnect {confirm.server.name}?"
				confirmLabel="Disconnect"
				busyLabel="Disconnecting…"
				{busy}
				oncancel={() => (confirm = null)}
				onconfirm={() => confirm && disconnect(confirm.server)}
			>
				<p>The sign-in is revoked and forgotten. Sessions started from now on cannot use this server until it is connected again.</p>
			</ConfirmDialog>
		{:else}
			<ConfirmDialog
				title="Delete {confirm.server.name}?"
				confirmLabel="Delete"
				busyLabel="Deleting…"
				{busy}
				oncancel={() => (confirm = null)}
				onconfirm={() => confirm && remove(confirm.server)}
			>
				<p>The server and its sign-in are removed. A running session keeps the servers it started with.</p>
			</ConfirmDialog>
		{/if}
	{/if}

	{#if pending}
		<form class="set" onsubmit={finishPasteBack} aria-label="Finish signing in to {pending.server.name}" use:reveal>
			<h3>Finish signing in to <code>{pending.server.name}</code></h3>
			{#if pending.authorizeUrl}
				<p>
					<a class="button primary" href={pending.authorizeUrl} target="_blank" rel="noopener noreferrer">Open the sign-in page</a>
				</p>
			{:else}
				<p class="meta">Start with Connect if you have not signed in yet.</p>
			{/if}
			<p>
				After you sign in, your browser shows a page that can’t be reached. Copy that page’s address and paste it here.
			</p>
			<div class="field">
				<label for="mcp-paste">Address of the page that could not be reached</label>
				<input
					id="mcp-paste"
					type="text"
					inputmode="url"
					bind:value={pasted}
					autocomplete="off"
					autocapitalize="off"
					spellcheck="false"
					placeholder="http://127.0.0.1:33418/callback?code=…"
					aria-invalid={pasteError ? 'true' : undefined}
					aria-describedby={pasteError ? 'mcp-paste-error' : undefined}
				/>
				{#if pasteError}<p class="field-error" id="mcp-paste-error" role="alert">{pasteError}</p>{/if}
			</div>
			<div class="form-actions">
				<button type="submit" class="button primary" disabled={busy}>{busy ? 'Finishing…' : 'Finish'}</button>
				<button type="button" class="button" onclick={() => ((pending = null), (pasted = ''))} disabled={busy}>Cancel</button>
			</div>
		</form>
	{/if}

	{#if editing}
		{#key editing.id}
			<div class="set" use:revealInput>
				<McpEditForm server={editing} {busy} error={editError} onsave={saveEdit} oncancel={closeEdit} ontest={(b) => testMcpServer(undefined, editing!.id, b)} />
			</div>
		{/key}
	{/if}

	{#if manual}
		<form class="set" onsubmit={saveClient} aria-label="OAuth client for {manual.name}">
			<h3>OAuth client for <code>{manual.name}</code></h3>
			<p class="meta">
				{mcpHost(manual.url)} does not register clients automatically. Create an OAuth client with it, with Huddle’s
				callback address as its redirect, and enter its id here. Saving a new client signs the server out: its old sign-in
				is dropped and you connect again.
			</p>
			<div class="field">
				<label for="mcp-client-id">Client id</label>
				<input
					id="mcp-client-id"
					type="text"
					bind:value={clientID}
					onblur={() => (clientTouched = true)}
					autocomplete="off"
					autocapitalize="off"
					spellcheck="false"
					aria-invalid={clientIDProblem ? 'true' : undefined}
					aria-describedby={clientIDProblem ? 'mcp-client-id-error' : undefined}
				/>
				{#if clientIDProblem}<p class="field-error" id="mcp-client-id-error">{clientIDProblem}</p>{/if}
			</div>
			<div class="field">
				<label for="mcp-client-secret">Client secret</label>
				<input
					id="mcp-client-secret"
					type="password"
					bind:value={clientSecret}
					autocomplete="off"
					aria-describedby="mcp-client-secret-note"
					placeholder={manual.client_secret_set ? 'set' : ''}
				/>
				<p class="field-note" id="mcp-client-secret-note">
					{manual.client_secret_set ? 'A secret is set. Leave this blank to keep it.' : 'Optional, for a client that has one.'}
					It is write-only: once saved it cannot be read back.
				</p>
			</div>
			{#if clientError}<p class="error" role="alert">{clientError}</p>{/if}
			<div class="form-actions">
				<button type="submit" class="button primary" disabled={busy}>{busy ? 'Saving…' : 'Save and connect'}</button>
				<button type="button" class="button" onclick={() => (manual = null)} disabled={busy}>Cancel</button>
			</div>
		</form>
	{/if}

	{#if catalogue.length > 0}
		<div class="set" role="group" aria-labelledby="mcp-catalogue-heading">
			<h3 id="mcp-catalogue-heading">Add from the catalogue</h3>
			<p class="meta">Set up by your administrator. Choose one, then sign in with your own account: there is no client id or secret to enter.</p>
			<ul class="catalogue">
				{#each catalogue as c (c.id)}
					<li>
						<button type="button" class="button" disabled={busy} title={c.url} onclick={() => addFromCatalogue(c)}>
							<span aria-hidden="true">{catalogueIcon(c.name, c.url)}</span> {c.name}
						</button>
					</li>
				{/each}
			</ul>
			{#if catalogue.some((c) => isGoogleUrl(c.url))}
				<p class="meta" role="note" data-testid="catalogue-google-note">{GOOGLE_TESTING_NOTE}</p>
			{/if}
		</div>
	{/if}

	<form
		class="set"
		onsubmit={add}
		aria-label="Add a personal MCP server"
		aria-describedby={formError ? 'mcp-form-error' : undefined}
		novalidate
	>
		<h3>{catalogue.length > 0 ? 'Add a custom server' : 'Add a server'}</h3>
		<div class="field">
			<label for="mcp-url">Server address</label>
			<input
				id="mcp-url"
				type="text"
				inputmode="url"
				bind:value={url}
				onblur={() => (touched.url = true)}
				autocomplete="off"
				autocapitalize="off"
				spellcheck="false"
				placeholder="https://"
				aria-invalid={urlProblem ? 'true' : undefined}
				aria-describedby={urlProblem ? 'mcp-url-note mcp-url-error' : 'mcp-url-note'}
			/>
			<p class="field-note" id="mcp-url-note">An http or https address.</p>
			{#if urlProblem}<p class="field-error" id="mcp-url-error">{urlProblem}</p>{/if}
		</div>
		<McpNameField id="mcp-name" bind:value={name} rule={mcpPersonalNameProblem} error={nameProblem} onblur={() => (touched.name = true)} maxlength={MCP_NAME_MAX + 10} />
		<McpOAuthSwitch checked={authKind === 'oauth'} disabled={busy} onchange={(on) => (authKind = on ? 'oauth' : 'none')} />
		<McpHeadersEditor bind:rows={headers} idPrefix="mcp-add-headers" disabled={busy} />
		<div class="field">
			<label for="mcp-transport">Transport</label>
			<select id="mcp-transport" bind:value={transport}>
				<option value="http">Streamable HTTP</option>
				<option value="sse">SSE</option>
			</select>
		</div>
		{#if formError}<p class="error" id="mcp-form-error" role="alert">{formError}</p>{/if}
		<div class="form-actions">
			<button type="submit" class="button primary" disabled={busy}>{busy ? 'Adding…' : 'Add server'}</button>
			<McpTestButton body={addTestBody} send={(b) => testMcpServer(undefined, undefined, b)} disabled={busy} />
		</div>
	</form>
</section>

<style>
	.mcp {
		display: grid;
		gap: var(--space-s, 0.5rem);
		margin-top: var(--space-l, 1.5rem);
		min-width: 0;
	}

	.empty {
		margin: 0;
		color: var(--ink-dim);
	}

	.error,
	.field-error {
		margin: 0;
		color: var(--tone-red);
	}

	.field-error {
		font-size: 0.85rem;
	}

	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
	}

	.warning {
		margin: 0;
		padding: var(--space-s, 0.5rem) var(--space-m, 1rem);
		border-left: 3px solid var(--tone-amber);
		background: var(--surface);
		font-weight: var(--font-semibold);
	}

	.list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--space-s, 0.5rem);
	}

	.row {
		display: flex;
		flex-direction: column;
		min-width: 0;
		padding: var(--row-pad-y) var(--row-pad-x);
		border: var(--edge-width) solid var(--border);
		box-shadow: var(--shadow-card);
		border-radius: var(--radius-xs);
	}

	.row-note {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-s, 0.5rem);
		align-items: center;
		margin: 0;
		color: var(--ink-dim);
	}

	.catalogue {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-s, 0.5rem);
	}

	.form-actions {
		display: flex;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		flex-wrap: wrap;
	}

	.meta,
	.field-note {
		margin: 0;
		color: var(--ink-dim);
		font-size: 0.85rem;
		overflow-wrap: anywhere;
	}

	.set {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}

	.set h3 {
		margin: 0;
	}

	.field {
		display: grid;
		gap: var(--space-xs, 0.25rem);
		min-width: 0;
		margin: 0;
		padding: 0;
		border: 0;
	}

	.field label {
		font-weight: var(--font-semibold);
		padding: 0;
	}

	.field input[type='text'],
	.field input[type='password'],
	.field select {
		font: inherit;
		min-height: 44px;
		color: var(--ink);
		max-width: 30rem;
		width: 100%;
		box-sizing: border-box;
	}

	.field input[aria-invalid='true'] {
		border-color: var(--tone-red);
	}

	.check {
		display: flex;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		min-height: 44px;
	}

	.check input {
		width: 1.25rem;
		height: 1.25rem;
		flex: none;
	}

	.mcp :global(.button) {
		min-height: var(--control-h);
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}



	/* Forced colours replace the tones and every border with system colours, so the
	   chips, rows and dialogs keep their outlines. The one thing a colour alone marked
	   is an invalid field, so it gets an outline the system draws too. */
	@media (forced-colors: active) {
		.field input[aria-invalid='true'] {
			outline: 2px solid Highlight;
		}
	}
</style>

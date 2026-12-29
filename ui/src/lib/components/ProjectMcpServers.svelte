<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import SettingsTable from '$lib/components/settings/SettingsTable.svelte';
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsField from '$lib/components/settings/SettingsField.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { settingsGlyphs } from '$lib/components/settings/settingsGlyphs';
	import DisclosureForm from '$lib/components/DisclosureForm.svelte';
	import { listProjectSecrets, listInheritedSecrets, problemText, ApiError } from '$lib/api';
	import {
		setMcpOverride,
		needsManualClient,
		connectErrorText,
		completeErrorText,
		type McpServer,
		getMcpTools
	} from '$lib/api/mcpServers';
	import { mcpRegistry, mcpConnectWarning, type McpScope } from '$lib/api/mcpRegistry';
	import ProjectHuddleMail from './ProjectHuddleMail.svelte';
	import ProjectMcpTools from './ProjectMcpTools.svelte';
	import McpServerRow, { type McpRowItem } from './McpServerRow.svelte';
	import { askToolsStatuses, mcpStatusOf, type McpToolsStatus } from '$lib/mcpStatus';
	import { isSecureAddress, keepPastedAddress } from '$lib/mcpSignIn';
	import { projectSectionHref } from '$lib/routing';
	import { mcpCallbackText, type McpCallback } from '$lib/mcpCallback';
	import { mcpAddress, mcpHost, mcpNameProblem, mcpUrlProblem, MCP_NAME_MAX } from '$lib/mcpRules';
	import McpNameField from '$lib/components/McpNameField.svelte';
	import McpOAuthSwitch from '$lib/components/McpOAuthSwitch.svelte';
	import McpHeadersEditor from '$lib/components/McpHeadersEditor.svelte';
	import McpEditForm, { type McpEditPatch } from '$lib/components/McpEditForm.svelte';
	import McpTestButton from '$lib/components/McpTestButton.svelte';
	import type { McpTestBody } from '$lib/api/mcpTest';
	import { headerInputsOf, headerRowsOf, mcpHeadersProblem, type McpHeaderRow } from '$lib/mcpHeaders';

	/**
	 * A project's remote MCP servers (IMM-2677, epic IMM-2672): which servers
	 * its sessions' agents may use, whether each is connected, and (for a
	 * Project Manager) adding one, signing it in and out, enabling and removing
	 * it. Self-contained, so the edit page's MCP servers tab mounts it as it is.
	 *
	 * Every member sees the list (ProjectMCPServers: Read). The controls show
	 * only with `canManage` (Create, Patch and Delete are one role set); the API
	 * still decides, so a 403 is shown like any refusal. Nothing here shows or
	 * keeps a token. A client secret is typed into a password field, sent once
	 * and cleared; the list only says whether one is set.
	 *
	 * A connection is shared: every member's sessions act as whoever connected
	 * it, so Connect asks first and says so.
	 *
	 * IMM-2745: the same list serves three registries, picked by `scope`: the
	 * project's (the default, from projectID), an organization's and the
	 * installation's. The project's list also shows the servers it inherits,
	 * each with its tier and, for a Project Manager, a switch that turns it off
	 * for this project only (the tier's own page edits it). At organization and
	 * install tier the connect warning widens to everyone the tier reaches.
	 *
	 * IMM-3630: an organization's list also shows the install's servers, read-only
	 * (the same inherited rows; header names only, never a value). An
	 * organization may not switch one off for its projects, so the row says it is
	 * always on. An organization server of the same name takes its place (the API
	 * lists one per name).
	 *
	 * IMM-3624: every tier takes custom request headers (McpHeadersEditor), on
	 * the add form and on a Headers form per server. A project server's secret
	 * header names a secret its sessions receive (the project's or the
	 * organization's); an organization or install server's holds a sealed,
	 * write-only value. The one-header "secret in a request header" sign-in is
	 * gone: each such server was migrated to a secret header.
	 */
	let {
		projectID = '',
		project = null,
		scope = undefined,
		canManage = false,
		canLinkSecrets = false,
		orgEmailHref = null,
		callback = null,
		onCallbackHandled,
		navigate = (url: string) => window.location.assign(url),
		heading = true,
	}: {
		projectID?: string;
		// The project's slug and organization, for the link to its Secrets page.
		project?: { slug: string; organization_slug?: string } | null;
		// Which registry to edit; omitted, the project's own and what it inherits.
		scope?: McpScope;
		canManage?: boolean;
		// Whether the Secrets page is open to the caller, so it can be linked.
		canLinkSecrets?: boolean;
		// The organization's Email tab, for a caller who may manage the organization (Huddle Mail's row links to it).
		orgEmailHref?: string | null;
		// What the OAuth callback sent the browser back with, if anything (src/lib/mcpCallback.ts).
		callback?: McpCallback | null;
		// Called once the callback's message is showing, so the page can take it out of the URL.
		onCallbackHandled?: () => void;
		// Where the browser goes to sign in; a test replaces it.
		navigate?: (url: string) => void;
		// The section's own "MCP servers" heading; off where the page's name is already shown (the menu).
		heading?: boolean;
		// The opening paragraph on inheritance and shared connections; off where the page already says it (the project's pages).
	} = $props();

	const sc: McpScope = $derived(scope ?? { tier: 'project', id: projectID });
	const tier = $derived(sc.tier);
	const reg = $derived(mcpRegistry(sc));
	const OWNER = { project: 'this project’s', organization: 'this organization’s', install: 'the installation’s' } as const;

	// Text plus a shape, never colour alone.
	// An inherited server is managed where it was registered: the organization's
// or the Admin's page, not this project's, so its row is read-only here
// (the project routes answer 404 for it, IMM-2742).
const TIER_LABEL: Record<string, string> = { organization: 'Org', install: 'Install' };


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
	let headers: McpHeaderRow[] = $state([]);
	let touched = $state({ name: false, url: false });
	let formError: string | null = $state(null);
	let secretNames: string[] = $state([]);
	let secretsLoaded = false;
	// The Edit form, open for one server (IMM-3635; it holds the headers, IMM-3624).
	let editing: McpServer | null = $state(null);
	let editError: string | null = $state(null);
	// A project server's secret header names a secret; the other tiers' hold a sealed value.
	const refs = $derived(tier === 'project');

	const nameProblem = $derived(touched.name ? mcpNameProblem(name) : null);
	const urlProblem = $derived(touched.url || url !== '' ? mcpUrlProblem(url.trim()) : null);
	const clientIDProblem = $derived(clientTouched && clientID.trim() === '' ? 'Enter the client id.' : null);

	/** The add form's values for the Test button (IMM-3636), or the problem that stops it. */
	function addTestBody(): McpTestBody | string {
		const u = url.trim();
		touched.url = true;
		const urlIssue = mcpUrlProblem(u);
		if (urlIssue) return urlIssue;
		const problem = mcpHeadersProblem(headers, authKind, false, refs);
		if (problem) return problem;
		return { url: u, transport, auth_kind: authKind, headers: headerInputsOf(headers, refs) };
	}

	function describe(e: unknown, what: string): string {
		if (e instanceof ApiError) {
			if (e.status === 403) return `You do not have permission to ${what} ${OWNER[tier]} MCP servers.`;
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
			servers = await reg.list();
		} catch (e) {
			servers = [];
			listError =
				e instanceof ApiError && e.status === 403
					? 'You do not have permission to see this project’s MCP servers.'
					: 'Could not load the MCP servers. Please try again.';
		} finally {
			loading = false;
		}
	}

	onMount(load);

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

	// The names a project server's secret header can send, for the picker: the
	// project's secrets and its organization's (IMM-3598). A caller who may not
	// list them just types the name.
	$effect(() => {
		if (!refs || secretsLoaded || !(addOpen || editing)) return;
		secretsLoaded = true;
		const names = (p: Promise<{ name: string }[]>) => p.then((s) => s.map((x) => x.name)).catch(() => [] as string[]);
		Promise.all([names(listProjectSecrets(undefined, projectID)), names(listInheritedSecrets(undefined, projectID))]).then(
			([own, org]) => (secretNames = [...new Set([...own, ...org])].sort())
		);
	});

	let addOpen = $state(false);

	function closeAdd() {
		addOpen = false;
		resetForm();
	}

	function resetForm() {
		name = '';
		url = '';
		authKind = 'oauth';
		transport = 'http';
		headers = [];
		touched = { name: false, url: false };
		formError = null;
	}

	async function add(event: SubmitEvent) {
		event.preventDefault();
		formError = null;
		actionError = null;
		notice = null;
		touched = { name: true, url: true };
		if (nameProblem || urlProblem) return;
		const headersProblem = mcpHeadersProblem(headers, authKind, false, refs);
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
			...(headers.length > 0 ? { headers: headerInputsOf(headers, refs) } : {})
		};
		busy = true;
		try {
			const made = await reg.create(input);
			closeAdd();
			notice = made.auth_kind === 'oauth' ? `${made.name} added. Connect it to sign in.` : `${made.name} added.`;
			await load();
		} catch (e) {
			formError = describe(e, 'change');
		} finally {
			busy = false;
		}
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
			const next = await reg.patch(server.id, patch);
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
				const next = await reg.patch(server.id, { oauth_callback: pasteBack ? 'loopback' : 'web' });
				servers = servers.map((s) => (s.id === next.id ? next : s));
				server = next;
				settingChanged = true;
			}
			const { authorize_url } = await reg.connect(server.id, { allow_write: allowWrite });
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
			await reg.complete(p.server.id, pasted.trim());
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
			await reg.setClient(server.id, {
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
			await reg.disconnect(server.id);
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
			await reg.remove(server.id);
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
			const next = await reg.patch(server.id, { enabled });
			servers = servers.map((s) => (s.id === next.id ? next : s));
		} catch (e) {
			actionError = describe(e, 'change');
			await load();
		} finally {
			busy = false;
		}
	}

	// An inherited server's switch: off stores this project's choice not to use it,
	// on clears the choice. The list is read again, since the answer is the effective flag.
	async function useInProject(server: McpServer, use: boolean) {
		busy = true;
		actionError = null;
		notice = null;
		try {
			const next = await setMcpOverride(undefined, projectID, server.id, use);
			servers = servers.map((s) => (s.id === next.id ? next : s));
		} catch (e) {
			actionError = describe(e, 'change');
			await load();
		} finally {
			busy = false;
		}
	}

	// What the tools dialogs found: a server whose tools could not be listed is unreachable, whatever the list said.
	let toolsErrors: Record<string, string> = $state({});
	// Each server's tool count from its last listing (IMM-3631). Only the project tier has a tools listing API; the
	// organization and install lists show no count.
	let toolCounts: Record<string, number> = $state({});
	const countsAsked = new Set<string>();
	// One listing per row, once, without blocking the page (listing dials the remote server).
	$effect(() => {
		if (tier !== 'project' || !projectID) return;
		for (const s of servers) {
			// A disabled server is not probed (listing dials it); it is listed once it is switched on.
			if (!isOn(s) || countsAsked.has(s.id)) continue;
			countsAsked.add(s.id);
			getMcpTools(undefined, projectID, s.id)
				.then((v) => {
					toolCounts = { ...toolCounts, [s.id]: (v.tools ?? []).length };
					if (v.tools_error) toolsErrors = { ...toolsErrors, [s.id]: v.tools_error };
				})
				.catch(() => {});
		}
	});
	// The organization and install lists load each server's tools on the server (IMM-3684): "N tools", "Unreachable" or
	// "Sign in again", never an unverified "Connected". The answer is cached briefly there, and asked again after an edit.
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
		if (tier === 'project') return;
		const r = reg;
		if (!r.toolsStatus) return;
		const ask = r.toolsStatus.bind(r);
		askToolsStatuses(servers, statusAsked, isOn, ask, applyToolsStatus);
	});
	// The Tools dialog, open for one server (IMM-3631).
	let toolsFor: McpServer | null = $state(null);

	function manageHref(s: McpServer): string | undefined {
		if (s.tier === 'install') return '/settings/mcp-servers';
		if (s.tier === 'organization' && project?.organization_slug) return `/orgs/${project.organization_slug}/mcp-servers`;
		return undefined;
	}

	// The ⋯ menu of a row (IMM-3631): an inherited server has Tools and a link to where it is managed; an own server
	// has the sign-in actions, Headers, Tools (project tier) and Delete.
	function menuItems(s: McpServer): McpRowItem[] {
		const inherited = s.tier !== tier;
		const out: McpRowItem[] = [];
		if (!inherited && canManage && s.tier === tier) {
			if (s.auth_kind === 'oauth') {
				out.push({ id: 'connect', label: s.oauth_connected ? 'Reconnect' : 'Connect', glyph: settingsGlyphs.connect, run: () => ask('connect', s) });
				if (s.oauth_callback === 'loopback') out.push({ id: 'paste', label: 'Paste address', glyph: settingsGlyphs.paste, run: () => openPending(s, null) });
				if (s.oauth_connected) out.push({ id: 'disconnect', label: 'Disconnect', glyph: settingsGlyphs.disconnect, run: () => ask('disconnect', s) });
			}
			out.push({ id: 'edit', label: 'Edit', glyph: settingsGlyphs.edit, run: () => openEdit(s) });
		}
		if (tier === 'project') out.push({ id: 'tools', label: 'Tools', glyph: settingsGlyphs.show, run: () => (toolsFor = s) });
		if (inherited) {
			const href = manageHref(s);
			if (href) out.push({ id: 'manage', label: 'Manage in Settings', glyph: settingsGlyphs.open, href });
		} else if (canManage && s.tier === tier) {
			out.push({ id: 'delete', label: 'Delete', glyph: settingsGlyphs.remove, danger: true, run: () => ask('delete', s) });
		}
		return out;
	}

	// Whether a server is on for new sessions of this project.
	const isOn = (s: McpServer) => s.effective_enabled ?? s.enabled;

	// Brings a confirm into view and puts focus on its safe button.
	function reveal(node: HTMLElement) {
		node.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
		node.querySelector('button')?.focus();
	}
</script>

<section class="mcp" aria-labelledby={heading ? 'mcp-heading' : undefined} aria-label={heading ? undefined : 'MCP servers'}>
	{#if heading}<h2 id="mcp-heading">MCP servers</h2>{/if}
	{#if callbackNote}
		<p class={callbackNote.ok ? 'notice' : 'error'} role={callbackNote.ok ? 'status' : 'alert'}>
			<span aria-hidden="true">{callbackNote.ok ? '✓' : '✕'}</span>
			{callbackNote.text}
		</p>
	{/if}
	{#if notice}
		<p class="notice" role="status">{notice}</p>
	{/if}

	{#if canManage}
		<DisclosureForm id="mcp-add" label="Add server..." glyph="add" open={addOpen} onopen={() => (addOpen = true)} onclose={closeAdd} disabled={busy}>
			{#snippet children(close)}
		<h3>Add a server</h3>
		<SettingsForm
			label="Add an MCP server"
			onsubmit={add}
			{busy}
			submitLabel="Add server"
			busyLabel="Adding…"
			submitGlyph="add"
			oncancel={close}
			error={formError}
			novalidate
		>
			{#snippet extra()}
				<McpTestButton body={addTestBody} send={(b) => reg.test(undefined, b)} disabled={busy} />
			{/snippet}
			<SettingsField id="mcp-url" label="Server address" help="An http or https address." error={urlProblem}>
				{#snippet children(describedby)}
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
						aria-describedby={describedby}
					/>
				{/snippet}
			</SettingsField>
			<McpNameField id="mcp-name" bind:value={name} rule={mcpNameProblem} error={nameProblem} onblur={() => (touched.name = true)} maxlength={MCP_NAME_MAX + 10} />
			<McpOAuthSwitch
				checked={authKind === 'oauth'}
				disabled={busy}
				onchange={(on) => (authKind = on ? 'oauth' : 'none')}
			/>
			<McpHeadersEditor bind:rows={headers} idPrefix="mcp-add-headers" disabled={busy} {refs} {secretNames} />
			{#if refs && headers.some((h) => h.secret)}
				<p class="meta">
					{#if canLinkSecrets && project}
						<a href={projectSectionHref(project, 'secrets')}>Open the Secrets page</a> to add a secret.
					{:else}
						A secret is added on the project’s Secrets page, or the organization’s.
					{/if}
				</p>
			{/if}
			<SettingsField id="mcp-transport" label="Transport">
				{#snippet children()}
					<select id="mcp-transport" bind:value={transport}>
						<option value="http">Streamable HTTP</option>
						<option value="sse">SSE</option>
					</select>
				{/snippet}
			</SettingsField>
		</SettingsForm>
			{/snippet}
		</DisclosureForm>
	{/if}

	{#if loading}
		<p role="status">Loading MCP servers…</p>
	{:else}
		<SettingsTable
			label="MCP servers"
			items={servers}
			key={(s) => s.id}
			empty="No MCP servers yet."
			error={listError}
			{actionError}
		>
			{#snippet row(s)}
				{@const inherited = s.tier !== tier}
				{@const own = canManage && s.tier === tier}
				<McpServerRow
					name={s.name}
					host={mcpAddress(s.url)}
					status={mcpStatusOf(s, toolsErrors[s.id], isOn(s), reauth[s.id])}
					tier={inherited ? (TIER_LABEL[s.tier] ?? s.tier) : ''}
					tierTitle={inherited && tier === 'organization' ? 'Always on for every project of the organization.' : undefined}
					enabled={inherited ? s.override_enabled !== false && s.enabled : s.enabled}
					switchLabel={inherited ? 'Use in this project' : 'Enabled'}
					showSwitch={inherited ? canManage && tier === 'project' : own}
					switchDisabled={inherited && !s.enabled}
					switchTitle="It is disabled at its own tier, so no project uses it."
					dim={!isOn(s)}
					{busy}
					toolCount={toolCounts[s.id]}
					items={menuItems(s)}
					onswitch={(on) => (inherited ? useInProject(s, on) : toggle(s, on))}
					onopen={own ? () => openEdit(s) : undefined}
				/>
			{/snippet}
		</SettingsTable>
	{/if}

	{#if tier === 'project'}<ProjectHuddleMail {projectID} {canManage} {orgEmailHref} />{/if}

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
					{mcpConnectWarning(tier, mcpHost(confirm.server.url))}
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

	{#if toolsFor}
		{@const t = toolsFor}
		<ProjectMcpTools
			{projectID}
			serverID={t.id}
			serverName={t.name}
			{canManage}
			onclose={() => (toolsFor = null)}
			onreach={(err, count) => {
				toolCounts = { ...toolCounts, [t.id]: count };
				const { [t.id]: _gone, ...rest } = toolsErrors;
				toolsErrors = err ? { ...rest, [t.id]: err } : rest;
			}}
		/>
	{/if}

	{#if editing}
		{#key editing.id}
			<div class="form-wrap" use:reveal>
				<McpEditForm server={editing} {refs} {secretNames} {busy} error={editError} onsave={saveEdit} oncancel={closeEdit} ontest={(b) => reg.test(editing!.id, b)} />
			</div>
		{/key}
	{/if}

	{#if pending}
		<div class="form-wrap" use:reveal>
			<h3>Finish signing in to <code>{pending.server.name}</code></h3>
			<SettingsForm
				label="Finish signing in to {pending.server.name}"
				onsubmit={finishPasteBack}
				{busy}
				submitLabel="Finish"
				busyLabel="Finishing…"
				oncancel={() => ((pending = null), (pasted = ''))}
			>
				{#if pending.authorizeUrl}
					<p>
						<a class="button primary" href={pending.authorizeUrl} target="_blank" rel="noopener noreferrer"><span class="glyph" aria-hidden="true">{settingsGlyphs.open}</span>Open the sign-in page</a>
					</p>
				{:else}
					<p class="meta">Start with Connect if you have not signed in yet.</p>
				{/if}
				<p>
					After you sign in, your browser shows a page that can’t be reached. Copy that page’s address and paste it here.
				</p>
				<SettingsField id="mcp-paste" label="Address of the page that could not be reached" error={pasteError}>
					{#snippet children(describedby)}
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
							aria-describedby={describedby}
						/>
					{/snippet}
				</SettingsField>
			</SettingsForm>
		</div>
	{/if}

	{#if manual}
		{@const m = manual}
		<div class="form-wrap">
			<h3>OAuth client for <code>{manual.name}</code></h3>
			<SettingsForm
				label="OAuth client for {manual.name}"
				onsubmit={saveClient}
				{busy}
				submitLabel="Save and connect"
				oncancel={() => (manual = null)}
				error={clientError}
			>
			<p class="meta">
					{mcpHost(manual.url)} does not register clients automatically. Create an OAuth client with it, with Huddle’s
					callback address as its redirect, and enter its id here. Saving a new client signs the server out: its old sign-in
					is dropped and you connect again.
				</p>
				<SettingsField id="mcp-client-id" label="Client id" error={clientIDProblem}>
					{#snippet children(describedby)}
						<input
							id="mcp-client-id"
							type="text"
							bind:value={clientID}
							onblur={() => (clientTouched = true)}
							autocomplete="off"
							autocapitalize="off"
							spellcheck="false"
							aria-invalid={clientIDProblem ? 'true' : undefined}
							aria-describedby={describedby}
						/>
					{/snippet}
				</SettingsField>
				<SettingsField
					id="mcp-client-secret"
					label="Client secret"
					help="{manual.client_secret_set ? 'A secret is set. Leave this blank to keep it.' : 'Optional, for a client that has one.'} It is write-only: once saved it cannot be read back."
				>
					{#snippet children(describedby)}
						<input
							id="mcp-client-secret"
							type="password"
							bind:value={clientSecret}
							autocomplete="off"
							aria-describedby={describedby}
							placeholder={m.client_secret_set ? 'set' : ''}
						/>
					{/snippet}
				</SettingsField>
			</SettingsForm>
		</div>
	{/if}

</section>

<style>
	.mcp {
		display: grid;
		gap: var(--space-s);
		margin-top: var(--space-l);
		min-width: 0;
	}

	.mcp h3 {
		margin: 0;
	}

	.form-wrap {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
		max-width: 30rem;
	}

	.error {
		margin: 0;
		color: var(--tone-red);
	}

	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
	}

	.warning {
		margin: 0;
		padding: var(--space-s) var(--space-m);
		border-left: 3px solid var(--tone-amber);
		background: var(--surface);
		font-weight: var(--font-semibold);
	}

	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
	}

	.mcp :global(input[type='text']),
	.mcp :global(input[type='password']),
	.mcp :global(select) {
		font: inherit;
		min-height: var(--control-h);
	}

	.check {
		display: flex;
		align-items: center;
		gap: var(--space-s);
		min-height: var(--control-h);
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

	.glyph {
		display: inline-block;
		min-width: 0.8em;
		text-align: center;
		line-height: 1;
	}


	/* Forced colours replace the tones and every border with system colours, so the chips and dialogs keep their
	   outlines. The one thing a colour alone marked is an invalid field, so it gets an outline the system draws too. */
	@media (forced-colors: active) {
		.mcp :global(input[aria-invalid='true']) {
			outline: 2px solid Highlight;
		}
	}
</style>

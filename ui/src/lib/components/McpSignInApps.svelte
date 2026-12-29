<script lang="ts">
	import { onMount, tick } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsField from '$lib/components/settings/SettingsField.svelte';
	import SettingsTable from '$lib/components/settings/SettingsTable.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { ApiError, problemText } from '$lib/api';
	import {
		listSharedClients,
		createSharedClient,
		patchSharedClient,
		deleteSharedClient,
		type SharedClient
	} from '$lib/api/mcpOAuthClients';
	import { mcpHost, mcpUrlProblem } from '$lib/mcpRules';
	import { GOOGLE_ISSUER, GOOGLE_TESTING_NOTE, isGoogleUrl, rotationEffects, signedOutText, suggestedIssuer } from '$lib/mcpCatalogue';

	/**
	 * The installation's shared sign-in apps for MCP servers (IMM-3678, server IMM-3671), on Settings, MCP Servers for
	 * the global Admin. One OAuth client is registered here for a server url (Google's, for the Gmail MCP server) and
	 * every user's own server at that url signs in through it with their own account, never seeing the client. The
	 * secret is write-only: it is typed into a password field, sent once and cleared, and the list only says it is set.
	 * The API is the gate (403 for anyone but the global Admin) and the authority on every rule.
	 */

	let apps: SharedClient[] = $state([]);
	let loading = $state(true);
	let listError: string | null = $state(null);
	let actionError: string | null = $state(null);
	let notice: string | null = $state(null);
	let busy = $state(false);

	// The open form: a new app ('new') or an existing one being edited, none when closed.
	let formOpen = $state(false);
	let current: SharedClient | null = $state(null);
	let name = $state('');
	let url = $state('');
	let issuer = $state('');
	let issuerTouched = $state(false);
	let clientID = $state('');
	let secret = $state('');
	// Editing an app that has a secret: the field is hidden behind Replace until asked for.
	let replacing = $state(false);
	let scope = $state('');
	let formError: string | null = $state(null);
	let touched = $state({ name: false, url: false, clientID: false });

	// A save that signs users out waits for this question; a delete always asks.
	let confirmSave = $state(false);
	let confirmDelete: SharedClient | null = $state(null);
	let dialogError: string | null = $state(null);
	let formEl: HTMLElement | undefined = $state();
	let addButton: HTMLElement | undefined = $state();

	const isNew = $derived(formOpen && current === null);
	const nameProblem = $derived(touched.name && name.trim() === '' ? 'Enter a name.' : null);
	const urlProblem = $derived(touched.url || url !== '' ? mcpUrlProblem(url.trim()) : null);
	const clientIDProblem = $derived(touched.clientID && clientID.trim() === '' ? 'Enter the client id.' : null);
	const rotation = $derived(current ? rotationEffects(current, { url, issuer, clientID, secret, scope }) : null);
	const showGoogle = $derived(isGoogleUrl(url) || issuer.trim() === GOOGLE_ISSUER);

	function describe(e: unknown, what: string): string {
		if (e instanceof ApiError) {
			if (e.status === 403) return `You cannot ${what} sign-in apps. Only the global Admin can.`;
			if (e.status === 404) return 'That sign-in app is already gone.';
			if (e.status === 409) return 'Another sign-in app already has this name or server address.';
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
			apps = await listSharedClients();
		} catch (e) {
			apps = [];
			listError = e instanceof ApiError && e.status === 403 ? 'Only the global Admin can see sign-in apps.' : 'Could not load the sign-in apps. Please try again.';
		} finally {
			loading = false;
		}
	}

	onMount(load);

	function closeForm() {
		formOpen = false;
		current = null;
		secret = '';
		replacing = false;
		formError = null;
		confirmSave = false;
		dialogError = null;
		void tick().then(() => addButton?.focus());
	}

	async function open(target: SharedClient | 'new') {
		notice = null;
		actionError = null;
		formError = null;
		secret = '';
		touched = { name: false, url: false, clientID: false };
		if (target === 'new') {
			name = url = issuer = clientID = scope = '';
			issuerTouched = false;
			replacing = true;
		} else {
			name = target.name;
			url = target.server_url;
			issuer = target.issuer;
			issuerTouched = true;
			clientID = target.client_id;
			scope = target.scope;
			replacing = false;
		}
		current = target === 'new' ? null : target;
		formOpen = true;
		await tick();
		formEl?.scrollIntoView?.({ block: 'nearest' });
		formEl?.querySelector('input')?.focus();
	}

	function onUrlInput() {
		// Google has no dynamic registration and one authorization server: prefill it until the Admin sets their own.
		if (!issuerTouched && (issuer === '' || issuer === GOOGLE_ISSUER)) issuer = suggestedIssuer(url);
	}

	function problemsLeft(): boolean {
		touched = { name: true, url: true, clientID: true };
		return name.trim() === '' || mcpUrlProblem(url.trim()) !== null || clientID.trim() === '';
	}

	async function submit(event: SubmitEvent) {
		event.preventDefault();
		formError = null;
		if (problemsLeft()) return;
		if (current && rotation && rotation.signsOut.length > 0) {
			dialogError = null;
			confirmSave = true;
			return;
		}
		await save();
	}

	async function save() {
		busy = true;
		try {
			if (current === null) {
				const made = await createSharedClient(undefined, {
					name: name.trim(),
					server_url: url.trim(),
					...(issuer.trim() !== '' ? { issuer: issuer.trim() } : {}),
					client_id: clientID.trim(),
					...(secret !== '' ? { client_secret: secret } : {}),
					...(scope.trim() !== '' ? { scope: scope.trim() } : {})
				});
				notice = `${made.name} added. Users can now add it from the catalogue and connect.`;
			} else {
				const out = await patchSharedClient(undefined, current.id, {
					name: name.trim(),
					server_url: url.trim(),
					issuer: issuer.trim(),
					client_id: clientID.trim(),
					scope: scope.trim(),
					// Blank keeps the stored secret; only a typed one is sent.
					...(replacing && secret !== '' ? { client_secret: secret } : {})
				});
				notice = `${out.client.name} saved. ${signedOutText(out.signed_out)}`;
			}
		} catch (e) {
			const text = describe(e, 'change');
			if (confirmSave) dialogError = text;
			else formError = text;
			if (e instanceof ApiError && e.status === 404) {
				confirmSave = false;
				closeForm();
				await load();
			}
			busy = false;
			return;
		}
		// The secret has been sent; it is not kept.
		secret = '';
		busy = false;
		closeForm();
		await load();
	}

	async function remove(app: SharedClient) {
		busy = true;
		try {
			const n = await deleteSharedClient(undefined, app.id);
			confirmDelete = null;
			notice = `${app.name} removed. ${signedOutText(n)}`;
			await load();
		} catch (e) {
			dialogError = describe(e, 'remove');
			if (e instanceof ApiError && e.status === 404) {
				confirmDelete = null;
				await load();
			}
		} finally {
			busy = false;
		}
	}
</script>

<section class="apps" aria-labelledby="signin-apps-heading">
	<h3 id="signin-apps-heading">Sign-in apps</h3>
	<p class="meta">
		Register an OAuth client once for an MCP server address, such as Google’s for the Gmail server. A user’s own server at that address then signs in through it with their own account and never sees the client id or secret. The apps are also the catalogue users add servers from.
	</p>
	{#if notice}<p class="notice" role="status">{notice}</p>{/if}
	{#if actionError}<p class="error" role="alert">{actionError}</p>{/if}

	{#if !formOpen}
		<div class="toolbar">
			<SettingsAction bind:el={addButton} glyph="add" label="Add sign-in app" disabled={busy || loading || !!listError} onclick={() => open('new')} />
		</div>
	{/if}

	{#if loading}
		<p role="status">Loading sign-in apps…</p>
	{:else}
		<SettingsTable
			label="Sign-in apps"
			items={apps}
			key={(a) => a.id}
			error={listError}
			empty="No sign-in apps yet. Add one so users can connect a server such as Gmail without their own client."
		>
			{#snippet row(a)}
				<span class="name">{a.name}</span>
				<span class="mono">{mcpHost(a.server_url)}</span>
				<span class="meta">
					client <code>{a.client_id}</code> ·
					{#if a.client_secret_set}<span class="badge" title="A secret is stored. It is never shown.">secret set</span>{:else}no secret{/if}
				</span>
			{/snippet}
			{#snippet actions(a)}
				<SettingsAction glyph="edit" label="Edit" ariaLabel="Edit {a.name}" disabled={busy} onclick={() => open(a)} />
				<SettingsAction glyph="remove" label="Remove" ariaLabel="Remove {a.name}" variant="danger" disabled={busy} onclick={() => ((dialogError = null), (confirmDelete = a))} />
			{/snippet}
		</SettingsTable>
	{/if}

	{#if formOpen}
		<div bind:this={formEl}>
			<SettingsForm
				label={isNew ? 'Add a sign-in app' : `Edit ${current?.name}`}
				onsubmit={submit}
				{busy}
				submitLabel={isNew ? 'Add app' : 'Save'}
				submitGlyph={isNew ? 'add' : 'save'}
				busyLabel={isNew ? 'Adding…' : 'Saving…'}
				oncancel={closeForm}
				error={formError}
				novalidate
			>
				<SettingsField id="signin-app-name" label="Name" help="What users see in the catalogue, for example Gmail." error={nameProblem}>
					{#snippet children(describedby)}
						<input id="signin-app-name" type="text" bind:value={name} onblur={() => (touched.name = true)} maxlength="64" autocomplete="off" aria-describedby={describedby} aria-invalid={nameProblem ? 'true' : undefined} />
					{/snippet}
				</SettingsField>
				<SettingsField
					id="signin-app-url"
					label="Server address"
					help="The MCP server this app serves, for example https://gmailmcp.googleapis.com/mcp/v1self. A user’s own server at this address signs in through the app. Changing it signs every connected user out."
					error={urlProblem}
				>
					{#snippet children(describedby)}
						<input id="signin-app-url" type="text" inputmode="url" bind:value={url} oninput={onUrlInput} onblur={() => (touched.url = true)} placeholder="https://" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={describedby} aria-invalid={urlProblem ? 'true' : undefined} />
					{/snippet}
				</SettingsField>
				<SettingsField
					id="signin-app-issuer"
					label="Issuer"
					help="Optional. Pins the authorization server the app is registered with (for Google, {GOOGLE_ISSUER}), so the secret is never sent to another one. Changing it signs every connected user out."
				>
					{#snippet children(describedby)}
						<input id="signin-app-issuer" type="text" bind:value={issuer} oninput={() => (issuerTouched = true)} placeholder="https://" autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={describedby} />
					{/snippet}
				</SettingsField>
				<SettingsField id="signin-app-client-id" label="Client id" help="From the provider’s console. Changing it signs every connected user out." error={clientIDProblem}>
					{#snippet children(describedby)}
						<input id="signin-app-client-id" type="text" bind:value={clientID} onblur={() => (touched.clientID = true)} autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={describedby} aria-invalid={clientIDProblem ? 'true' : undefined} />
					{/snippet}
				</SettingsField>
				<SettingsField
					id="signin-app-secret"
					label="Client secret"
					help={replacing
						? isNew
							? 'Write-only: sealed when saved and never shown again. Leave blank for a public client.'
							: 'Write-only: the new secret replaces the stored one. Users stay connected.'
						: 'Write-only: the stored secret is never shown. A blank field keeps it.'}
				>
					{#snippet children(describedby)}
						{#if replacing}
							<input id="signin-app-secret" type="password" bind:value={secret} autocomplete="new-password" autocapitalize="off" spellcheck="false" aria-describedby={describedby} />
						{:else}
							<div class="secret-set">
								<span class="badge" id="signin-app-secret">{current?.client_secret_set ? 'set' : 'not set'}</span>
								<SettingsAction glyph="replace" label="Replace" ariaLabel="Replace the client secret" disabled={busy} onclick={() => (replacing = true)} />
							</div>
						{/if}
					{/snippet}
				</SettingsField>
				<SettingsField id="signin-app-scope" label="Scope" help="Optional, space separated. Asked for when the user names none; empty uses the server’s offered scopes. Changing it keeps users connected.">
					{#snippet children(describedby)}
						<input id="signin-app-scope" type="text" bind:value={scope} autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={describedby} />
					{/snippet}
				</SettingsField>
				{#if showGoogle}
					<p class="note" role="note" data-testid="google-testing-note">{GOOGLE_TESTING_NOTE}</p>
				{/if}
				{#if rotation}
					<p class="rotation" role="status" data-testid="rotation-effects">
						{#if rotation.signsOut.length > 0}
							<strong>Saving signs out every user connected through this app</strong> ({rotation.signsOut.join(', ')} changed). They see a notice and connect again.
						{:else if rotation.keeps.length > 0}
							Saving keeps every user connected ({rotation.keeps.join(' and ')} changed; the client id is the same, so refresh tokens stay valid).
						{:else}
							No change that affects users yet. A new client id, server address or issuer signs every connected user out; a new secret or scope does not.
						{/if}
					</p>
				{/if}
			</SettingsForm>
		</div>
	{/if}

	{#if confirmSave && rotation}
		<ConfirmDialog
			title="Sign every connected user out?"
			confirmLabel="Save and sign out"
			busyLabel="Saving…"
			confirmGlyph="✓"
			{busy}
			oncancel={() => ((confirmSave = false), (dialogError = null))}
			onconfirm={save}
		>
			<p>Changing the {rotation.signsOut.join(', ')} signs out every user connected through {current?.name}: their tokens were issued to the old client. Their servers show a notice and they connect again. Tokens are dropped, not revoked at the provider.</p>
			{#if dialogError}<p class="error" role="alert">{dialogError}</p>{/if}
		</ConfirmDialog>
	{/if}

	{#if confirmDelete}
		<ConfirmDialog
			title="Remove {confirmDelete.name}?"
			confirmLabel="Remove"
			busyLabel="Removing…"
			confirmGlyph="−"
			{busy}
			oncancel={() => ((confirmDelete = null), (dialogError = null))}
			onconfirm={() => confirmDelete && remove(confirmDelete)}
		>
			<p>This removes the app from the catalogue and signs out every user connected through it. Their servers stay but need a sign-in again, and cannot connect until an app for the address exists.</p>
			{#if dialogError}<p class="error" role="alert">{dialogError}</p>{/if}
		</ConfirmDialog>
	{/if}
</section>

<style>
	.apps {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
		max-width: 52rem;
	}

	h3 {
		margin: var(--space-s) 0 0;
		font-size: 1rem;
	}

	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
	}

	.error {
		margin: 0;
		color: var(--tone-red);
	}

	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
	}

	.note,
	.rotation {
		margin: 0;
		padding: var(--space-s, 0.5rem) var(--space-m, 1rem);
		border-left: 3px solid var(--tone-amber);
		background: var(--surface);
	}

	.toolbar {
		display: flex;
		gap: var(--space-s);
	}

	.badge {
		padding: 0 0.4em;
		border: var(--edge-width) solid var(--border);
		border-radius: var(--radius-xs);
		font-size: var(--text-s);
	}

	.secret-set {
		display: flex;
		gap: var(--space-s);
		align-items: center;
		flex-wrap: wrap;
	}
</style>

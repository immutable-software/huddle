<script lang="ts">
	import { userDirectory } from '$lib/userDirectory.svelte';
	import { settingsChrome } from '$lib/settingsExit.svelte';
	import { onMount } from 'svelte';
	import SettingsTable from '$lib/components/settings/SettingsTable.svelte';
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsField from '$lib/components/settings/SettingsField.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import {
		listProjectSecrets,
		setProjectSecret,
		deleteProjectSecret,
		listProjectSecretAudit,
		listOrganizationSecrets,
		setOrganizationSecret,
		deleteOrganizationSecret,
		listInheritedSecrets,
		problemText,
		ApiError,
		type ProjectSecret,
		type ProjectAuditEvent,
		type InheritedSecret
	} from '$lib/api';

	/**
	 * A project's secrets (IMM-2461, ADR 0002): environment variables every
	 * session launched in the project receives. Self-contained, so the
	 * edit page's Secrets tab (IMM-2459) mounts it as it is.
	 *
	 * Values are write-only. One is typed into a password field, sent once,
	 * and cleared from this component's state as soon as the server has it;
	 * nothing here shows, keeps or logs one, and the list and the audit show
	 * names only. With `organizationID` it is the organization's own Secrets page
	 * (IMM-3574): the same list and form over the organization's routes, for an
	 * Organization Admin, with no audit list. With `projectID` it also lists the
	 * organization's secret names read-only, from a route of the project's own
	 * (project members do not hold OrganizationSecrets: Read). The API is the authority on who may do what (Secrets: Create,
	 * Patch, Delete), so a 403 is shown like any refusal.
	 */
	// heading: the section's own "Secrets" heading; off where the page's name is already shown (the project's menu).
	let {
		projectID = '',
		organizationID = '',
		heading = true,
		orgSecretsHref = null
	}: {
		projectID?: string;
		// Set for the organization's page: the component then acts on the organization's secrets.
		organizationID?: string;
		heading?: boolean;
		// The organization's Secrets page, offered to a caller who may manage it (project mode).
		orgSecretsHref?: string | null;
	} = $props();
	const orgMode = $derived(organizationID !== '');
	const owner = $derived(orgMode ? 'the organization’s' : 'this project’s');

	// The same rule the API checks (secretNamePattern in server/projectsecrets.go).
	const NAME_PATTERN = '[A-Z_][A-Z0-9_]{0,63}';
	const MAX_VALUE = 8192;

	let secrets: ProjectSecret[] = $state([]);
	let events: ProjectAuditEvent[] = $state([]);
	let inherited: InheritedSecret[] = $state([]);
	let inheritedError: string | null = $state(null);
	let loading = $state(true);
	let listError: string | null = $state(null);
	// A refusal of the form, of a row's Delete, and the checks on each field.
	let formError: string | null = $state(null);
	let actionError: string | null = $state(null);
	let nameError: string | null = $state(null);
	let valueError: string | null = $state(null);
	let notice: string | null = $state(null);
	let busy = $state(false);

	let name = $state('');
	let value = $state('');
	// Set when the form replaces an existing secret's value.
	let replacing: string | null = $state(null);
	let confirmReplace = $state(false);
	let toDelete: ProjectSecret | null = $state(null);
	// The value is masked unless the owner presses Show. Off again after every save.
	let revealed = $state(false);
	const chars = $derived([...value].length);
	const lines = $derived(value === '' ? 0 : value.split(/\r\n|\r|\n/).length);
	const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

	const exists = (n: string) => secrets.some((s) => s.name === n);

	function describe(e: unknown, what: string): string {
		if (e instanceof ApiError) {
			if (e.status === 403) return `You do not have permission to ${what} ${owner} secrets.`;
			if (e.status === 404) return 'That secret is already gone.';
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
			if (orgMode) {
				secrets = await listOrganizationSecrets(undefined, organizationID);
				events = [];
			} else {
				const [s, a] = await Promise.all([listProjectSecrets(undefined, projectID), listProjectSecretAudit(undefined, projectID)]);
				secrets = s;
				events = a;
				// The inherited names are secondary: failing to read them does not hide the project's own.
				try {
					inherited = await listInheritedSecrets(undefined, projectID);
					inheritedError = null;
				} catch {
					inherited = [];
					inheritedError = 'Could not load the organization’s secrets.';
				}
			}
		} catch (e) {
			secrets = [];
			events = [];
			listError =
				e instanceof ApiError && e.status === 403
					? `You do not have permission to see ${owner} secrets.`
					: 'Could not load the secrets. Please try again.';
		} finally {
			loading = false;
		}
	}

	onMount(load);

	function startReplace(s: ProjectSecret) {
		replacing = s.name;
		name = s.name;
		value = '';
		formError = null;
		nameError = null;
		valueError = null;
		actionError = null;
		notice = null;
	}

	function resetForm() {
		revealed = false;
		replacing = null;
		confirmReplace = false;
		name = '';
		value = '';
		formError = null;
		nameError = null;
		valueError = null;
	}

	function submit() {
		formError = null;
		nameError = null;
		valueError = null;
		actionError = null;
		notice = null;
		const n = name.trim();
		if (!new RegExp(`^${NAME_PATTERN}$`).test(n)) {
			nameError = 'A name is upper-case letters, digits and underscores, not starting with a digit.';
			return;
		}
		if (value === '') {
			valueError = 'Enter a value.';
			return;
		}
		if (new TextEncoder().encode(value).length > MAX_VALUE) {
			valueError = `The value is longer than ${MAX_VALUE} bytes.`;
			return;
		}
		name = n;
		// Replacing a value destroys the old one, so it asks first.
		if (exists(n)) {
			confirmReplace = true;
			return;
		}
		void send();
	}

	async function send() {
		const n = name;
		busy = true;
		try {
			const { created } = orgMode
				? await setOrganizationSecret(undefined, organizationID, n, value)
				: await setProjectSecret(undefined, projectID, n, value);
			resetForm();
			settingsChrome.restartNote = 'Secrets changed. Restart a running session to use them.';
			notice = `${n} ${created ? 'saved' : 'replaced'}. Sessions started from now on get it; running ones keep what they started with.`;
			await load();
		} catch (e) {
			confirmReplace = false;
			formError = describe(e, 'change');
		} finally {
			busy = false;
		}
	}

	async function confirmDelete() {
		const target = toDelete;
		if (!target) return;
		busy = true;
		actionError = null;
		notice = null;
		try {
			if (orgMode) await deleteOrganizationSecret(undefined, organizationID, target.name);
			else await deleteProjectSecret(undefined, projectID, target.name);
			toDelete = null;
			if (replacing === target.name) resetForm();
			notice = `${target.name} deleted. Running sessions keep the value they started with.`;
			await load();
		} catch (e) {
			actionError = describe(e, 'delete');
			toDelete = null;
			if (e instanceof ApiError && e.status === 404) await load();
		} finally {
			busy = false;
		}
	}

	function when(s: string): string {
		return new Date(s).toLocaleString(undefined, { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
	}

	// An inherited name the project also has: the project's own wins.
	const overridden = (n: string) => secrets.some((s) => s.name === n);

	const verbs: Record<string, string> = { set: 'set', replace: 'replaced', delete: 'deleted' };
</script>

<section class="secrets" aria-labelledby={heading ? 'secrets-heading' : undefined} aria-label={heading ? undefined : 'Secrets'}>
	{#if heading}<h2 id="secrets-heading">Secrets</h2>{/if}
	{#if orgMode}
		<p class="lede">
			Each secret is an environment variable every session started in any project of this organization receives, such as a
			shared API key. A project’s own secret of the same name wins in that project. Values are write-only: once saved they
			cannot be read back, only replaced or deleted. A running session keeps what it started with: restart it to pick up a change.
		</p>
		<p class="disclosure" role="note">
			<strong>A secret given to the organization is disclosed to everyone in every project of it and to their model providers.</strong>
			The agent can print it, write it to the project’s files or send it anywhere it can reach. Huddle hides the exact value
			in transcripts and logs, but not an encoded copy. Only add keys every member of every project may hold.
		</p>
	{:else}
		<p class="lede">
			Each secret is an environment variable every session started in this project receives, such as a service’s
			URL or API key. Values are write-only: once saved they cannot be read back, only replaced or deleted.
		</p>
		<p class="disclosure" role="note">
			<strong>A secret given to this project’s agent is disclosed to everyone in the project and to its model provider.</strong>
			The agent can print it, write it to the project’s files or send it anywhere it can reach. Huddle hides the exact value
			in transcripts and logs, but not an encoded copy. Only add keys the project’s members may hold.
		</p>
	{/if}

	{#if notice}
		<p class="notice" role="status">{notice}</p>
	{/if}

	{#if loading}
		<p role="status">Loading secrets…</p>
	{:else}
		<SettingsTable
			label="Secrets"
			items={secrets}
			key={(s) => s.name}
			error={listError}
			{actionError}
			empty="No secrets yet."
		>
			{#snippet row(s)}
				<code class="name">{s.name}</code>
				<span class="meta">Set {when(s.updated_at)}</span>
			{/snippet}
			{#snippet actions(s)}
				<SettingsAction glyph="edit" label="Replace" onclick={() => startReplace(s)} disabled={busy} />
				<SettingsAction glyph="remove" label="Delete" variant="danger" onclick={() => (toDelete = s)} disabled={busy} />
			{/snippet}
		</SettingsTable>
	{/if}

	{#if !orgMode && !loading && (inherited.length > 0 || inheritedError)}
		<h3 class="audit-heading">From the organization</h3>
		<p class="meta">
			Every session in this project also gets these, set by the organization. A secret of the same name here replaces
			them. A running session needs a restart to pick up a change.
			{#if orgSecretsHref}<a href={orgSecretsHref}>Manage the organization’s secrets</a>{/if}
		</p>
		<SettingsTable label="From the organization" items={inherited} key={(s) => s.name} error={inheritedError} empty="">
			{#snippet row(s)}
				<code class="name">{s.name}</code>
				{#if overridden(s.name)}<span class="meta">Overridden by this project</span>{/if}
			{/snippet}
		</SettingsTable>
	{/if}

	{#if toDelete}
		<ConfirmDialog
			title="Delete {toDelete.name}?"
			confirmLabel="Delete"
			busyLabel="Deleting…"
			{busy}
			oncancel={() => (toDelete = null)}
			onconfirm={confirmDelete}
		>
			<p>Sessions started from now on do not get it. Running ones keep the value they started with.</p>
		</ConfirmDialog>
	{/if}

	{#if confirmReplace}
		<ConfirmDialog
			title="Replace the value of {name}?"
			confirmLabel="Replace"
			busyLabel="Replacing…"
			{busy}
			oncancel={() => (confirmReplace = false)}
			onconfirm={send}
		>
			<p>The old value is gone for good. Sessions started from now on get the new one.</p>
		</ConfirmDialog>
	{/if}

	<SettingsForm
		label={replacing ? `Replace ${replacing}` : 'Add a secret'}
		onsubmit={submit}
		{busy}
		busyLabel="Saving…"
		submitLabel={replacing ? 'Replace value' : 'Add secret'}
		submitGlyph={replacing ? 'save' : 'add'}
		oncancel={replacing ? resetForm : undefined}
		error={formError}
	>
		<SettingsField
			id="secret-name"
			label="Secret name"
			help="Upper-case letters, digits and underscores, such as TV_API_KEY. Names starting HUDDLE_, ANTHROPIC_, CLAUDE_ or LD_ are reserved, as are names that change how the harness runs, such as HOME, PATH, NODE_OPTIONS, the proxy and TLS settings and BASH_ENV."
			error={nameError}
		>
			{#snippet children(described)}
				<input
					id="secret-name"
					type="text"
					bind:value={name}
					required
					maxlength="64"
					pattern={NAME_PATTERN}
					readonly={replacing !== null}
					aria-describedby={described}
					autocomplete="off"
					autocapitalize="characters"
					spellcheck="false"
				/>
			{/snippet}
		</SettingsField>
		<SettingsField
			id="secret-value"
			label="Secret value"
			help="Up to 8192 bytes. Line breaks are kept, so a multi-line value such as a PEM key can be pasted whole. A value shorter than 8 characters is not hidden in transcripts."
			error={valueError}
		>
			{#snippet children(described)}
				<!--
					A textarea, not an input: an <input> drops line breaks on paste, which
					would save a PEM key as one line. It is masked with CSS, not type=password
					(which a textarea cannot take), so the value is never shown in clear in
					browsers that support -webkit-text-security (Chromium, Safari).
				-->
				<textarea
					id="secret-value"
					class="secret-value"
					class:revealed
					bind:value
					required
					rows="4"
					autocomplete="off"
					autocapitalize="off"
					spellcheck="false"
					wrap="off"
					data-1p-ignore
					data-lpignore="true"
					aria-describedby={['secret-value-count', described].filter(Boolean).join(' ')}
				></textarea>
				<div class="value-tools">
					<SettingsAction glyph="show" label="Show" pressed={revealed} onclick={() => (revealed = !revealed)} />
					<p class="field-note" id="secret-value-count" aria-live="polite">{plural(chars, 'character')}, {plural(lines, 'line')}</p>
				</div>
			{/snippet}
		</SettingsField>
	</SettingsForm>

	{#if !loading && !listError && events.length > 0}
		<h3 class="audit-heading">Recent changes</h3>
		<SettingsTable label="Recent changes" items={events} key={(e) => e.id} empty="">
			{#snippet row(e)}
				<span class="meta"><code>{e.subject}</code> {verbs[e.action] ?? e.action} by {userDirectory.person(e.actor)}, {when(e.at)}</span>
			{/snippet}
		</SettingsTable>
	{/if}
</section>

<style>
	.secrets {
		display: grid;
		gap: var(--space-s, 0.5rem);
		margin-top: var(--space-l, 1.5rem);
		min-width: 0;
	}

	.lede {
		margin: 0;
		color: var(--ink-dim);
	}

	.disclosure {
		margin: 0;
		padding: var(--space-s, 0.5rem) var(--space-m, 1rem);
		border-left: 3px solid var(--tone-amber);
		background: var(--surface);
	}

	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
	}

	.name {
		overflow-wrap: anywhere;
	}

	.meta,
	.field-note {
		margin: 0;
		color: var(--ink-dim);
		font-size: 0.85rem;
		overflow-wrap: anywhere;
	}

	input[readonly] {
		color: var(--ink-dim);
	}

	.secret-value {
		font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
		resize: vertical;
		min-height: 6rem;
	}

	/* Masked in every browser unless Show is pressed. Chromium and Safari mask with
	   text-security; a browser without it (Firefox) draws the text transparent, so
	   the caret and selection still show and the paste is visible as a count. */
	.secret-value:not(.revealed) {
		-webkit-text-security: disc;
	}

	@supports not (-webkit-text-security: disc) {
		.secret-value:not(.revealed) {
			color: transparent;
			caret-color: var(--ink);
		}
	}

	.value-tools {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-s, 0.5rem);
	}

	.value-tools .field-note {
		margin: 0;
	}

	.audit-heading {
		margin: var(--space-s, 0.5rem) 0 0;
		font-size: 1rem;
	}
</style>

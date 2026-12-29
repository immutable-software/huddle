<script lang="ts">
	import { onMount } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import SettingsTable from './settings/SettingsTable.svelte';
	import SettingsField from './settings/SettingsField.svelte';
	import SettingsAction from './settings/SettingsAction.svelte';
	import SchemaForm from '$lib/components/SchemaForm.svelte';
	import VolumesSettings from '$lib/components/VolumesSettings.svelte';
	import {
		GITHUB_MANIFEST_MESSAGES,
		integrationErrorText,
		listInstallIntegrations,
		postForm,
		removeInstallIntegration,
		setInstallIntegration,
		startGitHubManifest,
		testInstallIntegration,
		type InstallIntegration,
		type SetInstallIntegrationInput,
		optionLoader
	} from '$lib/api/integrations';
	import { fieldsOf } from '$lib/integrationSchema';

	/**
	 * The install tier of an integration's config (IMM-3040, epic IMM-2989): the global Admin sets each kind's
	 * deployment-wide values here instead of in the environment and the cluster's secrets. A save takes effect at
	 * once, with no restart. The stored value wins (IMM-3150): the deployment's environment only seeds the first
	 * value, and the page says when the deployment also supplies a different one that is ignored. Secrets are write-only: the screen never receives one, only which have a stored value, and an
	 * empty secret input keeps the stored value.
	 *
	 * For GitHub, "Create GitHub App" posts a manifest built from this deployment's own address to GitHub, which
	 * asks for one confirmation and sends the browser back; the server then stores the App's id, keys and secrets.
	 * Nothing is typed or copied by hand.
	 */
	let loading = $state(true);

	/** The transcript sink's shipping line (IMM-3674): last success, lag, queued and dropped on the answering replica. */
	function shipping(t: NonNullable<InstallIntegration['transcript']>): string {
		const when = t.last_success ? new Date(t.last_success).toLocaleString() : 'never';
		const lag = t.lag_seconds >= 1 ? `${Math.round(t.lag_seconds)}s` : '0s';
		return `Shipping: last success ${when}, lag ${lag}, queued ${t.queued}, sent ${t.sent}, dropped ${t.dropped}`;
	}
	// The storage class list for a form's x-options pickers: the admin route here; a text input when it fails.
	const loadOptions = $derived(optionLoader({}));
	let loadError: string | null = $state(null);
	let kinds = $state<InstallIntegration[]>([]);
	let editing = $state<string | null>(null);
	let busy = $state(false);
	let actionError: string | null = $state(null);
	let notice: string | null = $state(null);
	let confirmRemove = $state<string | null>(null);
	/** The last Test outcome by kind: one line, never a credential. */
	let tested = $state<Record<string, { ok: boolean; message: string }>>({});
	/** Set while the Admin is asked to confirm replacing the stored GitHub App. */
	let confirmReplace = $state<InstallIntegration | null>(null);
	/** The GitHub organization that should own a new App; empty for the Admin's own account. */
	let appOwner = $state('');

	const labelOf = (kind: string) => kinds.find((k) => k.kind === kind)?.name ?? kind;

	async function load() {
		loading = true;
		loadError = null;
		try {
			kinds = await listInstallIntegrations();
		} catch (e) {
			loadError = integrationErrorText(e, 'see');
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		// The manifest callback sends the browser back with ?github=<code>.
		const url = new URL(window.location.href);
		const code = url.searchParams.get('github');
		if (code) {
			const m = GITHUB_MANIFEST_MESSAGES[code] ?? { ok: false, text: 'GitHub could not be set up. Start again from here.' };
			if (m.ok) notice = m.text;
			else actionError = m.text;
			url.searchParams.delete('github');
			window.history.replaceState(window.history.state, '', url.pathname + url.search + url.hash);
		}
		load();
	});

	function replace(next: InstallIntegration) {
		kinds = kinds.map((k) => (k.kind === next.kind ? next : k));
	}

	async function save(kind: InstallIntegration, form: SetInstallIntegrationInput) {
		busy = true;
		actionError = notice = null;
		try {
			replace(await setInstallIntegration(undefined, kind.kind, form));
			notice = `${kind.name} saved. It is in use now.`;
			editing = null;
		} catch (err) {
			actionError = integrationErrorText(err);
		} finally {
			busy = false;
		}
	}

	async function remove(kind: string) {
		busy = true;
		actionError = notice = null;
		try {
			replace(await removeInstallIntegration(undefined, kind));
			notice = `${labelOf(kind)} removed.`;
			if (editing === kind) editing = null;
		} catch (err) {
			actionError = integrationErrorText(err, 'remove');
		} finally {
			confirmRemove = null;
			busy = false;
		}
	}

	/** Sends one test line to the kind's destination and shows what came back. */
	async function runTest(kind: string) {
		busy = true;
		actionError = notice = null;
		try {
			const r = await testInstallIntegration(undefined, kind);
			tested = { ...tested, [kind]: { ok: r.ok, message: r.message } };
		} catch (err) {
			tested = { ...tested, [kind]: { ok: false, message: integrationErrorText(err, 'test') } };
		} finally {
			busy = false;
		}
	}

	/** Asks the server for the manifest form, then posts it to GitHub as the page navigation GitHub's flow needs. */
	async function createGitHubApp(replace = false) {
		busy = true;
		actionError = notice = null;
		confirmReplace = null;
		try {
			const body: { organization?: string; replace?: boolean } = appOwner.trim() ? { organization: appOwner.trim() } : {};
			if (replace) body.replace = true;
			const form = await startGitHubManifest(undefined, body);
			postForm(document, form.url, form.fields);
		} catch (err) {
			actionError = integrationErrorText(err, 'create the GitHub App for');
			busy = false;
		}
	}

	/** "slug (id N)" of the App a stored GitHub config names. */
	const appName = (k: InstallIntegration) => `${shown(k.config?.app_slug ?? '')} (id ${shown(k.config?.app_id ?? '')})`;

	const STATE_LABEL: Record<string, string> = {
		not_configured: 'Not configured',
		configured: 'Configured',
		invalid: 'Invalid'
	};

	/** One plain line for the Volumes card in place of the raw key list. */
	function volumesSummary(k: InstallIntegration): string {
		const c = (k.config ?? {}) as Record<string, unknown>;
		const b = (c.builtin ?? {}) as Record<string, { class?: string }>;
		const classes = Array.isArray(c.classes) ? c.classes.length : 0;
		const builtin = b.repos?.class || b.sessions?.class ? `Built-in volumes use ${[b.repos?.class, b.sessions?.class].filter(Boolean).filter((x, i, a) => a.indexOf(x) === i).join(' and ')}.` : 'Built-in volumes use the platform defaults.';
		const projects = c.enabled === true ? (classes > 0 ? `Projects may add volumes from ${classes} class${classes === 1 ? '' : 'es'}.` : 'Projects may add volumes, but no class is allowed yet.') : 'Projects cannot add their own volumes.';
		return `${builtin} ${projects}`;
	}

	const isSet = (k: InstallIntegration, name: string) => !!k.secrets_set?.includes(name);
	const shown = (v: unknown) => (typeof v === 'object' ? JSON.stringify(v) : String(v));
</script>

<section class="integrations" aria-labelledby="install-integrations-heading">
	<h2 id="install-integrations-heading">Integrations</h2>
	<p class="lede">
		The deployment-wide settings each integration needs, such as the GitHub App's keys. Set them here and they apply at
		once. Keys and secrets are write-only: once saved they are never shown again, and leaving one empty keeps the stored
		one. The deployment's environment only supplies the first value; after that what is stored here is used.
	</p>

	{#if notice}<p class="notice" role="status">{notice}</p>{/if}

	{#if loading}
		<p role="status">Loading integrations…</p>
	{:else}
		<SettingsTable
			label="Integrations"
			items={kinds}
			key={(k) => k.kind}
			error={loadError}
			{actionError}
			empty="No integration on this server needs install-level settings."
		>
			{#snippet row(kind)}
				<div class="kind-body" data-kind={kind.kind}>
					<div class="row-head">
						<strong class="name">{kind.name}</strong>
						<span class="chip" class:chip-off={kind.status.state === 'not_configured'} class:chip-bad={kind.status.state === 'invalid'} data-testid="state-{kind.kind}">
							{STATE_LABEL[kind.status.state] ?? kind.status.state}
						</span>
					</div>
					{#if kind.description}<p class="description">{kind.description}</p>{/if}
					{#if kind.status.state === 'invalid'}
						<p class="error" role="alert" data-testid="reason-{kind.kind}">
							{kind.status.source === 'seed' ? "The settings the deployment supplied were refused" : 'The stored settings were refused'}: {kind.status.reason ||
								'they do not match what this integration needs.'}
						</p>
					{/if}
					{#if kind.status.source === 'seed' && kind.status.state !== 'not_configured'}
						<p class="meta" data-testid="seed-{kind.kind}">Set from the deployment's environment at first start. Edit it here to change it.</p>
					{/if}
					{#if kind.status.env_ignored}
						<p class="meta" data-testid="env-ignored-{kind.kind}">
							The deployment also supplies a value for this and it is not used. Removing the stored settings returns to the deployment's.
						</p>
					{/if}
					{#if kind.kind === 'volumes'}
						<p class="meta" data-testid="volumes-summary">{volumesSummary(kind)}</p>
					{:else}
						<ul class="meta fields" aria-label="{kind.name} settings">
							{#each fieldsOf(kind.schema) as f (f.name)}
								<li>
									{f.label}:
									{#if f.secret}
										{#if isSet(kind, f.name)}<span class="set-mark">Set</span>{:else}<span class="unset-mark">Not set</span>{/if}
									{:else if kind.config?.[f.name] !== undefined && kind.config?.[f.name] !== null && kind.config?.[f.name] !== ''}
										<code>{shown(kind.config[f.name])}</code>
									{:else}
										<span class="unset-mark">Not set</span>
									{/if}
								</li>
							{/each}
						</ul>
					{/if}
					{#if tested[kind.kind]}
						<p class={tested[kind.kind].ok ? 'notice' : 'error'} role="status" data-testid="test-{kind.kind}">{tested[kind.kind].message}</p>
					{/if}
					{#if kind.transcript}
						<p class="meta" role="status" data-testid="shipping-{kind.kind}">{shipping(kind.transcript)}</p>
						{#if kind.transcript.last_error}
							<p class="error" data-testid="shipping-error-{kind.kind}">Last push failed: {kind.transcript.last_error}</p>
						{/if}
					{/if}
					{#if kind.docs_url}<p class="meta"><a href={kind.docs_url} rel="noreferrer noopener" target="_blank">Documentation</a></p>{/if}

					{#if kind.can_create_app}
						<div class="create-app">
							<SettingsField
								id="gh-app-owner"
								label="GitHub organization that should own the App (optional)"
								help="Opens GitHub with the App already filled in from this deployment's address. Confirm there and you are brought back with everything stored.{kind.status.state === 'configured' ? ' This replaces the current App.' : ''}"
							>
								{#snippet children(describedby)}
									<input id="gh-app-owner" type="text" autocomplete="off" maxlength="39" placeholder="Your own account" aria-describedby={describedby} bind:value={appOwner} />
								{/snippet}
							</SettingsField>
							<div><SettingsAction variant="primary" glyph="add" label="Create GitHub App" disabled={busy} onclick={() => (kind.status.state === 'configured' ? (confirmReplace = kind) : createGitHubApp())} /></div>
						</div>
					{/if}
					{#if editing === kind.kind && kind.kind === 'volumes'}
						<VolumesSettings
							config={kind.config ?? {}}
							idPrefix="install-volumes"
							{busy}
							onsave={(form) => save(kind, form)}
							optionLoader={loadOptions}
							serverError={actionError}
							oncancel={() => (editing = null)}
						/>
					{:else if editing === kind.kind}
						<SchemaForm
							schema={kind.schema}
							config={kind.config ?? {}}
							secretsSet={kind.secrets_set ?? []}
							idPrefix="install-{kind.kind}"
							label="Edit {kind.name}"
							{busy}
							onsave={(form) => save(kind, form)}
							optionLoader={loadOptions}
							serverError={actionError}
							oncancel={() => (editing = null)}
						/>
					{/if}
				</div>
			{/snippet}
			{#snippet actions(kind)}
				<SettingsAction
					glyph="edit"
					label={kind.status.state === 'not_configured' ? 'Set up' : 'Edit'}
					ariaLabel="{kind.status.state === 'not_configured' ? 'Set up' : 'Edit'} {kind.name}"
					disabled={busy}
					onclick={() => ((editing = kind.kind), (actionError = notice = null))}
				/>
				{#if kind.can_test && kind.status.state === 'configured'}
					<SettingsAction glyph="send" label="Test" ariaLabel="Test {kind.name}" disabled={busy} onclick={() => runTest(kind.kind)} />
				{/if}
				{#if kind.status.state !== 'not_configured' && kind.updated_at}
					<SettingsAction
						variant="danger"
						glyph="remove"
						label="Remove"
						ariaLabel="Remove {kind.name}"
						disabled={busy}
						onclick={() => ((confirmRemove = kind.kind), (actionError = notice = null))}
					/>
				{/if}
			{/snippet}
		</SettingsTable>
	{/if}

	{#if confirmReplace}
		{@const kind = confirmReplace}
		<ConfirmDialog
			title="Replace the GitHub App?"
			confirmLabel="Create a new App"
			busyLabel="Opening GitHub…"
			{busy}
			oncancel={() => (confirmReplace = null)}
			onconfirm={() => createGitHubApp(true)}
		>
			<p>
				GitHub is already set up with the App <strong>{appName(kind)}</strong>. Creating a new App replaces it here, and every
				organization's installation of the old App stops working until it installs the new one.
			</p>
		</ConfirmDialog>
	{/if}

	{#if confirmRemove}
		{@const kind = confirmRemove}
		<ConfirmDialog
			title="Remove {labelOf(kind)}'s settings?"
			confirmLabel="Remove"
			busyLabel="Removing…"
			{busy}
			oncancel={() => (confirmRemove = null)}
			onconfirm={() => remove(kind)}
		>
			<p>The stored settings and keys are deleted and take effect at once: organizations that use {labelOf(kind)} stop working with it until it is set up again. If the deployment supplies a value for it, that value is used again.</p>
		</ConfirmDialog>
	{/if}
</section>

<style>
	.integrations {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}

	.lede {
		margin: 0;
		color: var(--ink-dim);
	}

	.error {
		margin: 0;
		color: var(--red);
	}

	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
	}

	.kind-body {
		display: grid;
		gap: var(--space-xs);
		flex-basis: 100%;
		min-width: 0;
	}

	.fields {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: 0;
	}

	.row-head {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: var(--space-s);
		min-width: 0;
	}

	.name,
	.description {
		overflow-wrap: anywhere;
		margin: 0;
	}

	.chip {
		display: inline-flex;
		align-items: center;
		padding: 0.1rem 0.5rem;
		border: 1px solid currentColor;
		border-radius: 999px;
		font-size: var(--text-s);
		white-space: nowrap;
	}

	.chip-off,
	.unset-mark {
		color: var(--ink-dim);
	}

	.chip-bad {
		color: var(--tone-red);
	}

	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
		flex-basis: auto;
	}

	.create-app {
		display: grid;
		gap: var(--space-xs);
		max-width: 30rem;
		min-width: 0;
	}
</style>

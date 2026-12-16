<script lang="ts">
	import { onMount, tick } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import LinearAppSetup from '$lib/components/LinearAppSetup.svelte';
	import LinearIntegration from '$lib/components/LinearIntegration.svelte';
	import LinearProjectLinks from '$lib/components/LinearProjectLinks.svelte';
	import SchemaForm from '$lib/components/SchemaForm.svelte';
	import SettingsTable from '$lib/components/settings/SettingsTable.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { fieldsOf, keepConfig, levelSchema } from '$lib/integrationSchema';
	import { ApiError, problemText } from '$lib/api';
	import {
		integrationErrorText,
		listIntegrationKinds,
		listOrgIntegrations,
		listGitHubInstallations,
		removeGitHubInstallation,
		removeOrgIntegration,
		setOrgIntegration,
		startGitHubInstall,
		startGitHubLink,
		listGitHubLinkCandidates,
		chooseGitHubLink,
		startLinearInstall,
		LINEAR_INSTALL_MESSAGES,
		githubManageUrl,
		GITHUB_INSTALL_MESSAGES,
		type IntegrationKind,
		type GitHubLinkCandidate,
		type OrgGitHubInstallation,
		type OrgIntegration,
		type SetIntegrationInput,
		optionLoader
	} from '$lib/api/integrations';

	/**
	 * An organization's integrations (IMM-2999, epic IMM-2989, ADR 0004): the
	 * kinds this server can install, each with the org-level JSON Schema an admin
	 * fills in (IMM-3025; a kind that does not list the org level has no fields and
	 * is only turned on or off), and the ones installed. For whoever holds OrganizationIntegrations (an Organization
	 * Admin or Owner); the page gates it, and a refusal from the API is shown as
	 * it comes.
	 *
	 * Secrets are write-only: the screen never receives one, only which secret
	 * fields have a stored value, and a secret input is always empty, saved or
	 * not. An empty secret input keeps the stored value. A field the server sets
	 * (a GitHub installation, a Slack team) is shown read-only: it is bound
	 * through the provider's own callback, never typed here.
	 *
	 * Until a concrete integration is compiled in, the list of kinds is empty and
	 * the screen says so.
	 */
	let { orgID, orgName, isAdmin = false }: { orgID: string; orgName: string; isAdmin?: boolean } = $props();

	let loading = $state(true);
	// The storage class list for a form's x-options pickers: the organization's own route here; a text input when it fails.
	const loadOptions = $derived(optionLoader({ orgID }));
	let loadError: string | null = $state(null);
	let kinds = $state<IntegrationKind[]>([]);
	let installed = $state<OrgIntegration[]>([]);
	/** The GitHub installations the organization holds (IMM-3418); GitHub is connected while there is at least one. */
	let installations = $state<OrgGitHubInstallation[]>([]);
	let installationsError: string | null = $state(null);
	let confirmInstallation = $state<OrgGitHubInstallation | null>(null);
	/** After ?github=choose: the installations the caller's own GitHub account can use, to pick the one to link (IMM-3422). */
	let linkCandidates = $state<GitHubLinkCandidate[] | null>(null);
	let linkChoice = $state<number | null>(null);
	let linkLegend = $state<HTMLLegendElement | null>(null);
	const LINK_EXPIRED = "The list of installations to choose from has expired or was already used. Press 'Link an existing installation' to start again.";

	/** The kind being added or edited; one at a time. */
	let editing = $state<string | null>(null);
	let enabled = $state(true);

	let busy = $state(false);
	let actionError: string | null = $state(null);
	let notice: string | null = $state(null);
	let confirmRemove = $state<string | null>(null);

	const byKind = $derived(new Map(installed.map((i) => [i.kind, i])));
	const known = $derived(new Set(kinds.map((k) => k.kind)));
	// Installed once and no longer compiled in: it can only be removed.
	const orphans = $derived(installed.filter((i) => !known.has(i.kind)));
	const editingKind = $derived(kinds.find((k) => k.kind === editing) ?? null);

	async function load() {
		loading = true;
		loadError = null;
		try {
			installationsError = null;
			[kinds, installed, installations] = await Promise.all([
				listIntegrationKinds(undefined, orgID),
				listOrgIntegrations(undefined, orgID),
				// A failed installation list is shown on the GitHub row only; the other integrations still load.
				listGitHubInstallations(undefined, orgID).catch((e) => {
					installationsError = integrationErrorText(e, 'see');
					return [] as OrgGitHubInstallation[];
				})
			]);
		} catch (e) {
			loadError = integrationErrorText(e, 'see');
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		// The GitHub Setup URL sends the browser back with ?github=<code>.
		const url = new URL(window.location.href);
		const code = url.searchParams.get('github');
		if (code) {
			const m = GITHUB_INSTALL_MESSAGES[code] ?? { ok: false, text: 'GitHub could not be connected. Start again from here.' };
			if (m.ok) notice = m.text;
			else actionError = m.text;
			if (code === 'choose') void loadLinkCandidates();
			url.searchParams.delete('github');
			window.history.replaceState(window.history.state, '', url.pathname + url.search + url.hash);
		}
		const lcode = url.searchParams.get('linear');
		if (lcode) {
			const m = LINEAR_INSTALL_MESSAGES[lcode] ?? { ok: false, text: 'Linear could not be connected. Start again from here.' };
			if (m.ok) notice = m.text;
			else actionError = m.text;
			url.searchParams.delete('linear');
			window.history.replaceState(window.history.state, '', url.pathname + url.search + url.hash);
		}
		load();
	});

	/** Sends the browser to Linear's authorize page; Linear brings it back to the server's callback. */
	async function connectLinear() {
		busy = true;
		actionError = notice = null;
		try {
			window.location.assign(await startLinearInstall(undefined, orgID));
		} catch (err) {
			actionError = integrationErrorText(err, 'install');
			busy = false;
		}
	}

	/** Sends the browser to the Huddle GitHub App's install page; GitHub brings it back to the server's Setup URL. */
	async function installOnGitHub() {
		busy = true;
		actionError = notice = null;
		try {
			window.location.assign(await startGitHubInstall(undefined, orgID));
		} catch (err) {
			actionError = integrationErrorText(err, 'install');
			busy = false;
		}
	}

	/** Sends the browser to GitHub's authorize page; the server's Setup URL lists the person's installations and comes back with ?github=<code>. */
	async function linkExistingInstallation() {
		busy = true;
		actionError = notice = null;
		try {
			window.location.assign(await startGitHubLink(undefined, orgID));
		} catch (err) {
			actionError = integrationErrorText(err, 'link');
			busy = false;
		}
	}

	/** The candidates the Setup URL stored for this person (10 minutes); none means they expired or were already used. */
	async function loadLinkCandidates() {
		try {
			const cs = await listGitHubLinkCandidates(undefined, orgID);
			if (cs.length === 0) {
				notice = null;
				actionError = LINK_EXPIRED;
				return;
			}
			linkCandidates = cs;
			linkChoice = null;
			// Take the keyboard and screen reader to the choice the page is now asking for.
			await tick();
			linkLegend?.focus();
		} catch (err) {
			notice = null;
			actionError = integrationErrorText(err, 'link');
		}
	}

	/** Binds the chosen candidate, then reloads so the installation list shows it. */
	async function chooseLink(e: Event) {
		e.preventDefault();
		if (busy) return;
		const chosen = linkCandidates?.find((c) => c.installation_id === linkChoice);
		if (!chosen) return;
		busy = true;
		actionError = notice = null;
		try {
			const bound = await chooseGitHubLink(undefined, orgID, chosen.installation_id);
			linkCandidates = null;
			linkChoice = null;
			await load();
			notice = `The GitHub installation on ${bound?.account_login ?? chosen.account_login} is linked to ${orgName}.`;
		} catch (err) {
			if (err instanceof ApiError && err.status === 403) {
				// The server claims nothing for an id that is not a stored candidate: the list expired or was already used, so it is gone.
				linkCandidates = null;
				linkChoice = null;
				actionError = problemText(err.problem) || LINK_EXPIRED;
			} else {
				// 409 and 502 put the candidates back on the server, so the list stays to choose again.
				actionError = integrationErrorText(err, 'link');
			}
		} finally {
			busy = false;
		}
	}

	const accountTypeText = (t: string | undefined) => (t === 'Organization' ? 'Organization' : t === 'User' ? 'Personal account' : 'GitHub account');

	/** The github.com page that uninstalls the App from one installation's account. */
	const manageUrl = (i: OrgGitHubInstallation) => githubManageUrl(i.installation_id, i.account_login, i.account_type || undefined);

	/** Unbinds one installation from this organization; a 409 (project links still use it) is shown as the server words it. */
	async function removeInstallation(i: OrgGitHubInstallation) {
		busy = true;
		actionError = notice = null;
		try {
			await removeGitHubInstallation(undefined, orgID, i.id);
			installations = installations.filter((x) => x.id !== i.id);
			notice = `The GitHub installation on ${i.account_login} was removed from ${orgName}.`;
		} catch (err) {
			if (err instanceof ApiError && err.status === 404) {
				// Already gone (GitHub's uninstall webhook, another tab): drop the row rather than keep a dead one.
				installations = installations.filter((x) => x.id !== i.id);
				notice = `The GitHub installation on ${i.account_login} is no longer bound to ${orgName}.`;
			} else {
				actionError = integrationErrorText(err, 'remove');
			}
		} finally {
			confirmInstallation = null;
			busy = false;
		}
	}

	function open(kind: IntegrationKind) {
		editing = kind.kind;
		enabled = byKind.get(kind.kind)?.enabled ?? true;
		actionError = notice = null;
	}

	function close() {
		editing = null;
	}

	const isSet = (cur: OrgIntegration | undefined, name: string) => !!cur?.secrets_set?.includes(name);

	function replace(next: OrgIntegration) {
		installed = [...installed.filter((i) => i.kind !== next.kind), next].sort((a, b) => a.kind.localeCompare(b.kind));
	}

	async function save(kind: IntegrationKind, form: SetIntegrationInput) {
		busy = true;
		actionError = notice = null;
		try {
			replace(await setOrgIntegration(undefined, orgID, kind.kind, { ...form, enabled }));
			notice = `${kind.name} saved.`;
			close();
		} catch (err) {
			actionError = integrationErrorText(err);
		} finally {
			busy = false;
		}
	}

	async function toggle(kind: IntegrationKind, cur: OrgIntegration, on: boolean) {
		busy = true;
		actionError = notice = null;
		try {
			// Everything the row holds public goes back as it is; no secret is sent, so every stored one is kept.
			replace(await setOrgIntegration(undefined, orgID, kind.kind, { enabled: on, config: keepConfig(orgFields(kind), cur.config) }));
		} catch (err) {
			actionError = integrationErrorText(err);
		} finally {
			busy = false;
		}
	}

	async function remove(kind: string, label: string) {
		busy = true;
		actionError = notice = null;
		try {
			await removeOrgIntegration(undefined, orgID, kind);
			installed = installed.filter((i) => i.kind !== kind);
			// Removing GitHub removes every installation the organization held.
			if (kind === 'github') installations = [];
			if (editing === kind) close();
			notice = `${label} removed.`;
			confirmRemove = null;
		} catch (err) {
			actionError = integrationErrorText(err, 'remove');
			confirmRemove = null;
		} finally {
			busy = false;
		}
	}

	const orgSchema = (k: IntegrationKind) => levelSchema(k.levels, 'org') ?? {};
	const orgFields = (k: IntegrationKind) => fieldsOf(orgSchema(k));
	/** An App-install kind (GitHub) is bound only by the provider's own callback, so it is "installed on the provider" once a server-set field has a value. */
	const needsOperator = (k: IntegrationKind) => !!k.global && !k.global.valid;
	/** GitHub's connection is unknown while its installation list failed to load: say so instead of "Not connected". */
	const statusUnknown = (k: IntegrationKind) => k.kind === 'github' && installationsError !== null;
	const notBound = (k: IntegrationKind, cur: OrgIntegration | undefined) =>
		// GitHub is connected while the organization holds at least one installation (IMM-3418), whatever its row's config says.
		k.kind === 'github' ? installations.length === 0 :
		// An app installed on the provider (GitHub) or one OAuth grant for the organization (Linear, `org_oauth`):
		// both are connected on the provider's own site, so both show the Connect button until a server-set field is filled.
		(k.auth_model === 'app_install' || k.auth_model === 'org_oauth') &&
		!orgFields(k).some((f) => f.serverSet && cur?.config?.[f.name] !== undefined && cur?.config?.[f.name] !== null && cur?.config?.[f.name] !== '');
	const labelOf = (kind: string) => kinds.find((k) => k.kind === kind)?.name ?? kind;
	/** One row per kind this server offers, then one per installed integration the server no longer includes. */
	const entries = $derived([
		...kinds.map((k) => ({ id: k.kind, kind: k, orphan: null })),
		...orphans.map((o) => ({ id: `orphan:${o.kind}`, kind: null, orphan: o }))
	]);
</script>

<section class="integrations" aria-labelledby="integrations-heading">
	<h2 id="integrations-heading">Integrations</h2>
	<p class="lede">
		The services {orgName}'s agents and projects can connect to. An integration is installed once for the organization; each
		project then links the repositories or channels it uses. Keys and tokens are write-only: once saved they are never shown
		again, and leaving one empty keeps the stored one.
	</p>

	{#if notice}<p class="notice" role="status">{notice}</p>{/if}

	{#snippet githubAdd()}
		<div class="github-add">
			<SettingsAction variant="primary" glyph="add" label="Install on GitHub" disabled={busy} onclick={installOnGitHub} />
			<SettingsAction glyph="connect" label="Link an existing installation" disabled={busy} onclick={linkExistingInstallation} />
		</div>
		<p class="meta">
			Install puts the App on a GitHub account that does not have it yet. Link uses an installation that already exists (for example one
			another Huddle organization installed) that your own GitHub account can use.
		</p>
	{/snippet}

	{#if linkCandidates}
		{@const installedIDs = new Set(installations.map((i) => i.installation_id))}
		<form class="link-choose" aria-label="Choose a GitHub installation" onsubmit={chooseLink}>
			<fieldset>
				<legend tabindex="-1" bind:this={linkLegend}>Choose the GitHub installation to link to {orgName}</legend>
				{#each linkCandidates as c (c.installation_id)}
					<label class="check">
						<input type="radio" name="github-link-choice" value={c.installation_id} checked={linkChoice === c.installation_id} disabled={busy || installedIDs.has(c.installation_id)} onchange={() => (linkChoice = c.installation_id)} />
						<span><strong>{c.account_login}</strong> <span class="meta">{accountTypeText(c.account_type)}{installedIDs.has(c.installation_id) ? `, already linked to ${orgName}` : ''}</span></span>
					</label>
				{/each}
			</fieldset>
			<div class="github-add">
				<SettingsAction type="submit" variant="primary" glyph="connect" label="Link" disabled={busy || linkChoice === null} />
				<SettingsAction glyph="cancel" label="Cancel" disabled={busy} onclick={() => ((linkCandidates = null), (linkChoice = null), (notice = null))} />
			</div>
		</form>
	{/if}

	{#if loading}
		<p role="status">Loading integrations…</p>
	{:else}
		<SettingsTable
			label="Integrations"
			items={entries}
			key={(e) => e.id}
			empty="No integrations are available on this server yet. When one is added to Huddle it will be listed here for you to install; nothing is installed in {orgName} now."
			error={loadError}
			{actionError}
		>
			{#snippet row(e)}
				{#if e.orphan}
					<div class="int" data-kind={e.orphan.kind}>
						<div class="row-head"><strong class="name">{e.orphan.kind}</strong><span class="chip chip-off">Not available on this server</span></div>
						<p class="meta">This integration is installed but this server no longer includes it. It can only be removed.</p>
					</div>
				{:else if e.kind}
					{@const kind = e.kind}
					{@const cur = byKind.get(kind.kind)}
					<div class="int" data-kind={kind.kind}>
						<div class="row-head">
						<strong class="name">{kind.name}</strong>
						{#if cur && statusUnknown(kind)}
							<span class="chip chip-off">Status unknown</span>
						{:else if cur}
							{#if notBound(kind, cur)}
								<span class="chip chip-off">Not connected</span>
							{:else}
								<span class="chip" class:chip-off={!cur.enabled}>{cur.enabled ? 'Installed' : 'Installed, turned off'}</span>
							{/if}
						{:else}
							<span class="chip chip-off">Not installed</span>
						{/if}
					</div>
					{#if kind.description}<p class="description">{kind.description}</p>{/if}
					{#if needsOperator(kind) && kind.kind === 'linear'}
						<LinearAppSetup {isAdmin} onsaved={load} />
					{:else if needsOperator(kind)}
						<p class="meta" data-testid="needs-operator">
							Needs operator configuration: the server administrator must set up {kind.name} before it can be installed. See the documentation.
						</p>
					{:else if statusUnknown(kind)}
						<p class="meta" role="alert" data-testid="github-installations-error">{installationsError}</p>
					{:else if notBound(kind, cur)}
						<p class="meta" data-testid="not-installed-yet">
							Not installed yet. Installing {kind.name} on your account happens on {kind.name}'s own site: you are sent there and brought back here.
						</p>
						{#if kind.kind === 'github'}
							{@render githubAdd()}
						{:else if kind.kind === 'linear'}
							<button type="button" class="button primary" disabled={busy} onclick={connectLinear}>
								<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M10 14l-2 2a3 3 0 01-4-4l3-3a3 3 0 014 0M14 10l2-2a3 3 0 014 4l-3 3a3 3 0 01-4 0" fill="none" stroke="currentColor" stroke-width="2" /></svg>
								<span>Connect {kind.name}</span>
							</button>
						{/if}
					{:else if kind.kind === 'linear' && cur}
						<p class="meta" data-testid="linear-connected">
							Connected to <strong>{cur.config?.workspace_name ?? 'a Linear workspace'}</strong>.
						</p>
						{#if cur.config?.needs_reconnect}
							<p class="meta" data-testid="linear-needs-reconnect">Linear refused the stored connection. Reconnect to keep issue stages current.</p>
							<button type="button" class="button primary" disabled={busy} onclick={connectLinear}>
								<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M20 12a8 8 0 11-3-6.2M20 4v5h-5" fill="none" stroke="currentColor" stroke-width="2" /></svg>
								<span>Reconnect {kind.name}</span>
							</button>
						{/if}
						{#if cur.enabled && !cur.config?.needs_reconnect}<LinearProjectLinks {orgID} {busy} />{/if}
						<LinearIntegration {orgID} {cur} {busy} onsaved={replace} />
					{:else if kind.kind === 'github'}
						<ul class="installations" aria-label="GitHub installations" data-testid="github-installed">
							{#each installations as inst (inst.id)}
								<li>
									<strong>{inst.account_login}</strong>
									<span class="meta">{accountTypeText(inst.account_type)}</span>
									{#if inst.suspended}<span class="chip chip-off">Suspended on GitHub</span>{/if}
									<a
										class="meta"
										href={manageUrl(inst)}
										rel="noreferrer noopener"
										target="_blank"
										title="Affects every Huddle organization that uses this installation">Uninstall on GitHub</a
									>
									<SettingsAction
										variant="danger"
										glyph="remove"
										label="Remove"
										ariaLabel="Remove the installation on {inst.account_login}"
										disabled={busy}
										onclick={() => ((confirmInstallation = inst), (actionError = notice = null))}
									/>
								</li>
							{/each}
						</ul>
						<p class="meta" data-testid="github-uninstall-warning">
							Remove unbinds an installation from {orgName} only. Uninstalling on GitHub removes the App from that account for every
							Huddle organization that uses it.
						</p>
						{@render githubAdd()}
					{/if}
					{#if kind.docs_url}<p class="meta"><a href={kind.docs_url} rel="noreferrer noopener" target="_blank">Documentation</a></p>{/if}
					{#if cur}
						<ul class="meta fields" aria-label="{kind.name} settings">
							<!-- GitHub's server-set fields describe one installation; the list above shows every one (IMM-3418). -->
							{#each orgFields(kind).filter((f) => !(kind.kind === 'github' && f.serverSet)) as f (f.name)}
								<li>
									{f.label}:
									{#if f.secret}
										{#if isSet(cur, f.name)}<span class="set-mark">Set</span>{:else}<span class="unset-mark">Not set</span>{/if}
									{:else if cur.config?.[f.name] !== undefined && cur.config?.[f.name] !== null && cur.config?.[f.name] !== ''}
										<code>{typeof cur.config[f.name] === 'object' ? JSON.stringify(cur.config[f.name]) : String(cur.config[f.name])}</code>
									{:else}
										<span class="unset-mark">{f.serverSet ? 'Set by Huddle when connected' : 'Not set'}</span>
									{/if}
								</li>
							{/each}
						</ul>
					{/if}
					{#if kind.requires && kind.requires.length > 0}
						<p class="meta">Needs {kind.requires.map(labelOf).join(', ')} installed and turned on first.</p>
					{/if}
					{#if kind.managed_elsewhere}
						<p class="meta" data-testid="managed-elsewhere">
							{kind.name} is set up on the {kind.name} tab of {orgName}, not here. This list shows whether it is configured and turned on.
						</p>
					{/if}

					{#if editing === kind.kind}
						<SchemaForm
							schema={orgSchema(kind)}
							config={cur?.config ?? {}}
							secretsSet={cur?.secrets_set ?? []}
							idPrefix="int-{kind.kind}"
							label="{cur ? 'Edit' : 'Add'} {kind.name}"
							{busy}
							onsave={(form) => save(kind, form)}
							optionLoader={loadOptions}
							serverError={actionError}
							oncancel={close}
						>
							<label class="check"><input type="checkbox" bind:checked={enabled} /> <span>Agents and projects may use this integration</span></label>
						</SchemaForm>
					{/if}
					</div>
				{/if}
			{/snippet}
			{#snippet actions(e)}
				{#if e.orphan}
					{@const o = e.orphan}
					<SettingsAction variant="danger" glyph="remove" label="Remove" ariaLabel="Remove {o.kind}" disabled={busy} onclick={() => (confirmRemove = o.kind)} />
				{:else if e.kind && !e.kind.managed_elsewhere}
					{@const kind = e.kind}
					{@const cur = byKind.get(kind.kind)}
					{#if cur && kind.kind === 'linear'}
						<label class="check">
							<input type="checkbox" checked={cur.enabled} disabled={busy} onchange={(ev) => toggle(kind, cur, ev.currentTarget.checked)} />
							<span>Enabled<span class="sr-only"> {kind.name}</span></span>
						</label>
						<SettingsAction variant="danger" glyph="remove" label="Remove" ariaLabel="Remove {kind.name}" disabled={busy} onclick={() => ((confirmRemove = kind.kind), (actionError = notice = null))} />
					{:else if kind.kind === 'linear'}
						<!-- Connect is shown in the row once the operator has configured the app -->
					{:else if cur}
						<label class="check">
							<input type="checkbox" checked={cur.enabled} disabled={busy} onchange={(ev) => toggle(kind, cur, ev.currentTarget.checked)} />
							<span>Enabled<span class="sr-only"> {kind.name}</span></span>
						</label>
						<SettingsAction glyph="edit" label="Edit" ariaLabel="Edit {kind.name}" disabled={busy} onclick={() => open(kind)} />
						<SettingsAction variant="danger" glyph="remove" label="Remove" ariaLabel="Remove {kind.name}" disabled={busy} onclick={() => ((confirmRemove = kind.kind), (actionError = notice = null))} />
					{:else}
						<SettingsAction variant="primary" glyph="add" label="Add" ariaLabel="Add {kind.name}" disabled={busy} onclick={() => open(kind)} />
					{/if}
				{/if}
			{/snippet}
		</SettingsTable>
	{/if}

	{#if confirmInstallation}
		{@const inst = confirmInstallation}
		<ConfirmDialog
			title="Remove the GitHub installation on {inst.account_login}?"
			confirmLabel="Remove"
			busyLabel="Removing…"
			{busy}
			oncancel={() => (confirmInstallation = null)}
			onconfirm={() => removeInstallation(inst)}
		>
			<p>
				{orgName} stops using this installation. It stays installed on GitHub and in any other organization that uses it. It
				cannot be removed while a project links a repository through it.
			</p>
		</ConfirmDialog>
	{/if}

	{#if confirmRemove}
		{@const kind = confirmRemove}
		<ConfirmDialog
			title="Remove {labelOf(kind)}?"
			confirmLabel="Remove"
			busyLabel="Removing…"
			{busy}
			oncancel={() => (confirmRemove = null)}
			onconfirm={() => remove(kind, labelOf(kind))}
		>
			<p>
				The integration and its stored keys are deleted, and every project's links to it are removed. A running session may keep
				what it started with.
			</p>
		</ConfirmDialog>
	{/if}
</section>

<style>
	.integrations {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
	}

	.lede {
		margin: 0;
		color: var(--ink-dim);
	}

	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
	}

	/* The row's text and its kind-specific panels take the row's full width. */
	.int {
		display: grid;
		gap: var(--space-xs);
		flex: 1 1 100%;
		min-width: 0;
	}

	.fields {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: 0;
	}

	.github-add {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-s);
	}

	.link-choose {
		display: grid;
		gap: var(--space-s);
	}

	.link-choose fieldset {
		display: grid;
		gap: var(--space-xs);
		margin: 0;
		padding: var(--space-s);
		border: 1px solid var(--border);
		border-radius: var(--radius-s);
		min-width: 0;
	}

	.installations {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--space-xs);
	}

	.installations li {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: var(--space-s);
		min-width: 0;
		overflow-wrap: anywhere;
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

	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
	}

	.check {
		display: flex;
		align-items: center;
		gap: var(--space-s);
		min-height: var(--control-h);
	}

	.integrations :global(.button) {
		min-height: var(--control-h);
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}
</style>

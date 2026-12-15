<script lang="ts">
	import { onMount } from 'svelte';
	import ProjectVolumes from '$lib/components/ProjectVolumes.svelte';
	import SchemaForm from '$lib/components/SchemaForm.svelte';
	import DisclosureForm from '$lib/components/DisclosureForm.svelte';
	import { fieldsOf } from '$lib/integrationSchema';
	import {
		integrationErrorText,
		linkIntegrationResource,
		listIntegrationCandidates,
		listProjectIntegrations,
		removeProjectIntegrationConfig,
		setProjectIntegrationConfig,
		unlinkIntegrationResource,
		type ProjectConfigurableIntegration,
		type ProjectIntegrationLink,
		type ProjectIntegrationResource,
		type ProjectLinkableIntegration,
		optionLoader
	} from '$lib/api/integrations';

	/**
	 * A project's integration links (IMM-2999, epic IMM-2989, ADR 0004): the
	 * repositories or channels the project has linked from what its organization's
	 * admin installed. Every member reads the links; linking and unlinking is a
	 * Project Manager's (`canManage`). The resources offered to link are asked
	 * of the provider as the signed-in person when a kind is chosen, never listed
	 * to a reader, and the server accepts only a pair the integration offers and
	 * stores its own label.
	 *
	 * A kind that lists the project level also has settings here (IMM-3025),
	 * drawn from its project-level JSON Schema: every member sees the public
	 * values and which secrets are set, a Project Manager saves or removes them.
	 * A secret is never returned or shown; an empty secret input keeps the stored
	 * value.
	 *
	 * The `volumes` kind (IMM-3031) is the exception: its project config is a list
	 * of named volumes with a class picked from what the cluster offers, so it gets
	 * its own small view (ProjectVolumes) over the same config route.
	 *
	 * Until the organization installs an integration there is nothing to link;
	 * the tab says so and who can change that.
	 */
	// heading: the section's own "Integrations" heading; off where the page's name is already shown (the project's menu).
	let { projectID, canManage = false, heading = true }: { projectID: string; canManage?: boolean; heading?: boolean } = $props();

	let loading = $state(true);
	// The storage class list for a form's x-options pickers: the project's own route; a text input when it fails.
	const loadOptions = $derived(optionLoader({ projectID }));
	let loadError: string | null = $state(null);
	let links = $state<ProjectIntegrationLink[]>([]);
	let linkable = $state<ProjectLinkableIntegration[]>([]);
	let configurable = $state<ProjectConfigurableIntegration[]>([]);
	/** The kind whose settings form is open; one at a time. */
	let editingConfig = $state<string | null>(null);

	let kind = $state('');
	let candidates = $state<ProjectIntegrationResource[] | null>(null);
	let loadingCandidates = $state(false);
	let candidatesError: string | null = $state(null);
	let pick = $state('');

	let busy = $state(false);
	let linkOpen = $state(false);
	let actionError: string | null = $state(null);
	let notice: string | null = $state(null);

	// An option's value is its index in `available`, so no id needs escaping.
	const available = $derived((candidates ?? []).filter((c) => !c.linked));
	const nameOf = (k: string) => linkable.find((l) => l.kind === k)?.name ?? k;
	/**
	 * The candidates grouped by the GitHub account (installation) each is offered through, in the order the server listed them
	 * (IMM-3422), each keeping its index in `available`. Candidates without an installation (other kinds) form one unlabelled group.
	 */
	const groups = $derived.by(() => {
		const out: { key: string; label: string | null; items: { c: ProjectIntegrationResource; i: number }[] }[] = [];
		const byKey = new Map<string, (typeof out)[number]>();
		available.forEach((c, i) => {
			const key = c.installation?.id ?? '';
			let g = byKey.get(key);
			if (!g) {
				g = { key, label: c.installation ? accountLabel(c.installation.account_login, c.installation.account_type) : null, items: [] };
				byKey.set(key, g);
				out.push(g);
			}
			g.items.push({ c, i });
		});
		return out;
	});
	function accountLabel(login: string, type: string | undefined) {
		return type === 'Organization' ? `${login} (organization)` : type === 'User' ? `${login} (personal account)` : login;
	}

	async function load() {
		loading = true;
		loadError = null;
		try {
			const r = await listProjectIntegrations(undefined, projectID);
			links = r.links;
			linkable = r.linkable;
			configurable = r.configurable;
		} catch (e) {
			loadError = integrationErrorText(e, 'see');
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		load();
	});

	async function chooseKind(k: string) {
		kind = k;
		candidates = null;
		candidatesError = null;
		pick = '';
		if (k === '') return;
		loadingCandidates = true;
		try {
			const rs = await listIntegrationCandidates(undefined, projectID, k);
			// A late answer for a kind no longer chosen is dropped.
			if (kind === k) candidates = rs;
		} catch (e) {
			if (kind === k) candidatesError = integrationErrorText(e, 'list');
		} finally {
			if (kind === k) loadingCandidates = false;
		}
	}

	function closeLink() {
		linkOpen = false;
		void chooseKind('');
	}

	async function link(e: Event) {
		e.preventDefault();
		const chosen = pick === '' ? undefined : available[Number(pick)];
		if (!kind || !chosen) return;
		const { resource_kind, resource_id } = chosen;
		busy = true;
		actionError = notice = null;
		try {
			const made = await linkIntegrationResource(undefined, projectID, { kind, resource_kind, resource_id });
			links = [...links, made];
			notice = `${made.resource_label} linked.`;
			if (candidates) candidates = candidates.map((c) => (c.resource_kind === made.resource_kind && c.resource_id === made.resource_id ? { ...c, linked: true } : c));
			closeLink();
		} catch (err) {
			actionError = integrationErrorText(err, 'link');
		} finally {
			busy = false;
		}
	}

	async function saveConfig(c: ProjectConfigurableIntegration, body: { config: Record<string, unknown>; secrets?: Record<string, string> }) {
		busy = true;
		actionError = notice = null;
		try {
			const saved = await setProjectIntegrationConfig(undefined, projectID, c.kind, body);
			configurable = configurable.map((x) => (x.kind === c.kind ? { ...x, ...saved } : x));
			notice = `${c.name} settings saved.`;
			editingConfig = null;
		} catch (err) {
			actionError = integrationErrorText(err);
		} finally {
			busy = false;
		}
	}

	async function removeConfig(c: ProjectConfigurableIntegration) {
		busy = true;
		actionError = notice = null;
		try {
			await removeProjectIntegrationConfig(undefined, projectID, c.kind);
			configurable = configurable.map((x) => (x.kind === c.kind ? { ...x, configured: false, config: {}, secrets_set: [] } : x));
			notice = `${c.name} settings removed.`;
		} catch (err) {
			actionError = integrationErrorText(err, 'remove');
		} finally {
			busy = false;
		}
	}

	async function unlink(l: ProjectIntegrationLink) {
		busy = true;
		actionError = notice = null;
		try {
			await unlinkIntegrationResource(undefined, projectID, l.id);
			links = links.filter((x) => x.id !== l.id);
			if (candidates) candidates = candidates.map((c) => (c.resource_kind === l.resource_kind && c.resource_id === l.resource_id ? { ...c, linked: false } : c));
			notice = `${l.resource_label} unlinked.`;
		} catch (err) {
			actionError = integrationErrorText(err, 'unlink');
		} finally {
			busy = false;
		}
	}
</script>

<section class="integrations" aria-labelledby={heading ? 'pint-heading' : undefined} aria-label={heading ? undefined : 'Integrations'}>
	{#if heading}<h3 id="pint-heading">Integrations</h3>{/if}
	<p class="lede">
		The repositories, channels and other resources this project uses from its organization's integrations.
		{#if canManage}Link one to let this project's agents use it; unlinking stops them on their next call.{:else}Only a Project Manager can change them.{/if}
	</p>

	{#if actionError}<p class="error" role="alert">{actionError}</p>{/if}
	{#if notice}<p class="notice" role="status">{notice}</p>{/if}

	{#if loading}
		<p role="status">Loading integrations…</p>
	{:else if loadError}
		<p class="error" role="alert">{loadError}</p>
	{:else}
		{#if configurable.length > 0}
			<ul class="list" aria-label="Integration settings">
				{#each configurable as c (c.kind)}
					{#if c.kind === 'volumes'}
						<li class="row settings" data-kind={c.kind}>
							<ProjectVolumes {projectID} integration={c} {canManage} onchange={(saved) => (configurable = configurable.map((x) => (x.kind === saved.kind ? saved : x)))} />
						</li>
					{:else}
					<li class="row settings" data-kind={c.kind}>
						<div class="row-line">
							<strong class="label">{c.name}</strong>
							<span class="chip" class:chip-off={!c.configured}>{c.configured ? 'Configured' : 'Not configured'}</span>
						</div>
						<ul class="meta fields" aria-label="{c.name} settings">
							{#each fieldsOf(c.schema) as f (f.name)}
								<li>
									{f.label}:
									{#if f.secret}
										{#if (c.secrets_set ?? []).includes(f.name)}<span>Set</span>{:else}<span class="unset">Not set</span>{/if}
									{:else if c.config[f.name] !== undefined && c.config[f.name] !== null && c.config[f.name] !== ''}
										<code>{typeof c.config[f.name] === 'object' ? JSON.stringify(c.config[f.name]) : String(c.config[f.name])}</code>
									{:else}
										<span class="unset">Not set</span>
									{/if}
								</li>
							{/each}
						</ul>
						{#if canManage}
							<div class="line-actions">
								<button type="button" class="button" disabled={busy} onclick={() => (editingConfig = editingConfig === c.kind ? null : c.kind)}>
									{c.configured ? 'Edit' : 'Configure'}<span class="sr-only"> {c.name}</span>
								</button>
								{#if c.configured}
									<button type="button" class="button danger" disabled={busy} onclick={() => removeConfig(c)}>
										Remove settings<span class="sr-only"> {c.name}</span>
									</button>
								{/if}
							</div>
							{#if editingConfig === c.kind}
								<SchemaForm
									schema={c.schema}
									config={c.config}
									secretsSet={c.secrets_set ?? []}
									idPrefix="pint-{c.kind}"
									label="{c.configured ? 'Edit' : 'Configure'} {c.name}"
									{busy}
									onsave={(body) => saveConfig(c, body)}
									optionLoader={loadOptions}
									serverError={actionError}
									oncancel={() => (editingConfig = null)}
								/>
							{/if}
						{/if}
					</li>
					{/if}
				{/each}
			</ul>
		{/if}

		{#if canManage && linkable.length > 0}
			<div class="section" data-testid="link-section">
			<DisclosureForm id="pint-link" label="Link a resource..." open={linkOpen} onopen={() => (linkOpen = true)} onclose={closeLink} disabled={busy}>
				{#snippet children(close)}
			<form class="set" onsubmit={link} aria-label="Link a resource">
				<h4>Link a resource</h4>
				<div class="field">
					<label for="pint-kind">Integration</label>
					<select id="pint-kind" value={kind} onchange={(e) => chooseKind(e.currentTarget.value)}>
						<option value="">Choose one</option>
						{#each linkable as l (l.kind)}<option value={l.kind}>{l.name}</option>{/each}
					</select>
				</div>
				{#if kind}
					{#if loadingCandidates}
						<p role="status">Asking {nameOf(kind)} what you can link…</p>
					{:else if candidatesError}
						<p class="error" role="alert">{candidatesError}</p>
					{:else if candidates}
						{#if available.length === 0}
							<p class="empty">{candidates.length === 0 ? `${nameOf(kind)} offers nothing you can link.` : 'Everything it offers is already linked.'}</p>
						{:else}
							<div class="field">
								<label for="pint-resource">Resource</label>
								<select id="pint-resource" value={pick} onchange={(e) => (pick = e.currentTarget.value)} required>
									<option value="">Choose one</option>
									{#each groups as g (g.key)}
										{#if g.label === null}
											{#each g.items as { c, i } (c.resource_kind + '/' + c.resource_id)}
												<option value={String(i)}>{c.resource_label} ({c.resource_kind})</option>
											{/each}
										{:else}
											<optgroup label={g.label}>
												{#each g.items as { c, i } (c.resource_kind + '/' + c.resource_id)}
													<option value={String(i)}>{c.resource_label} ({c.resource_kind})</option>
												{/each}
											</optgroup>
										{/if}
									{/each}
								</select>
							</div>
						{/if}
					{/if}
				{/if}
				<div class="form-actions">
					{#if available.length > 0}
						<button type="submit" class="button primary" disabled={busy || pick === ''}>{busy ? 'Linking…' : 'Link'}</button>
					{/if}
					<button type="button" class="button" disabled={busy} onclick={close}>Cancel</button>
				</div>
			</form>
				{/snippet}
			</DisclosureForm>
			</div>
		{/if}

		{#if linkable.length === 0 && links.length === 0 && configurable.length === 0}
			<p class="empty">
				Nothing to link yet. This project's organization has not installed an integration that offers resources. An
				Organization Admin or Owner installs them under the organization's Integrations tab.
			</p>
		{:else if links.length === 0}
			<p class="empty">No resources are linked to this project yet.</p>
		{/if}

		{#if links.length > 0}
			<ul class="list" aria-label="Linked resources">
				{#each links as l (l.id)}
					<li class="row">
						<span class="chip">{nameOf(l.kind)}</span>
						<span class="label">{l.resource_label}</span>
						<span class="meta">{l.resource_kind}{#if l.installation}, through {accountLabel(l.installation.account_login, l.installation.account_type)}{/if}</span>
						{#if canManage}
							<button type="button" class="button danger" disabled={busy} onclick={() => unlink(l)}>
								Unlink<span class="sr-only"> {l.resource_label}</span>
							</button>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}

	{/if}
</section>

<style>
	.integrations {
		display: grid;
		gap: var(--space-s, 0.5rem);
		margin-top: var(--space-l, 1.5rem);
		min-width: 0;
	}

	h3,
	h4 {
		margin: 0;
	}

	.lede,
	.empty {
		margin: 0;
		color: var(--ink-dim);
	}

	.error {
		margin: 0;
		color: var(--tone-red);
	}

	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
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
		align-items: center;
		flex-wrap: wrap;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
		padding: var(--space-s, 0.5rem);
		border: var(--edge-width) solid var(--border);
		box-shadow: var(--shadow-card);
		border-radius: var(--radius-xs);
	}

	.label {
		overflow-wrap: anywhere;
		font-weight: var(--font-semibold);
	}

	.chip {
		display: inline-flex;
		align-items: center;
		padding: 0.1rem 0.5rem;
		border: 1px solid var(--border, currentColor);
		border-radius: 999px;
		font-size: 0.85rem;
		white-space: nowrap;
	}

	.meta {
		color: var(--ink-dim);
		font-size: 0.85rem;
		overflow-wrap: anywhere;
	}

	.row .button {
		margin-left: auto;
	}

	.row.settings {
		display: grid;
		align-items: start;
	}

	.row-line,
	.line-actions {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: var(--space-s, 0.5rem);
	}

	.settings .button {
		margin-left: 0;
		min-height: var(--control-h);
	}

	.fields {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.chip-off,
	.unset {
		color: var(--ink-dim);
	}

	.section {
		padding: var(--space-s, 0.5rem);
		border: var(--edge-width) solid var(--border);
		box-shadow: var(--shadow-card);
		border-radius: var(--radius-xs);
		min-width: 0;
	}

	.set {
		display: grid;
		gap: var(--space-s, 0.5rem);
		max-width: 30rem;
		min-width: 0;
	}

	.field {
		display: grid;
		gap: var(--space-xs, 0.25rem);
		min-width: 0;
	}

	.field label {
		font-weight: var(--font-semibold);
	}

	.integrations :global(.button) {
		min-height: var(--control-h);
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}
</style>

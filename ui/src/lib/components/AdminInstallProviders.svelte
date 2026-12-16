<script lang="ts">
	import { onMount, tick } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import {
		ApiError,
		PROVIDER_KIND_LABELS,
		createInstallProvider,
		deleteInstallProvider,
		getInstallDefault,
		listInstallProviderModels,
		listInstallProviders,
		patchInstallProvider,
		problemText,
		setInstallDefault,
		type CreateProviderInput,
		type InstallDefault,
		type PatchProviderInput,
		type Provider
	} from '$lib/api';
	import SettingsTable from './settings/SettingsTable.svelte';
	import SettingsForm from './settings/SettingsForm.svelte';
	import SettingsField from './settings/SettingsField.svelte';
	import SettingsAction from './settings/SettingsAction.svelte';
	import ProviderForm from '$lib/components/ProviderForm.svelte';

	/**
	 * The Admin's install providers (IMM-2729, docs/personal-organization.md):
	 * the providers every organization and personal project can use, and the
	 * install-wide default provider and model, the last tier a session create
	 * falls back to. Mounted only by the Admin page after its gate has passed
	 * (the global Admin), and the API is the real gate: every route answers 403
	 * to anyone else and a refusal is shown as it comes. The credential is
	 * write-only; the list only says whether one is set.
	 */

	let providers = $state<Provider[]>([]);
	let current = $state<InstallDefault>({ provider_id: null, model: null });
	let loading = $state(true);
	let listError = $state<string | null>(null);
	let defaultError = $state<string | null>(null);
	let actionError = $state<string | null>(null);
	/** A refused default save: shown in the default's form, not above the providers. */
	let saveDefaultError = $state<string | null>(null);
	let notice = $state<string | null>(null);
	let busy = $state(false);

	let view = $state<'list' | 'add' | 'edit'>('list');
	let editing = $state<Provider | null>(null);
	let availableModels = $state<string[]>([]);
	let modelsError = $state<string | null>(null);
	let toDelete = $state<Provider | null>(null);

	// The default picker: the chosen provider id ('' for none) and a model.
	let pickProvider = $state('');
	let pickModel = $state('');
	let modelSuggestions = $state<string[]>([]);

	let alertBox: HTMLElement | undefined = $state();

	function reason(e: unknown, what: string): string {
		if (e instanceof ApiError) {
			const text = problemText(e.problem);
			// The server's reason wins: a 409 is also the reserved slug `install` held by an organization, not only a taken name.
			if (text) return e.status === 403 ? `${what} You do not have permission. ${text}` : `${what} ${text}`;
			if (e.status === 403) return `${what} You do not have permission.`;
			if (e.status === 409) return `${what} That conflicts with an existing provider.`;
			return `${what} The server refused that (${e.status}).`;
		}
		return `${what} Something went wrong. Please try again.`;
	}

	async function fail(e: unknown, what: string) {
		actionError = reason(e, what);
		await tick();
		alertBox?.focus();
	}

	function nameOf(id: string | null): string {
		return providers.find((p) => p.id === id)?.name ?? 'an unknown provider';
	}

	/** Where the default stands: none, a pair, or a model whose provider was deleted. */
	const defaultState = $derived<'none' | 'set' | 'deleted'>(
		current.model == null && current.provider_id == null ? 'none' : current.provider_id == null ? 'deleted' : 'set'
	);

	function syncPicker() {
		pickProvider = current.provider_id ?? '';
		// A model with no provider means the provider was deleted: show neither, so Clear default is allowed.
		pickModel = current.provider_id ? (current.model ?? '') : '';
	}

	async function loadSuggestions(id: string) {
		modelSuggestions = [];
		if (id === '') return;
		const p = providers.find((x) => x.id === id);
		if (p && p.allowed_models.length > 0) {
			modelSuggestions = p.allowed_models.slice();
			return;
		}
		try {
			const models = await listInstallProviderModels(undefined, id);
			if (pickProvider === id) modelSuggestions = models;
		} catch {
			// Suggestions only: the model can still be typed.
		}
	}

	async function load() {
		const [list, def] = await Promise.allSettled([listInstallProviders(), getInstallDefault()]);
		if (list.status === 'fulfilled') {
			providers = list.value;
			listError = null;
		} else {
			providers = [];
			listError = reason(list.reason, 'Could not load the install providers.');
		}
		if (def.status === 'fulfilled') {
			current = def.value;
			defaultError = null;
			syncPicker();
			void loadSuggestions(pickProvider);
		} else {
			defaultError = reason(def.reason, 'Could not load the install default.');
		}
		loading = false;
	}

	onMount(load);

	function onPickProvider(e: Event) {
		pickProvider = (e.currentTarget as HTMLSelectElement).value;
		pickModel = '';
		void loadSuggestions(pickProvider);
	}

	// A provider needs a model and a model needs a provider: both or neither.
	const pickValid = $derived((pickProvider === '') === (pickModel.trim() === ''));
	const pickChanged = $derived(pickProvider !== (current.provider_id ?? '') || pickModel.trim() !== (current.model ?? ''));

	async function saveDefault(e: SubmitEvent) {
		e.preventDefault();
		if (!pickValid || busy) return;
		busy = true;
		actionError = null;
		saveDefaultError = null;
		notice = null;
		try {
			current = await setInstallDefault(undefined, {
				provider_id: pickProvider === '' ? null : pickProvider,
				model: pickProvider === '' ? null : pickModel.trim()
			});
			syncPicker();
			notice = current.provider_id ? `The install default is now ${nameOf(current.provider_id)} with ${current.model}.` : 'The install default is cleared.';
		} catch (err) {
			saveDefaultError = reason(err, 'The default was not saved.');
		} finally {
			busy = false;
		}
	}

	function startAdd() {
		view = 'add';
		editing = null;
		actionError = null;
		notice = null;
		availableModels = [];
		modelsError = null;
	}

	async function startEdit(p: Provider) {
		view = 'edit';
		editing = p;
		actionError = null;
		notice = null;
		availableModels = [];
		modelsError = null;
		try {
			const models = await listInstallProviderModels(undefined, p.id);
			if (view === 'edit' && editing?.id === p.id) availableModels = models;
		} catch {
			if (view === 'edit' && editing?.id === p.id) {
				modelsError = "Could not load this provider's models; you can still type model ids.";
			}
		}
	}

	function backToList() {
		view = 'list';
		editing = null;
		actionError = null;
	}

	async function submit(payload: CreateProviderInput | PatchProviderInput) {
		busy = true;
		actionError = null;
		try {
			if (view === 'edit' && editing) {
				await patchInstallProvider(undefined, editing.id, payload as PatchProviderInput);
			} else {
				await createInstallProvider(undefined, payload as CreateProviderInput);
			}
			await load();
			backToList();
		} catch (e) {
			await fail(e, 'The provider was not saved.');
		} finally {
			busy = false;
		}
	}

	function askDelete(p: Provider) {
		toDelete = p;
	}

	/** Close without deleting; the dialog returns focus to the row's Delete button. */
	function closeDelete() {
		if (!busy) toDelete = null;
	}

	async function confirmDelete() {
		const target = toDelete;
		if (!target) return;
		busy = true;
		actionError = null;
		notice = null;
		try {
			await deleteInstallProvider(undefined, target.id);
			notice = `Removed ${target.name}.`;
			toDelete = null;
			await load();
		} catch (e) {
			toDelete = null;
			await fail(e, 'The provider was not removed.');
		} finally {
			busy = false;
		}
	}
</script>

<div class="stack">
	<header>
		<h2>Install providers</h2>
		<p class="lede">The model providers every organization and every personal project can use, and the default a new session falls back to.</p>
	</header>

	<p class="warning" role="note">
		Every user shares an install provider's credential, so everything they run is billed to this install. Set a <strong>concurrency limit</strong>, the
		<strong>allowed models</strong> and a run cap on each one.
	</p>

	{#if loading}
		<p role="status">Loading install providers…</p>
	{:else}
		{#if notice}<p role="status" class="notice">{notice}</p>{/if}
		{#if actionError && view !== 'list'}<p class="error" role="alert" tabindex="-1" bind:this={alertBox}>{actionError}</p>{/if}

		{#if view === 'list'}
			<section aria-labelledby="install-default-title" class="box">
				<h3 id="install-default-title">Install default</h3>
				{#if defaultError}
					<p class="error" role="alert">{defaultError}</p>
				{:else}
					{#if defaultState === 'none'}
						<p class="warning" role="status">
							No install default is set. A session in a project or organization with no default of its own cannot start until you set one here.
						</p>
					{:else if defaultState === 'deleted'}
						<p class="warning" role="status">
							The default provider was deleted (its model was {current.model}). A session that reaches this tier is refused until you pick a new default.
						</p>
					{:else}
						<p role="status" class="meta">Now: {nameOf(current.provider_id)} with {current.model}.</p>
					{/if}
					<SettingsForm
						label="Install default"
						onsubmit={saveDefault}
						{busy}
						submitLabel={pickProvider === '' ? 'Clear default' : 'Save default'}
						submitDisabled={!pickValid || !pickChanged}
						error={saveDefaultError}
					>
						<SettingsField id="install-default-provider" label="Default provider">
							{#snippet children(describedby)}
								<select id="install-default-provider" value={pickProvider} onchange={onPickProvider} disabled={busy} aria-describedby={describedby}>
									<option value="">No default</option>
									{#each providers as p (p.id)}
										<option value={p.id}>{p.name}</option>
									{/each}
								</select>
							{/snippet}
						</SettingsField>
						<SettingsField
							id="install-default-model"
							label="Default model"
							error={pickValid ? null : 'A provider needs a model, and a model needs a provider.'}
						>
							{#snippet children(describedby)}
								<input
									id="install-default-model"
									type="text"
									bind:value={pickModel}
									list="install-default-models"
									disabled={busy || pickProvider === ''}
									autocomplete="off"
									autocapitalize="off"
									spellcheck="false"
									aria-describedby={describedby}
								/>
								<datalist id="install-default-models">
									{#each modelSuggestions as m (m)}<option value={m}></option>{/each}
								</datalist>
							{/snippet}
						</SettingsField>
					</SettingsForm>
				{/if}
			</section>

			<section aria-labelledby="install-list-title" class="box">
				<h3 id="install-list-title">Providers</h3>
				<div><SettingsAction variant="primary" glyph="add" label="Add provider" onclick={startAdd} /></div>
				<SettingsTable
					label="Install providers"
					items={providers}
					key={(p) => p.id}
					error={listError}
					{actionError}
					empty="No install providers yet. Add one to give every user a model to start with."
				>
					{#snippet row(p)}
						<span class="name">{p.name}</span>
						<span class="kind">{PROVIDER_KIND_LABELS[p.kind]}</span>
						{#if p.id === current.provider_id}<span class="badge">Default</span>{/if}
						<span class="meta">{p.base_url}</span>
						<span class="meta">{p.credential_set ? 'Credential set' : 'No credential'}</span>
						<span class="meta" class:flag={p.concurrency_limit == null}>
							{p.concurrency_limit != null ? `Limit ${p.concurrency_limit}` : 'No concurrency limit'}
						</span>
						<span class="meta" class:flag={p.allowed_models.length === 0}>
							{p.allowed_models.length > 0 ? `Models: ${p.allowed_models.join(', ')}` : 'Every model allowed'}
						</span>
						{#if p.run_cap_seconds != null}<span class="meta">Run cap {Math.round(p.run_cap_seconds / 60)} min</span>{/if}
					{/snippet}
					{#snippet actions(p)}
						<SettingsAction glyph="edit" label="Edit" ariaLabel="Edit {p.name}" onclick={() => startEdit(p)} />
						<SettingsAction variant="danger" glyph="remove" label="Delete" ariaLabel="Delete {p.name}" onclick={() => askDelete(p)} />
					{/snippet}
				</SettingsTable>
			</section>
		{:else}
			<h3>{view === 'add' ? 'Add an install provider' : `Edit ${editing?.name ?? 'provider'}`}</h3>
			{#if modelsError}<p class="meta" role="status">{modelsError}</p>{/if}
			{#key editing?.id ?? 'new'}
				<ProviderForm
					mode={view === 'add' ? 'add' : 'edit'}
					existing={editing ?? undefined}
					{availableModels}
					{busy}
					onSubmit={submit}
				/>
			{/key}
			<div><SettingsAction glyph="back" label="Back to install providers" disabled={busy} onclick={backToList} /></div>
		{/if}

		{#if toDelete}
			<ConfirmDialog
				title="Remove “{toDelete.name}”?"
				confirmLabel="Remove"
				busyLabel="Removing…"
				{busy}
				oncancel={closeDelete}
				onconfirm={confirmDelete}
			>
				<p>
					Every project that used it loses it as a default, and its credential is deleted and cannot be recovered.
					{#if toDelete.id === current.provider_id}It is the install default, so new sessions with no other default will be refused until you pick another.{/if}
				</p>
			</ConfirmDialog>
		{/if}
	{/if}
</div>

<style>
	.stack {
		display: grid;
		gap: var(--space-m);
		min-width: 0;
	}

	h2,
	h3 {
		margin: 0;
	}

	.lede,
	.meta {
		color: var(--ink-dim);
		margin: 0;
	}

	.kind {
		color: var(--ink-dim);
	}

	.error {
		color: var(--red);
		margin: 0;
	}

	.notice {
		color: var(--tone-green);
		margin: 0;
	}

	.warning {
		margin: 0;
		padding: var(--space-s) var(--space-m);
		border: var(--edge-width) solid var(--border);
		box-shadow: var(--shadow-card);
		border-left: 4px solid var(--red);
		border-radius: var(--radius-m);
		background: var(--surface);
		overflow-wrap: anywhere;
	}

	.box {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
	}

	.flag {
		color: var(--red);
	}

	.badge {
		font-size: var(--text-s);
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-m);
		padding: 0 var(--space-xs);
	}
</style>

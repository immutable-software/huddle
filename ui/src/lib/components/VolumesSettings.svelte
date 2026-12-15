<script lang="ts">
	import { onMount } from 'svelte';
	import SettingsForm from './settings/SettingsForm.svelte';
	import SettingsField from './settings/SettingsField.svelte';
	import SettingsTable from './settings/SettingsTable.svelte';
	import SettingsAction from './settings/SettingsAction.svelte';
	import type { OptionItem, OptionLoader } from '$lib/api/integrations';
	import {
		buildConfig,
		DEFAULT_MAX_SIZE,
		DEFAULT_MAX_VOLUMES,
		DEFAULT_ORG_CAP,
		formFromConfig,
		placeServerError,
		validateForm,
		withClusterClasses,
		type VolumesForm
	} from '$lib/volumesConfig';

	/**
	 * The install-level Volumes settings (IMM-3386), in place of the generic schema form. Two separate things live in one
	 * stored config and the panel keeps them apart: the built-in volumes every session uses (/repos, /sessions), and the
	 * optional project volumes projects add themselves, which need a class ticked here before a project can pick one
	 * (IMM-3385). Saves the same JSON the route already takes; `serverError` is the refusal text of the last save, placed
	 * on the control it is about.
	 */
	let {
		config = {},
		idPrefix = 'volumes',
		busy = false,
		onsave,
		oncancel,
		optionLoader,
		serverError = null
	}: {
		config?: Record<string, unknown>;
		idPrefix?: string;
		busy?: boolean;
		onsave: (body: { config: Record<string, unknown> }) => void;
		oncancel?: () => void;
		optionLoader?: OptionLoader;
		serverError?: string | null;
	} = $props();

	// The form edits a copy of the config it was opened with; a save closes it.
	// svelte-ignore state_referenced_locally
	let form = $state<VolumesForm>(formFromConfig(config));
	let options = $state<OptionItem[]>([]);
	// svelte-ignore state_referenced_locally
	let listState = $state<'loading' | 'ready' | 'failed'>(optionLoader ? 'loading' : 'failed');
	let tried = $state(false);
	let jsonMode = $state(false);
	let jsonText = $state('');
	let jsonError: string | null = $state(null);

	onMount(() => {
		if (!optionLoader) return;
		optionLoader('storage-classes').then(
			(got) => {
				options = got;
				form = withClusterClasses(form, got.map((o) => o.value));
				listState = 'ready';
			},
			() => (listState = 'failed')
		);
	});

	const optionOf = (name: string) => options.find((o) => o.value === name);
	const clientErrors = $derived(validateForm(form));
	const placed = $derived(placeServerError(serverError));
	const err = (key: string) => (tried ? clientErrors[key] : undefined) ?? placed.errors[key];
	const ticked = $derived(form.classes.filter((c) => c.on));
	const maxText = $derived(form.maxSize.trim() || DEFAULT_MAX_SIZE);

	function submit(e: Event) {
		e.preventDefault();
		tried = true;
		if (jsonMode) {
			const parsed = parseJson();
			if (parsed) onsave({ config: parsed });
			return;
		}
		if (Object.keys(clientErrors).length) return;
		onsave({ config: buildConfig(form) });
	}

	function parseJson(): Record<string, unknown> | null {
		try {
			const v = JSON.parse(jsonText);
			if (!v || typeof v !== 'object' || Array.isArray(v)) throw new Error('not an object');
			jsonError = null;
			return v as Record<string, unknown>;
		} catch {
			jsonError = 'This is not valid JSON for the settings: it must be an object such as {"enabled": true}.';
			return null;
		}
	}

	function toggleJson() {
		if (!jsonMode) {
			jsonText = JSON.stringify(buildConfig(form), null, 2);
			jsonError = null;
			jsonMode = true;
			return;
		}
		const parsed = parseJson();
		if (!parsed) return;
		form = withClusterClasses(formFromConfig(parsed), options.map((o) => o.value));
		jsonMode = false;
	}
</script>

{#snippet classPicker(key: 'repos' | 'sessions', label: string)}
	{@const id = `${idPrefix}-${key}-class`}
	{@const e = err(`${key}.class`)}
	<SettingsField
		{id}
		{label}
		error={e}
		help={listState === 'failed' ? "The cluster's classes could not be listed, so type the class name." : undefined}
	>
		{#snippet children(describedby)}
			{#if listState === 'ready'}
				<select {id} aria-invalid={e ? 'true' : undefined} aria-describedby={describedby} value={form[key].class} onchange={(ev) => (form[key].class = ev.currentTarget.value)}>
					<option value="">Platform default</option>
					{#if form[key].class && !optionOf(form[key].class)}<option value={form[key].class}>{form[key].class} (not in the cluster)</option>{/if}
					{#each options as o (o.value)}
						<option value={o.value} disabled={o.disabled && o.value !== form[key].class}>
							{o.value}{o.hint ? ` (${o.hint})` : ''}{o.isDefault ? ' - cluster default' : ''}{o.disabled ? ` - unavailable: ${o.reason}` : ''}
						</option>
					{/each}
				</select>
			{:else}
				<input {id} type="text" autocomplete="off" placeholder="longhorn" aria-invalid={e ? 'true' : undefined} aria-describedby={describedby} bind:value={form[key].class} />
			{/if}
		{/snippet}
	</SettingsField>
{/snippet}

{#snippet textField(id: string, label: string, key: string, value: string, set: (v: string) => void, placeholder: string, help: string, raw: string)}
	{@const e = err(key)}
	<SettingsField {id} {label} {raw} {help} error={e}>
		{#snippet children(describedby)}
			<input {id} type="text" autocomplete="off" {placeholder} aria-invalid={e ? 'true' : undefined} aria-describedby={describedby} {value} oninput={(ev) => set(ev.currentTarget.value)} />
		{/snippet}
	</SettingsField>
{/snippet}

<div class="volumes">
<SettingsForm label="Edit Volumes" onsubmit={submit} {busy} error={placed.rest} {oncancel}>
	<div class="head">
		<SettingsAction glyph="json" label={jsonMode ? 'Back to the form' : 'View as JSON'} pressed={jsonMode} onclick={toggleJson} />
	</div>

	{#if jsonMode}
		<SettingsField id="{idPrefix}-json" label="Settings as JSON" help="The same settings the form edits. Saving sends exactly this." error={jsonError}>
			{#snippet children(describedby)}
				<textarea id="{idPrefix}-json" rows="14" spellcheck="false" aria-invalid={jsonError ? 'true' : undefined} aria-describedby={describedby} bind:value={jsonText} oninput={() => (jsonError = null)}></textarea>
			{/snippet}
		</SettingsField>
		{#each Object.entries(placed.errors) as [k, m] (k)}<p class="error" role="alert">{m}</p>{/each}
	{:else}
		<fieldset>
			<legend>Built-in volumes</legend>
			<p class="meta">Every session gets these two volumes. A change applies to volumes made after the save; one that already exists is reused as it is.</p>
			<div class="group">
				<h4>Repository workspace <code class="raw">/repos</code></h4>
				<p class="meta">Where a session clones and builds its repositories. Each session has its own, and it can only be used by one node at a time.</p>
				{@render classPicker('repos', 'Storage class')}
				{@render textField(`${idPrefix}-repos-size`, 'Size', 'repos.size', form.repos.size, (v) => (form.repos.size = v), '10Gi', 'A whole number of bytes such as 10Gi. Blank uses the platform default.', 'builtin.repos.size')}
			</div>
			<div class="group">
				<h4>Project sessions volume <code class="raw">/sessions</code></h4>
				<p class="meta">Where a project keeps the agent's own state between its sessions.</p>
				{@render classPicker('sessions', 'Storage class')}
				{@render textField(`${idPrefix}-sessions-size`, 'Size', 'sessions.size', form.sessions.size, (v) => (form.sessions.size = v), '1Gi', 'A whole number of bytes such as 1Gi. Blank uses the platform default.', 'builtin.sessions.size')}
				<SettingsField id="{idPrefix}-sessions-mode" label="Access mode" raw="builtin.sessions.access_mode" error={err('sessions.access_mode')}>
					{#snippet children(describedby)}
						<select id="{idPrefix}-sessions-mode" aria-invalid={err('sessions.access_mode') ? 'true' : undefined} aria-describedby={describedby} value={form.sessions.accessMode} onchange={(ev) => (form.sessions.accessMode = ev.currentTarget.value)}>
							<option value="">Default (ReadWriteMany)</option>
							<option value="ReadWriteMany">ReadWriteMany: sessions on different nodes share it</option>
							<option value="ReadWriteOnce">ReadWriteOnce: one node at a time</option>
						</select>
					{/snippet}
				</SettingsField>
			</div>
			{@render textField(`${idPrefix}-max-size`, 'Largest built-in volume', 'max_size', form.maxSize, (v) => (form.maxSize = v), DEFAULT_MAX_SIZE, `The most any built-in volume may ask for. Blank means ${DEFAULT_MAX_SIZE}.`, 'builtin.max_size')}
		</fieldset>

		<fieldset>
			<legend>Project volumes</legend>
			<p class="meta">Extra named volumes a project adds itself on its Integrations page, mounted in its sessions at <code>/mnt/&lt;name&gt;</code>. They are separate from the built-in volumes above.</p>
			<label class="settings-check">
				<input type="checkbox" role="switch" aria-checked={form.enabled} checked={form.enabled} onchange={(ev) => (form.enabled = ev.currentTarget.checked)} />
				<span>Let projects add their own volumes</span>
				<code class="raw">enabled</code>
			</label>
			<p class="meta">{form.enabled ? 'On: projects can add volumes from the classes ticked below.' : 'Off: projects cannot add volumes. The settings below are kept.'}</p>

			{#if form.enabled}
				{#if ticked.length === 0}
					<p class="warn" role="status" data-testid="no-class-warning">
						No class is ticked, so the Add a volume picker on every project will be empty. Tick at least one class below.
					</p>
				{/if}
				<div class="classes" role="group" aria-label="Classes projects may use">
					<span class="label">Classes projects may use <code class="raw">classes</code></span>
					<p class="meta">Only classes the cluster has and the platform admits can be ticked. Smallest and largest are optional: blank means from 1Gi up to {maxText}.</p>
					{#if listState === 'loading'}<p class="meta" role="status">Loading the cluster's classes…</p>{/if}
					{#if listState === 'failed'}<p class="meta">The cluster's classes could not be listed. The classes already saved are shown.</p>{/if}
					<SettingsTable
						label="Storage classes"
						items={form.classes.map((c, i) => ({ c, i }))}
						key={(x) => x.c.name}
						empty={listState === 'ready' ? 'The cluster has no storage classes.' : 'No classes are saved yet.'}
					>
						{#snippet row({ c, i })}
							{@const o = optionOf(c.name)}
							{@const unavailable = (o?.disabled ?? false) && !c.on}
							{@const e = err(`class:${c.name}`)}
							<label class="settings-check">
								<input type="checkbox" checked={c.on} disabled={unavailable} onchange={(ev) => (form.classes[i].on = ev.currentTarget.checked)} />
								<span class="name">{c.name}</span>
							</label>
							{#if o?.hint}<span class="meta inline">{o.hint}</span>{/if}
							{#if o?.disabled}<span class="meta inline">Unavailable: {o.reason}</span>{:else if listState === 'ready' && !o}<span class="meta inline">Not in the cluster</span>{/if}
							{#if c.on}
								<input type="text" autocomplete="off" placeholder="Smallest, 1Gi" aria-label="Smallest volume of {c.name}" aria-invalid={e ? 'true' : undefined} bind:value={form.classes[i].smallest} />
								<input type="text" autocomplete="off" placeholder="Largest, {maxText}" aria-label="Largest volume of {c.name}" aria-invalid={e ? 'true' : undefined} bind:value={form.classes[i].largest} />
							{/if}
							{#if e}<p class="error row-error" role="alert">{e}</p>{/if}
						{/snippet}
					</SettingsTable>
					{#if err('classes')}<p class="error" role="alert">{err('classes')}</p>{/if}
				</div>
				{@render textField(`${idPrefix}-max-volumes`, 'Volumes per project', 'max_volumes', form.maxVolumes, (v) => (form.maxVolumes = v), String(DEFAULT_MAX_VOLUMES), `The most volumes one project may hold, removed ones whose data is kept included. Blank means ${DEFAULT_MAX_VOLUMES}.`, 'max_volumes')}
				{@render textField(`${idPrefix}-org-cap`, 'Total per organization', 'org_cap', form.orgCap, (v) => (form.orgCap = v), DEFAULT_ORG_CAP, `The total size of all an organization's project volumes, kept ones included. Blank means ${DEFAULT_ORG_CAP}.`, 'org_cap')}
			{/if}
		</fieldset>
	{/if}
</SettingsForm>
</div>

<style>
	.volumes {
		min-width: 0;
	}
	.volumes :global(.settings-form) {
		max-width: none;
	}
	fieldset {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
		margin: 0;
		padding: var(--space-s);
		border: var(--edge-width) solid var(--border);
		border-radius: var(--radius-xs);
	}
	legend {
		font-weight: var(--font-semibold);
		padding: 0 0.25rem;
	}
	h4 {
		margin: 0;
		font-size: inherit;
		font-weight: var(--font-semibold);
	}
	.group,
	.classes {
		display: grid;
		gap: var(--space-s);
		padding-top: var(--space-xs);
		min-width: 0;
	}
	.label {
		font-weight: var(--font-semibold);
	}
	.raw {
		color: var(--ink-dim);
		font-size: 0.85em;
		font-weight: normal;
	}
	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
	}
	.meta.inline {
		flex-basis: auto;
	}
	.error {
		margin: 0;
		color: var(--red);
		overflow-wrap: anywhere;
	}
	.warn {
		margin: 0;
		color: var(--tone-amber, var(--red));
		overflow-wrap: anywhere;
	}
	.classes input[type='text'] {
		width: 9rem;
	}
	.row-error {
		flex-basis: 100%;
	}
	.head {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
	}
	textarea {
		font-family: var(--font-mono, monospace);
		width: 100%;
	}
</style>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsField from '$lib/components/settings/SettingsField.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import OptionSelect from '$lib/components/OptionSelect.svelte';
	import type { OptionItem, OptionLoader } from '$lib/api/integrations';
	import {
		draftsOf,
		draftsToText,
		emptyDraft,
		fieldErrorsFrom,
		fieldsOf,
		initialValues,
		rowsFromDrafts,
		SchemaFormError,
		toBody,
		validateRowsText,
		type FormField,
		type RowDraft
	} from '$lib/integrationSchema';

	/**
	 * A settings form drawn from one integration level's JSON Schema (IMM-3025),
	 * shared by the organization's Integrations screen and the project's tab.
	 * Public values are prefilled from `config`; a secret input (a `writeOnly`
	 * property) is always empty, shows a "Stored" hint when `secretsSet` names it,
	 * and an empty one keeps the stored value; a `readOnly` property is shown, never
	 * an input. `onsave` gets the request body; the server validates it again.
	 *
	 * An object property of plain properties (or of objects of them) is a labelled
	 * fieldset of typed inputs; empty optional values are left out of the body.
	 * An array of objects is a row editor (add, remove, one input per item
	 * property) with a "view as JSON" toggle that is validated as you type. A
	 * property with `x-options` is a select fed by `optionLoader`; with no loader,
	 * or when it fails, it is a text input. Placeholders come from `examples`.
	 * `serverError` is the server's refusal text from the last save: the failures
	 * it places are shown under their field.
	 */
	let {
		schema,
		config = {},
		secretsSet = [],
		idPrefix,
		label,
		busy = false,
		submitLabel = 'Save',
		onsave,
		oncancel,
		optionLoader,
		serverError = null,
		children
	}: {
		schema: Record<string, unknown>;
		config?: Record<string, unknown>;
		secretsSet?: string[];
		idPrefix: string;
		label: string;
		busy?: boolean;
		submitLabel?: string;
		onsave: (body: { config: Record<string, unknown>; secrets?: Record<string, string> }) => void;
		oncancel?: () => void;
		optionLoader?: OptionLoader;
		serverError?: string | null;
		children?: Snippet;
	} = $props();

	const fields = $derived(fieldsOf(schema));
	// svelte-ignore state_referenced_locally
	let values = $state<Record<string, string | boolean>>(initialValues(fieldsOf(schema), config));
	let secrets = $state<Record<string, string>>({});
	let problem: string | null = $state(null);

	// The row editors' drafts, and which fields are showing their JSON instead.
	// svelte-ignore state_referenced_locally
	let drafts = $state<Record<string, RowDraft[]>>(
		Object.fromEntries(fieldsOf(schema).filter((f) => f.kind === 'rows').map((f) => [f.name, draftsOf(f.items ?? [], config?.[f.name])]))
	);
	let asJson = $state<Record<string, boolean>>({});
	let toggleProblem = $state<Record<string, string>>({});

	const isSet = (name: string) => secretsSet.includes(name);
	const serverErrors = $derived(fieldErrorsFrom(serverError, fields));
	const jsonProblem = (f: FormField) => (asJson[f.name] ? validateRowsText(f, String(values[f.name] ?? '')) : null);
	const fieldProblem = (f: FormField) => toggleProblem[f.name] ?? jsonProblem(f) ?? serverErrors[f.name] ?? null;

	// One load per source, shared by every row; `force` is the Retry button.
	const loaded = new Map<string, Promise<OptionItem[]>>();
	function optionsFor(source: string, force = false): Promise<OptionItem[]> {
		if (!optionLoader) return Promise.reject(new Error('no option source'));
		let p = loaded.get(source);
		if (!p || force) {
			p = optionLoader(source);
			loaded.set(source, p);
			p.catch(() => loaded.delete(source));
		}
		return p;
	}
	const loaderFor = (f: FormField) => (optionLoader && f.optionSource ? (force?: boolean) => optionsFor(f.optionSource as string, force) : undefined);

	function toggleJson(f: FormField) {
		delete toggleProblem[f.name];
		if (!asJson[f.name]) {
			try {
				values[f.name] = draftsToText(f, drafts[f.name] ?? []);
			} catch (err) {
				if (!(err instanceof SchemaFormError)) throw err;
				toggleProblem[f.name] = err.message;
				return;
			}
			asJson[f.name] = true;
			return;
		}
		const text = String(values[f.name] ?? '');
		const bad = validateRowsText(f, text);
		if (bad) {
			toggleProblem[f.name] = `Fix the JSON before going back to rows: ${bad}`;
			return;
		}
		drafts[f.name] = text.trim() === '' ? [] : draftsOf(f.items ?? [], JSON.parse(text));
		asJson[f.name] = false;
	}

	function submit() {
		problem = null;
		try {
			for (const f of fields) {
				if (f.kind !== 'rows') continue;
				if (asJson[f.name]) {
					const bad = validateRowsText(f, String(values[f.name] ?? ''));
					if (bad) throw new SchemaFormError(bad);
				} else {
					const rows = rowsFromDrafts(f, drafts[f.name] ?? []);
					// An optional list with no rows is left out, not sent as [].
					values[f.name] = rows.length === 0 && !f.required ? '' : JSON.stringify(rows);
				}
			}
			onsave(toBody(fields, values, secrets));
		} catch (err) {
			if (err instanceof SchemaFormError) problem = err.message;
			else throw err;
		}
	}
</script>

{#snippet control(f: FormField, id: string, get: () => string | boolean | undefined, set: (v: string | boolean) => void, error: string | null)}
	{#if f.kind === 'boolean'}
		<div class="settings-field">
			<label class="settings-check" for={id}>
				<input {id} type="checkbox" checked={get() === true} onchange={(e) => set(e.currentTarget.checked)} aria-describedby={f.description ? `${id}-help` : undefined} />
				<span>{f.label}</span>
			</label>
			{#if f.description}<p class="settings-help" id="{id}-help">{f.description}</p>{/if}
		</div>
	{:else}
		<SettingsField {id} label={f.kind === 'json' ? `${f.label} (JSON)` : f.label} help={f.description || undefined} {error}>
			{#snippet children(described)}
				{#if f.kind === 'select'}
					<select {id} required={f.required} value={String(get() ?? '')} onchange={(e) => set(e.currentTarget.value)} aria-invalid={error ? true : undefined} aria-describedby={described}>
						{#if !f.required}<option value="">Not set</option>{/if}
						{#each f.options as o (o)}<option value={o}>{o}</option>{/each}
					</select>
				{:else if f.kind === 'json'}
					<textarea {id} rows="4" autocomplete="off" value={String(get() ?? '')} oninput={(e) => set(e.currentTarget.value)} required={f.required} aria-describedby={described}></textarea>
				{:else if f.optionSource}
					<OptionSelect {id} value={String(get() ?? '')} load={loaderFor(f)} required={f.required} placeholder={f.examples[0] ?? ''} invalid={!!error} describedby={described} onchange={(v) => set(v)} />
				{:else}
					<input
						{id}
						type={f.kind === 'text' ? 'text' : 'number'}
						step={f.kind === 'integer' ? '1' : 'any'}
						autocomplete="off"
						value={String(get() ?? '')}
						oninput={(e) => set(e.currentTarget.value)}
						placeholder={f.examples[0] ?? ''}
						aria-invalid={error ? true : undefined}
						aria-describedby={described}
						required={f.required}
						maxlength={f.maxLength}
						min={f.minimum}
						max={f.maximum}
					/>
				{/if}
			{/snippet}
		</SettingsField>
	{/if}
{/snippet}

{#snippet node(f: FormField, path: string)}
	{@const nid = `${idPrefix}-${path.replaceAll('/', '-')}`}
	{#if f.kind === 'object'}
		<fieldset class="rows" aria-describedby={f.description ? `${nid}-note` : undefined}>
			<legend>{f.label}</legend>
			{#if f.description}<p class="settings-help" id="{nid}-note">{f.description}</p>{/if}
			{#each f.children ?? [] as c (c.name)}
				{@render node(c, `${path}/${c.name}`)}
			{/each}
		</fieldset>
	{:else}
		{@render control(f, nid, () => values[path], (v) => (values[path] = v), serverErrors[path] ?? null)}
	{/if}
{/snippet}

<SettingsForm {label} onsubmit={submit} {busy} {submitLabel} {oncancel} error={problem}>
	{#each fields as f (f.name)}
		{#if f.serverSet}
			<div class="settings-field">
				<span class="label">{f.label}</span>
				<p class="settings-help">
					{#if config[f.name] !== undefined && config[f.name] !== null && config[f.name] !== ''}<code>{String(config[f.name])}</code>{:else}Set by Huddle when the account is connected.{/if}
				</p>
			</div>
		{:else if f.secret}
			<SettingsField id="{idPrefix}-{f.name}" label={f.label} help={[f.description, isSet(f.name) ? 'A value is stored and is never shown.' : ''].filter(Boolean).join(' ') || undefined}>
				{#snippet children(described)}
					<input
						id="{idPrefix}-{f.name}"
						type="password"
						autocomplete="new-password"
						bind:value={secrets[f.name]}
						placeholder={isSet(f.name) ? 'Stored. Leave empty to keep it.' : ''}
						required={f.required && !isSet(f.name)}
						maxlength={f.maxLength}
						aria-describedby={described}
					/>
				{/snippet}
			</SettingsField>
		{:else if f.kind === 'object'}
			{@render node(f, f.name)}
		{:else if f.kind === 'rows'}
			<fieldset class="rows" aria-describedby={f.description ? `${idPrefix}-${f.name}-note` : undefined}>
				<legend>{f.label}</legend>
				{#if f.description}<p class="settings-help" id="{idPrefix}-{f.name}-note">{f.description}</p>{/if}
				{#if asJson[f.name]}
					<SettingsField id="{idPrefix}-{f.name}-json" label="{f.label} (JSON)">
						{#snippet children(described)}
							<textarea
								id="{idPrefix}-{f.name}-json"
								rows="8"
								autocomplete="off"
								spellcheck="false"
								bind:value={values[f.name] as string}
								aria-invalid={jsonProblem(f) ? true : undefined}
								aria-describedby={[`${idPrefix}-${f.name}-error`, described].filter(Boolean).join(' ')}
							></textarea>
						{/snippet}
					</SettingsField>
				{:else}
					{#each drafts[f.name] ?? [] as row, i (i)}
						<div class="row" role="group" aria-label="{f.label} row {i + 1}">
							{#each f.items ?? [] as it (it.name)}
								{@render control(it, `${idPrefix}-${f.name}-${i}-${it.name}`, () => row[it.name], (v) => (row[it.name] = v), null)}
							{/each}
							<div><SettingsAction glyph="remove" label="Remove" ariaLabel="Remove {f.label} row {i + 1}" onclick={() => drafts[f.name].splice(i, 1)} /></div>
						</div>
					{:else}
						<p class="settings-help">No rows yet.</p>
					{/each}
					<div>
						<SettingsAction glyph="add" label="Add row" ariaLabel="Add row to {f.label}" onclick={() => (drafts[f.name] = [...(drafts[f.name] ?? []), emptyDraft(f.items ?? [])])} />
					</div>
				{/if}
				<div>
					<SettingsAction
						glyph="edit"
						label={asJson[f.name] ? 'Back to rows' : 'View as JSON'}
						ariaLabel="{asJson[f.name] ? 'Back to rows' : 'View as JSON'} for {f.label}"
						pressed={asJson[f.name] === true}
						onclick={() => toggleJson(f)}
					/>
				</div>
				<p class="settings-field-error" id="{idPrefix}-{f.name}-error" role={toggleProblem[f.name] || jsonProblem(f) ? 'alert' : undefined}>{fieldProblem(f) ?? ''}</p>
			</fieldset>
		{:else}
			{@render control(f, `${idPrefix}-${f.name}`, () => values[f.name], (v) => (values[f.name] = v), fieldProblem(f))}
		{/if}
	{/each}
	{@render children?.()}
</SettingsForm>

<style>
	.label {
		font-weight: var(--font-semibold);
	}

	.rows {
		display: grid;
		gap: var(--space-s);
		margin: 0;
		padding: 0;
		border: 0;
		min-width: 0;
	}

	.rows legend {
		padding: 0;
		font-weight: var(--font-semibold);
	}

	.row {
		display: grid;
		gap: var(--space-xs);
		padding: var(--space-s);
		border: 1px solid var(--border);
		border-radius: var(--radius-m);
		min-width: 0;
	}

	.settings-help,
	.settings-field-error {
		margin: 0;
		font-size: var(--text-s);
		overflow-wrap: anywhere;
	}

	.settings-help {
		color: var(--ink-dim);
	}

	.settings-field-error {
		color: var(--red);
	}

	.settings-field-error:empty {
		display: none;
	}

	.settings-field {
		display: grid;
		gap: var(--space-xxs);
		min-width: 0;
	}
</style>

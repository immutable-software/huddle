<script lang="ts">
	import { onMount, tick } from 'svelte';
	import {
		ApiError,
		createHarnessImage,
		deleteHarnessImage,
		getResourceCeiling,
		listHarnessImageAudit,
		listHarnessCatalog,
		patchHarnessImage,
		problemText,
		setResourceCeiling,
		type HarnessImage,
		type InstanceAuditEvent,
		type PatchHarnessImageInput,
		updateHarnessImageToLatest
	} from '$lib/api';
	import SettingsTable from './settings/SettingsTable.svelte';
	import SettingsForm from './settings/SettingsForm.svelte';
	import SettingsField from './settings/SettingsField.svelte';
	import SettingsAction from './settings/SettingsAction.svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';

	/**
	 * The Admin's image catalog (IMM-2484, docs/harness-images.md): list, add
	 * (registry, name and tag, IMM-3113; description; an optional digest-pinned
	 * reference), edit, delete, and the
	 * catalog's audit. The stock image is listed first and labelled; its
	 * reference is the deploy's, so it cannot be changed here and it cannot be
	 * deleted. The API decides every rule: a 409 or 422 shows the server's
	 * reason (a delete refused because projects allow the image says how many).
	 */

	let images = $state<HarnessImage[]>([]);
	let audit = $state<InstanceAuditEvent[]>([]);
	let loading = $state(true);
	let listError = $state<string | null>(null);
	let auditError = $state<string | null>(null);
	let notice = $state<string | null>(null);
	/** A refused row action (update, delete): shown above the rows. */
	let actionError = $state<string | null>(null);
	/** A refused add, edit or ceiling save: shown in that form. */
	let addError = $state<string | null>(null);
	let editError = $state<string | null>(null);
	let ceilingSaveError = $state<string | null>(null);
	let busy = $state(false);

	// The registry a new image takes, and what its name starts with: the server's allowed prefix (IMM-3113).
	let defaultRegistry = $state('');
	let namePrefix = $state('');

	// The add form.
	let adding = $state(false);
	let registry = $state('');
	let name = $state('');
	let imageTag = $state('main');
	let description = $state('');
	let reference = $state('');
	// Optional pod resources (IMM-2619): empty is the driver's default.
	let memoryLimit = $state('');
	let memoryRequest = $state('');
	let cpuLimit = $state('');

	// The row being edited, and its fields.
	let editing = $state<HarnessImage | null>(null);
	let editRegistry = $state('');
	let editName = $state('');
	let editTag = $state('');
	let editDescription = $state('');
	let editReference = $state('');
	let editMemoryLimit = $state('');
	let editMemoryRequest = $state('');
	let editCpuLimit = $state('');

	// The ceiling on what a profile or a step may raise a pod's resources to (IMM-3094). Empty: no ceiling, and then an
	// override may not go above the image's own.
	let ceilingLimit = $state('');
	let ceilingRequest = $state('');
	let ceilingCpu = $state('');
	let ceilingError = $state<string | null>(null);

	let toDelete = $state<HarnessImage | null>(null);
	let noticeBox: HTMLElement | undefined = $state();

	function reason(e: unknown, what: string): string {
		if (e instanceof ApiError) {
			const text = problemText(e.problem);
			if (e.status === 403) return `${what} You do not have permission.`;
			return text ? `${what} ${text}` : `${what} The server refused that (${e.status}).`;
		}
		return `${what} Something went wrong. Please try again.`;
	}

	async function fail(msg: string) {
		actionError = msg;
	}

	async function loadAudit() {
		try {
			audit = await listHarnessImageAudit();
			auditError = null;
		} catch (e) {
			auditError = reason(e, 'Could not load the audit.');
		}
	}

	async function load() {
		try {
			const catalog = await listHarnessCatalog();
			images = catalog.images;
			defaultRegistry = catalog.default_registry ?? '';
			namePrefix = catalog.name_prefix ?? '';
			listError = null;
		} catch (e) {
			images = [];
			listError = reason(e, 'Could not load the image catalog.');
		}
		await loadAudit();
		loading = false;
	}

	async function loadCeiling() {
		try {
			const c = await getResourceCeiling();
			ceilingLimit = c.memory_limit;
			ceilingRequest = c.memory_request;
			ceilingCpu = c.cpu_limit;
			ceilingError = null;
		} catch (e) {
			ceilingError = reason(e, 'Could not load the resource ceiling.');
		}
	}

	async function saveCeiling(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		ceilingSaveError = null;
		notice = null;
		try {
			const c = await setResourceCeiling(undefined, { memory_limit: ceilingLimit.trim(), memory_request: ceilingRequest.trim(), cpu_limit: ceilingCpu.trim() });
			ceilingLimit = c.memory_limit;
			ceilingRequest = c.memory_request;
			ceilingCpu = c.cpu_limit;
			notice = 'Saved the profile and step resource ceiling. It applies to every launch from now on.';
		} catch (err) {
			ceilingSaveError = reason(err, 'The ceiling was not saved.');
		} finally {
			busy = false;
		}
	}

	// The ceiling loads on its own, so a slow or failed read never delays or hides the catalog forms.
	onMount(() => {
		void loadCeiling();
		void load();
	});

	/** How an image is named in a notice or a button: its name and tag (one repository can be in the catalog at several tags). */
	function title(img: HarnessImage): string {
		return img.builtin || img.tag === '' ? img.name : `${img.name}:${img.tag}`;
	}

	/** Open the add form with the registry prefilled and the tag at main. */
	function startAdd() {
		registry = defaultRegistry;
		imageTag = 'main';
		addError = null;
		adding = true;
	}

	const canAdd = $derived(name.trim() !== '' && imageTag.trim() !== '' && !busy);

	async function add(e: SubmitEvent) {
		e.preventDefault();
		if (!canAdd) return;
		busy = true;
		addError = null;
		notice = null;
		try {
			const img = await createHarnessImage(undefined, {
				...(registry.trim() !== '' ? { registry: registry.trim() } : {}),
				name: name.trim(),
				tag: imageTag.trim(),
				...(reference.trim() !== '' ? { reference: reference.trim() } : {}),
				...(description.trim() !== '' ? { description: description.trim() } : {}),
				...(memoryLimit.trim() !== '' ? { memory_limit: memoryLimit.trim() } : {}),
				...(memoryRequest.trim() !== '' ? { memory_request: memoryRequest.trim() } : {}),
				...(cpuLimit.trim() !== '' ? { cpu_limit: cpuLimit.trim() } : {})
			});
			notice = `Added ${title(img)}. Project managers can now allow it on their projects.`;
			registry = '';
			name = '';
			imageTag = 'main';
			description = '';
			reference = '';
			memoryLimit = '';
			memoryRequest = '';
			cpuLimit = '';
			adding = false;
			await load();
		} catch (err) {
			addError = reason(err, 'The image was not added.');
		} finally {
			busy = false;
		}
	}

	function startEdit(img: HarnessImage) {
		editing = img;
		editRegistry = img.registry;
		editName = img.name;
		editTag = img.tag;
		editDescription = img.description;
		editReference = img.reference;
		editMemoryLimit = img.memory_limit;
		editMemoryRequest = img.memory_request;
		editCpuLimit = img.cpu_limit;
		editError = null;
		actionError = null;
		notice = null;
	}

	/** Only the fields that changed are sent; the stock image's reference never is. */
	const patch = $derived.by<PatchHarnessImageInput>(() => {
		const p: PatchHarnessImageInput = {};
		if (!editing) return p;
		if (!editing.builtin && editRegistry.trim() !== editing.registry) p.registry = editRegistry.trim();
		if (editName.trim() !== editing.name) p.name = editName.trim();
		if (!editing.builtin && editTag.trim() !== editing.tag) p.tag = editTag.trim();
		if (editDescription.trim() !== editing.description) p.description = editDescription.trim();
		if (!editing.builtin && editReference.trim() !== editing.reference) p.reference = editReference.trim();
		// An empty field returns to the default, which the API reads from an empty string.
		if (editMemoryLimit.trim() !== editing.memory_limit) p.memory_limit = editMemoryLimit.trim();
		if (editMemoryRequest.trim() !== editing.memory_request) p.memory_request = editMemoryRequest.trim();
		if (editCpuLimit.trim() !== editing.cpu_limit) p.cpu_limit = editCpuLimit.trim();
		return p;
	});

	/** The resources an image overrides, for its row; null when it keeps every default. */
	function resourcesOf(img: HarnessImage): string | null {
		const parts = [
			img.memory_limit && `memory ${img.memory_limit}`,
			img.memory_request && `memory request ${img.memory_request}`,
			img.cpu_limit && `cpu ${img.cpu_limit}`
		].filter(Boolean);
		return parts.length > 0 ? parts.join(', ') : null;
	}

	async function saveEdit(e: SubmitEvent) {
		e.preventDefault();
		const target = editing;
		if (!target || busy || Object.keys(patch).length === 0) return;
		busy = true;
		editError = null;
		notice = null;
		try {
			const img = await patchHarnessImage(undefined, target.id, patch);
			notice = `Saved ${title(img)}.${patch.reference ? ' Each project’s next launch with it runs the new reference; running sessions keep theirs.' : ''}${patch.memory_limit !== undefined || patch.memory_request !== undefined || patch.cpu_limit !== undefined ? ' New resources apply from each session’s next launch.' : ''}`;
			editing = null;
			await load();
		} catch (err) {
			editError = reason(err, `${title(target)} was not saved.`);
		} finally {
			busy = false;
		}
	}

	/** Move the image to its tag's current digest (IMM-3109). Nothing else follows a tag. */
	async function updateToLatest(img: HarnessImage) {
		if (busy) return;
		busy = true;
		actionError = null;
		notice = null;
		try {
			const next = await updateHarnessImageToLatest(undefined, img.id);
			notice = `Updated ${title(next)} to its latest build. Each project’s next launch with it runs the new reference; running sessions keep theirs.`;
			await load();
		} catch (err) {
			await fail(reason(err, `${title(img)} was not updated.`));
		} finally {
			busy = false;
		}
	}

	function askDelete(img: HarnessImage) {
		toDelete = img;
		actionError = null;
		notice = null;
	}

	/** Close without deleting; the dialog returns focus to the row's Delete button. */
	function cancelDelete() {
		if (busy) return;
		toDelete = null;
	}

	async function confirmDelete() {
		const target = toDelete;
		if (!target || busy) return;
		busy = true;
		actionError = null;
		try {
			await deleteHarnessImage(undefined, target.id);
			toDelete = null;
			notice = `Deleted ${title(target)}. Sessions that ran it can no longer be resumed.`;
			await load();
			// Its row is gone: the confirmation takes focus, so the keyboard is not left on nothing.
			await tick();
			noticeBox?.focus();
		} catch (err) {
			toDelete = null;
			await fail(reason(err, `${title(target)} was not deleted.`));
		} finally {
			busy = false;
		}
	}

	const when = (iso: string) => iso.slice(0, 16).replace('T', ' ');
</script>

{#snippet resourceFields(idp: string, lim: string, req: string, cpu: string, setLim: (v: string) => void, setReq: (v: string) => void, setCpu: (v: string) => void, empty: string, help: string)}
	<SettingsField id="{idp}-memory-limit" label="Memory limit" {help}>
		{#snippet children(describedby)}
			<input id="{idp}-memory-limit" type="text" value={lim} oninput={(e) => setLim(e.currentTarget.value)} disabled={busy} placeholder={empty || '2Gi'} aria-describedby={describedby} autocomplete="off" autocapitalize="off" spellcheck="false" />
		{/snippet}
	</SettingsField>
	<SettingsField id="{idp}-memory-request" label="Memory request">
		{#snippet children(describedby)}
			<input id="{idp}-memory-request" type="text" value={req} oninput={(e) => setReq(e.currentTarget.value)} disabled={busy} placeholder={empty || '512Mi'} aria-describedby={describedby} autocomplete="off" autocapitalize="off" spellcheck="false" />
		{/snippet}
	</SettingsField>
	<SettingsField id="{idp}-cpu-limit" label="CPU limit">
		{#snippet children(describedby)}
			<input id="{idp}-cpu-limit" type="text" value={cpu} oninput={(e) => setCpu(e.currentTarget.value)} disabled={busy} placeholder={empty || '2'} aria-describedby={describedby} autocomplete="off" autocapitalize="off" spellcheck="false" />
		{/snippet}
	</SettingsField>
{/snippet}

<div class="images">
	<p class="lede">
		The agent images projects may choose from. An image is a registry, a name (its repository) and a tag, under the
		registry prefix this server allows; its reference is a digest (<code>@sha256:</code>) that only Update to latest or an edit moves. Each project’s managers choose which of these it allows.
	</p>

	{#if notice}<p class="notice" role="status" tabindex="-1" bind:this={noticeBox}>{notice}</p>{/if}

	{#if loading}
		<p role="status">Loading images…</p>
	{:else if listError}
		<p class="error" role="alert">{listError}</p>
	{:else}
		{#if adding}
			<SettingsForm label="Add an image" onsubmit={add} {busy} submitLabel="Add image" busyLabel="Adding…" submitGlyph="add" submitDisabled={!canAdd} oncancel={() => (adding = false)} error={addError}>
				<h3>Add an image</h3>
				<SettingsField id="image-add-registry" label="Registry">
					{#snippet children(describedby)}
						<input id="image-add-registry" type="text" bind:value={registry} maxlength="128" disabled={busy} autocomplete="off" autocapitalize="off" spellcheck="false" placeholder={defaultRegistry || 'registry host'} aria-describedby={describedby} />
					{/snippet}
				</SettingsField>
				<SettingsField id="image-add-name" label="Name">
					{#snippet help()}The name is the repository in the registry, such as <code>{namePrefix || 'huddle-go-harness-'}ops</code>; the tag, such as <code>main</code>, must exist there. Launches always use the reference below, so the image stays on its digest until you press Update to latest.{/snippet}
					{#snippet children(describedby)}
						<input id="image-add-name" type="text" bind:value={name} maxlength="64" disabled={busy} autocomplete="off" autocapitalize="off" spellcheck="false" placeholder={`${namePrefix || 'huddle-go-harness-'}ops`} aria-describedby={describedby} />
					{/snippet}
				</SettingsField>
				<SettingsField id="image-add-tag" label="Tag">
					{#snippet children(describedby)}
						<input id="image-add-tag" type="text" bind:value={imageTag} maxlength="128" disabled={busy} autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="main" aria-describedby={describedby} />
					{/snippet}
				</SettingsField>
				<SettingsField id="image-add-description" label="Description (optional)">
					{#snippet children(describedby)}
						<textarea id="image-add-description" bind:value={description} maxlength="500" rows="2" disabled={busy} aria-describedby={describedby}></textarea>
					{/snippet}
				</SettingsField>
				<SettingsField id="image-add-reference" label="Reference (optional)" help="Digest-pinned, in the repository registry/name. Leave it empty to start at the tag’s current digest.">
					{#snippet children(describedby)}
						<input id="image-add-reference" type="text" bind:value={reference} disabled={busy} autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="empty: the tag’s current digest" aria-describedby={describedby} />
					{/snippet}
				</SettingsField>
				<fieldset>
					<legend>Pod resources (optional; empty is the default)</legend>
					{@render resourceFields('image-add', memoryLimit, memoryRequest, cpuLimit, (v) => (memoryLimit = v), (v) => (memoryRequest = v), (v) => (cpuLimit = v), '', 'At most 8Gi memory and 4 CPU.')}
				</fieldset>
			</SettingsForm>
		{:else}
			<div><SettingsAction glyph="add" label="Add an image" disabled={busy} onclick={startAdd} /></div>
		{/if}

		<SettingsTable label="Images" items={images} key={(i) => i.id} {actionError} empty="No images yet.">
			{#snippet row(img)}
				{#if editing?.id === img.id}
					<SettingsForm
						label="Edit {title(img)}"
						onsubmit={saveEdit}
						{busy}
						oncancel={() => (editing = null)}
						submitDisabled={Object.keys(patch).length === 0 || editName.trim() === '' || (!img.builtin && img.tag !== '' && editTag.trim() === '')}
						error={editError}
					>
						{#if img.builtin}
							<SettingsField id="image-edit-name" label="Name">
								{#snippet children(describedby)}
									<input id="image-edit-name" type="text" bind:value={editName} maxlength="64" disabled={busy} autocomplete="off" aria-describedby={describedby} />
								{/snippet}
							</SettingsField>
						{:else}
							<SettingsField id="image-edit-registry" label="Registry">
								{#snippet children(describedby)}
									<input id="image-edit-registry" type="text" bind:value={editRegistry} maxlength="128" disabled={busy} autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={describedby} />
								{/snippet}
							</SettingsField>
							<SettingsField id="image-edit-name" label="Name">
								{#snippet children(describedby)}
									<input id="image-edit-name" type="text" bind:value={editName} maxlength="64" disabled={busy} autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={describedby} />
								{/snippet}
							</SettingsField>
							<SettingsField id="image-edit-tag" label="Tag">
								{#snippet children(describedby)}
									<input id="image-edit-tag" type="text" bind:value={editTag} maxlength="128" disabled={busy} autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={describedby} />
								{/snippet}
							</SettingsField>
						{/if}
						<SettingsField id="image-edit-description" label="Description">
							{#snippet children(describedby)}
								<textarea id="image-edit-description" bind:value={editDescription} maxlength="500" rows="2" disabled={busy} aria-describedby={describedby}></textarea>
							{/snippet}
						</SettingsField>
						<SettingsField id="image-edit-reference" label="Reference" help={img.builtin ? 'The stock image runs the deploy’s harness; its reference cannot be changed here.' : undefined}>
							{#snippet children(describedby)}
								<input id="image-edit-reference" type="text" bind:value={editReference} disabled={busy || img.builtin} autocomplete="off" autocapitalize="off" spellcheck="false" aria-describedby={describedby} />
							{/snippet}
						</SettingsField>
						<fieldset>
							<legend>Pod resources (optional; empty is the default)</legend>
							{@render resourceFields('image-edit', editMemoryLimit, editMemoryRequest, editCpuLimit, (v) => (editMemoryLimit = v), (v) => (editMemoryRequest = v), (v) => (editCpuLimit = v), '', 'At most 8Gi memory and 4 CPU.')}
						</fieldset>
					</SettingsForm>
				{:else}
					<span class="name">{img.name}</span>
					{#if img.builtin}<span class="badge">Stock</span>{:else if img.tag}<span class="badge" title="Tag">{img.tag}</span>{/if}
					{#if img.registry}<span class="meta">Registry <code>{img.registry}</code></span>{/if}
					{#if img.description}<span class="meta">{img.description}</span>{/if}
					<code class="ref">{img.reference}</code>
					{#if img.update_available}
						<span class="meta update">Newer build available: <code class="ref">{img.latest_reference}</code></span>
					{/if}
					{#if resourcesOf(img)}<span class="meta">Pod resources: {resourcesOf(img)}</span>{/if}
				{/if}
			{/snippet}
			{#snippet actions(img)}
				{#if editing?.id !== img.id}
					{#if img.update_available}
						<SettingsAction variant="primary" glyph="resend" label="Update to latest" ariaLabel="Update {title(img)} to latest" disabled={busy} onclick={() => updateToLatest(img)} />
					{/if}
					<SettingsAction glyph="edit" label="Edit" ariaLabel="Edit {title(img)}" disabled={busy} onclick={() => startEdit(img)} />
					{#if !img.builtin}
						<SettingsAction variant="danger" glyph="remove" label="Delete" ariaLabel="Delete {title(img)}" disabled={busy} onclick={() => askDelete(img)} />
					{/if}
				{/if}
			{/snippet}
		</SettingsTable>

		{#if toDelete}
			<ConfirmDialog
				title="Delete “{title(toDelete)}”?"
				confirmLabel="Delete image"
				busyLabel="Deleting…"
				{busy}
				restoreFocus={() => noticeBox}
				oncancel={cancelDelete}
				onconfirm={confirmDelete}
			>
				<p>Sessions that ran it cannot be resumed afterwards. An image a project still allows cannot be deleted: its managers remove it first.</p>
			</ConfirmDialog>
		{/if}

		<h3>Profile and step resource ceiling</h3>
		{#if ceilingError}
			<p class="error" role="alert">{ceilingError}</p>
		{:else}
			<SettingsForm label="Profile and step resource ceiling" onsubmit={saveCeiling} {busy} submitLabel="Save ceiling" error={ceilingSaveError}>
				<p class="meta">
					The most a profile or a workflow step may raise a pod’s resources to. Project Managers, Org Admins and Workflow Managers set profiles and steps, and anyone who can dispatch or run a workflow launches them, so this keeps one tenant from taking the shared quota. Empty means no ceiling: a profile or step may lower a field but not go above the image’s own. A launch clamps anything above it.
				</p>
				{@render resourceFields('image-ceiling', ceilingLimit, ceilingRequest, ceilingCpu, (v) => (ceilingLimit = v), (v) => (ceilingRequest = v), (v) => (ceilingCpu = v), 'no ceiling', 'At most 8Gi memory and 4 CPU.')}
			</SettingsForm>
		{/if}

		<h3>Changes</h3>
		<SettingsTable label="Catalog changes" items={audit} key={(ev) => String(ev.id)} error={auditError} empty="No changes yet.">
			{#snippet row(ev)}
				<span class="meta"><time datetime={ev.at}>{when(ev.at)}</time> {ev.actor}</span>
				<span><strong>{ev.action}</strong> {ev.subject}</span>
				{#if ev.detail}<code class="ref">{ev.detail}</code>{/if}
			{/snippet}
		</SettingsTable>
	{/if}
</div>

<style>
	.images {
		display: grid;
		gap: var(--space-m);
		min-width: 0;
		max-width: 52rem;
	}

	.lede,
	.meta {
		margin: 0;
		color: var(--ink-dim);
	}

	.meta {
		font-size: var(--text-s);
	}

	.error {
		margin: 0;
		color: var(--red);
	}

	.notice {
		margin: 0;
		color: var(--tone-green);
	}

	h3 {
		margin: var(--space-s) 0 0;
		font-size: 1rem;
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

	.ref {
		flex-basis: 100%;
		font-family: var(--font-mono);
		font-size: var(--text-s);
		overflow-wrap: anywhere;
		word-break: break-all;
	}

	.badge {
		font-size: var(--text-s);
		padding: 0 var(--space-xs);
		border: var(--edge-control) solid var(--border);
		border-radius: var(--radius-s);
	}

	[tabindex='-1']:focus-visible {
		outline: 2px solid var(--tone-blue);
		outline-offset: 2px;
	}
</style>

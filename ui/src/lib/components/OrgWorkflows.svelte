<script lang="ts">
	import SettingsTable from '$lib/components/settings/SettingsTable.svelte';
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsField from '$lib/components/settings/SettingsField.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { onMount, tick } from 'svelte';
	import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
	import { workflowsRegistry, workflowErrorText, WORKFLOW_YAML_MAX_BYTES, type Workflow } from '$lib/api/workflows';
	import { ApiError, problemText, type Problem } from '$lib/api';
	import { goto } from '$app/navigation';

	/**
	 * An organization's workflows (IMM-2028, epic IMM-1997): the list, and for
	 * whoever may write, add, rename, re-describe and delete. A workflow is a
	 * name and a description here; its steps and links are edited on the
	 * workflow's own page (IMM-2029, IMM-2030), which each name links to.
	 *
	 * Reading is Workflows: Read and the controls show only with `canManage`
	 * (Workflows: Create, Patch and Delete). /me only decides what to show: the
	 * API decides, so a 403, a 409 (name taken) and a 422 are shown as it words
	 * them.
	 *
	 * Import (IMM-3083) picks a .yaml or .yml file and creates a new workflow
	 * from it, then opens that workflow. A file over 1 MiB is refused in the
	 * browser before it is sent; a 400 lists each problem with its path.
	 */
	let {
		orgID,
		hrefFor,
		canManage = false
	}: {
		orgID: string;
		/** The UI path of one workflow's own page. */
		hrefFor: (workflowID: string) => string;
		canManage?: boolean;
	} = $props();

	const reg = $derived(workflowsRegistry(orgID));

	let workflows: Workflow[] = $state([]);
	let loading = $state(true);
	let listError: string | null = $state(null);
	let actionError: string | null = $state(null);
	let notice: string | null = $state(null);
	let busy = $state(false);
	let confirm: Workflow | null = $state(null);

	// Import (IMM-3083): the file input is hidden behind the Import button.
	let fileEl: HTMLInputElement | undefined = $state();
	let importing = $state(false);
	let importError: string | null = $state(null);
	let importProblems: { location: string; message: string }[] = $state([]);

	// null: the form is closed; id null: a new workflow.
	let form: { id: string | null } | null = $state(null);
	let name = $state('');
	let description = $state('');
	let formError: string | null = $state(null);
	let formEl: HTMLDivElement | undefined = $state();

	async function load() {
		loading = true;
		listError = null;
		try {
			workflows = await reg.list();
		} catch (e) {
			workflows = [];
			listError =
				e instanceof ApiError && e.status === 403
					? 'You do not have permission to see this organization’s workflows.'
					: 'Could not load the workflows. Please try again.';
		} finally {
			loading = false;
		}
	}

	onMount(load);

	function clearMessages() {
		actionError = null;
		notice = null;
	}

	async function open(w: Workflow | null) {
		clearMessages();
		formError = null;
		name = w?.name ?? '';
		description = w?.description ?? '';
		form = { id: w?.id ?? null };
		await tick();
		formEl?.scrollIntoView?.({ block: 'nearest' });
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (!form) return;
		clearMessages();
		formError = null;
		if (name.trim() === '') {
			formError = 'Give the workflow a name.';
			return;
		}
		const id = form.id;
		busy = true;
		try {
			const saved = id === null ? await reg.create({ name: name.trim(), description }) : await reg.patch(id, { name: name.trim(), description });
			form = null;
			notice = id === null ? `${saved.name} added.` : `${saved.name} saved.`;
			await load();
		} catch (e) {
			formError = workflowErrorText(e, id === null ? 'add' : 'change');
			if (e instanceof ApiError && e.status === 404) {
				form = null;
				await load();
			}
		} finally {
			busy = false;
		}
	}

	/** The per-field problems of a 400 (ErrorModel.errors), as location and message. */
	function problemsOf(problem: Problem | undefined): { location: string; message: string }[] {
		return ((problem?.errors ?? []) as { location?: string; message?: string }[]).map((x) => ({
			location: x.location ?? 'body',
			message: x.message ?? 'is not valid'
		}));
	}

	async function importFile(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		// Clear the choice, so picking the same file again still fires a change.
		input.value = '';
		clearMessages();
		importProblems = [];
		if (!file) return;
		if (!/\.ya?ml$/i.test(file.name)) {
			importError = 'Choose a .yaml or .yml file.';
			return;
		}
		if (file.size > WORKFLOW_YAML_MAX_BYTES) {
			importError = `${file.name} is over 1 MiB, so it was not sent. A workflow file is at most 1 MiB.`;
			return;
		}
		importing = true;
		try {
			const saved = await reg.importYaml(await file.text());
			await goto(hrefFor(saved.id));
		} catch (e) {
			if (e instanceof ApiError && e.status === 400) {
				importProblems = problemsOf(e.problem);
				const n = importProblems.length;
				importError =
					n > 0
						? `${file.name} was not imported: ${n} ${n === 1 ? 'problem' : 'problems'} found. Nothing was written.`
						: problemText(e.problem) || `${file.name} was not imported. Nothing was written.`;
			} else {
				importError = workflowErrorText(e, 'add');
			}
		} finally {
			importing = false;
		}
	}

	async function remove(w: Workflow) {
		busy = true;
		clearMessages();
		try {
			await reg.remove(w.id);
			confirm = null;
			if (form?.id === w.id) form = null;
			notice = `${w.name} deleted.`;
			await load();
		} catch (e) {
			confirm = null;
			actionError = workflowErrorText(e, 'delete');
			if (e instanceof ApiError && e.status === 404) await load();
		} finally {
			busy = false;
		}
	}
</script>

<section class="workflows" aria-labelledby="workflows-heading">
	<h2 id="workflows-heading">Workflows</h2>
	<p class="lede">
		A workflow is a graph of steps that sends one prompt each and branches on the answers. Workflows belong to the organization; its
		projects run them. Open a workflow to build its steps.
	</p>

	{#if notice}
		<p class="notice" role="status">{notice}</p>
	{/if}

	{#if loading}
		<p role="status">Loading workflows…</p>
	{:else}
		<SettingsTable label="Workflows" items={workflows} key={(w) => w.id} empty="No workflows yet." error={listError} {actionError}>
			{#snippet row(w)}
				<a class="name" href={hrefFor(w.id)}>{w.name}</a>
				{#if w.description}<span class="meta">{w.description}</span>{/if}
			{/snippet}
			{#snippet actions(w)}
				{#if canManage}
					<SettingsAction glyph="edit" label="Edit" ariaLabel="Edit {w.name}" disabled={busy} onclick={() => open(w)} />
					<SettingsAction variant="danger" glyph="remove" label="Delete" ariaLabel="Delete {w.name}" disabled={busy} onclick={() => ((confirm = w), clearMessages())} />
				{/if}
			{/snippet}
		</SettingsTable>
	{/if}

	{#if confirm}
		<!-- A fixed dialog over the page, so it is on screen wherever the button that opened it sits (IMM-2803). -->
		<ConfirmDialog
			title="Delete {confirm.name}?"
			confirmLabel="Delete"
			busyLabel="Deleting…"
			{busy}
			oncancel={() => (confirm = null)}
			onconfirm={() => confirm && remove(confirm)}
		>
			<p>The workflow is removed, with its steps and links once they exist.</p>
		</ConfirmDialog>
	{/if}

	{#if canManage}
		{#if form === null}
			<div class="form-actions">
				<SettingsAction variant="primary" glyph="add" label="Add a workflow" disabled={busy || importing} onclick={() => open(null)} />
				<SettingsAction glyph="import" label={importing ? 'Importing…' : 'Import a workflow'} disabled={busy || importing} onclick={() => fileEl?.click()} />
				<input
					bind:this={fileEl}
					type="file"
					accept=".yaml,.yml,application/yaml"
					hidden
					aria-label="Workflow YAML file"
					onchange={importFile}
				/>
			</div>
			{#if importError}
				<p class="error" role="alert">{importError}</p>
			{/if}
			{#if importProblems.length > 0}
				<ul class="problems" aria-label="Problems in the file">
					{#each importProblems as p, i (i)}
						<li><code>{p.location}</code>: {p.message}</li>
					{/each}
				</ul>
			{/if}
		{:else}
			<div class="set" bind:this={formEl}>
				<h3>{form.id === null ? 'Add a workflow' : `Edit ${name}`}</h3>
				<SettingsForm
					label={form.id === null ? 'Add a workflow' : 'Edit a workflow'}
					onsubmit={save}
					{busy}
					submitLabel={form.id === null ? 'Add workflow' : 'Save workflow'}
					submitGlyph={form.id === null ? 'add' : 'save'}
					error={formError}
					oncancel={() => ((form = null), (formError = null))}
					novalidate
				>
					<SettingsField id="workflow-name" label="Name" help="Up to 100 characters. Unique in the organization, ignoring case.">
						{#snippet children(described)}
							<input id="workflow-name" type="text" bind:value={name} disabled={busy} maxlength="100" autocomplete="off" aria-describedby={described} />
						{/snippet}
					</SettingsField>
					<SettingsField id="workflow-description" label="Description">
						{#snippet children(described)}
							<textarea id="workflow-description" rows="3" bind:value={description} disabled={busy} maxlength="2000" aria-describedby={described}></textarea>
						{/snippet}
					</SettingsField>
				</SettingsForm>
			</div>
		{/if}
	{/if}
</section>

<style>
	.workflows {
		display: grid;
		gap: var(--space-s);
		margin-top: var(--space-l);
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

	.problems {
		margin: 0;
		padding-left: 1.25rem;
		display: grid;
		gap: var(--space-xs);
		overflow-wrap: anywhere;
	}

	.notice {
		margin: 0;
	}

	.form-actions {
		display: flex;
		align-items: center;
		gap: var(--space-s);
		flex-wrap: wrap;
	}

	.set {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
	}

	.set h3 {
		margin: 0;
	}

	textarea {
		font: inherit;
		resize: vertical;
	}
</style>

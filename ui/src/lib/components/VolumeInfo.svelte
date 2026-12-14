<script lang="ts">
	import FileDialog from './FileDialog.svelte';
	import StorageTable from './StorageTable.svelte';
	import { createApiClient } from '$lib/api';
	import { getProjectStorage, getSessionStorage, storageErrorText, type FilesVolume, type StorageClaim } from '$lib/api/storage';
	import { onMount } from 'svelte';

	/**
	 * What the Storage table shows for one volume of the file browser (IMM-3315), in a dialog, plus whether the volume
	 * is read-only. The claims are read when it opens: the session's (with a session) or the project's, and the volume's
	 * is the one named for it (the project files volume is the claim whose role is files; an extra volume's claim ends in its name).
	 */
	let {
		projectID,
		sessionID = '',
		organization,
		volume,
		onclose
	}: { projectID: string; sessionID?: string; organization?: string; volume: FilesVolume; onclose: () => void } = $props();

	let claims = $state<StorageClaim[] | null>(null);
	let error = $state('');

	const mine = $derived(claims?.find((c) => (volume.default ? c.role === 'files' : c.role === 'volume' && (c.name === volume.name || c.name.endsWith(`-vol-${volume.name}`)))));

	async function load() {
		error = '';
		claims = null;
		try {
			const client = createApiClient({ organization });
			claims = sessionID ? await getSessionStorage(client, projectID, sessionID) : await getProjectStorage(client, projectID);
		} catch (e) {
			error = storageErrorText(e);
		}
	}

	onMount(() => {
		void load();
	});
</script>

<FileDialog title={`Volume ${volume.name}`} {onclose} wide>
	<div class="info" data-testid="volume-info">
		<p class="readonly" data-readonly={volume.read_only}>Read-only: <strong>{volume.read_only ? 'yes' : 'no'}</strong></p>
		{#if volume.read_only}<p class="calm">Files cannot be uploaded, created, renamed, moved or deleted here.</p>{/if}
		{#if !volume.browsable}<p class="calm">Not browsable: {volume.reason}</p>{/if}
		{#if error !== ''}
			<p role="alert" class="error">{error}</p>
			<button type="button" class="button" onclick={load}>Retry</button>
		{:else if claims === null}
			<p role="status">Reading storage…</p>
		{:else if mine}
			<StorageTable claims={[mine]} caption={`Storage of the volume ${volume.name}`} />
		{:else}
			<p class="calm">No storage details were found for this volume.</p>
			<dl>
				<dt>Class</dt><dd>{volume.class || 'default'}</dd>
				<dt>Access</dt><dd>{volume.access_modes.join(', ') || '-'}</dd>
				<dt>Size</dt><dd>{volume.size || '-'}</dd>
			</dl>
		{/if}
		<div class="actions">
			<button type="button" class="button" data-autofocus onclick={onclose}>Close</button>
		</div>
	</div>
</FileDialog>

<style>
	.info {
		display: grid;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}

	p {
		margin: 0;
	}

	.calm {
		color: var(--ink-dim);
	}

	.error {
		color: var(--red);
	}

	dl {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		gap: var(--space-xs, 0.25rem) var(--space-s, 0.5rem);
		margin: 0;
	}

	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.actions {
		display: flex;
		justify-content: flex-end;
	}

	.actions .button {
		min-height: var(--control-h);
	}
</style>

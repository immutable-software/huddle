<script lang="ts">
	import SettingsTable, { type SettingsColumn } from '$lib/components/settings/SettingsTable.svelte';
	import type { StorageClaim } from '$lib/api/storage';

	/**
	 * The claims of the storage view as a table (IMM-3153): one row per claim with its role, class, access modes,
	 * size, phase, the node its volume is pinned to and the pods that mount it. Read-only. `compact` drops the access
	 * mode column for the session's narrow panel.
	 */
	let { claims, caption, compact = false }: { claims: StorageClaim[]; caption: string; compact?: boolean } = $props();

	const ROLE: Record<string, string> = { files: 'Project files', sessions: 'Project sessions', repos: 'Session repositories', volume: 'Volume' };
	const roleLabel = (c: StorageClaim) => ROLE[c.role] ?? c.role;
	const pin = (c: StorageClaim) => (!c.node_pin_known ? 'Unknown' : !c.node_pin?.length ? 'Not node-local' : c.node_pin.join(', '));
	const modes = (c: StorageClaim) => (c.access_modes ?? []).join(', ') || '-';
	const columns = $derived<SettingsColumn<StorageClaim>[]>([
		{ key: 'volume', label: 'Volume' },
		{ key: 'class', label: 'Class' },
		...(compact ? [] : [{ key: 'access', label: 'Access' }]),
		{ key: 'size', label: 'Size' },
		{ key: 'state', label: 'State' },
		{ key: 'node', label: 'Node' },
		{ key: 'mounted', label: 'Mounted by' }
	]);
</script>

<div class="storage" class:compact>
	<SettingsTable label={caption} items={claims} key={(c) => c.name} {columns} empty="No storage yet.">
		{#snippet cell(c, col)}
			{#if col.key === 'volume'}
				<span class="name">{roleLabel(c)}</span>
				<span class="meta">{c.name}</span>
			{:else if col.key === 'class'}{c.storage_class || 'default'}
			{:else if col.key === 'access'}{modes(c)}
			{:else if col.key === 'size'}{c.requested_size}
			{:else if col.key === 'state'}
				<span class="phase" data-phase={c.phase}>{c.phase}</span>
				{#if c.differs_from_settings}<span class="meta">Differs from settings, migration pending</span>{/if}
			{:else if col.key === 'node'}{pin(c)}
			{:else if !c.mounted_by?.length}
				<span class="meta">Nothing</span>
			{:else}
				<ul class="pods" aria-label="Pods mounting {c.name}">
					{#each c.mounted_by as m (m.pod)}
						<li>
							{m.pod}
							<span class="meta">{m.phase}{m.node ? ` on ${m.node}` : ''}{m.session_id ? `, session ${m.session_id.slice(0, 8)}` : ''}</span>
						</li>
					{/each}
				</ul>
			{/if}
		{/snippet}
	</SettingsTable>
</div>

<style>
	.storage {
		min-width: 0;
		font-size: var(--text-s);
	}

	.storage :global(.settings-table) {
		max-width: none;
	}

	.meta {
		display: block;
		color: var(--ink-dim);
		font-size: var(--text-s);
		font-weight: normal;
	}

	.phase[data-phase='Bound'] {
		color: var(--tone-green, inherit);
	}

	.phase[data-phase='Lost'] {
		color: var(--tone-red);
	}

	.pods {
		list-style: none;
		margin: 0;
		padding: 0;
	}
</style>

<script lang="ts">
	import SettingsField from './settings/SettingsField.svelte';
	import type { ProjectFormModel } from './projectFormModel.svelte';

	/**
	 * The General tab of the project form (IMM-2459): name, organization and slug.
	 */
	let { model }: { model: ProjectFormModel } = $props();
</script>

<SettingsField id="pf-name" label="Name">
	{#snippet children(described)}
		<input id="pf-name" type="text" bind:value={model.name} placeholder="e.g. Research" required autocomplete="off" disabled={model.busy} aria-describedby={described} />
	{/snippet}
</SettingsField>

{#if model.mode === 'edit'}
	{#if model.existing?.organization_slug}
		<div class="settings-field">
			<span class="label">Organization</span>
			<span class="slug-fixed">{model.existing?.organization_slug}</span>
		</div>
	{/if}
{:else if model.organizations.length > 1}
	<SettingsField id="pf-org" label="Organization">
		{#snippet children(described)}
			<select id="pf-org" value={model.organization || model.organizations[0].id} onchange={(e) => model.changeOrganization(e.currentTarget.value)} disabled={model.busy} aria-describedby={described}>
				{#each model.organizations as o (o.id)}
					<option value={o.id}>{o.name} ({o.slug})</option>
				{/each}
			</select>
		{/snippet}
	</SettingsField>
{:else if model.organizations.length === 1}
	<div class="settings-field">
		<span class="label">Organization</span>
		<span class="slug-fixed">{model.organizations[0].name} ({model.organizations[0].slug})</span>
	</div>
{/if}

{#if model.mode === 'edit'}
	<div class="settings-field">
		<span class="slug-fixed">{model.existing?.slug}</span>
		<p class="settings-help">Slugs are fixed once created.</p>
	</div>
{:else}
	<SettingsField id="pf-slug" label="Slug" help="Lowercase letters, digits and hyphens; fixed once created.">
		{#snippet children(described)}
			<input
				id="pf-slug"
				type="text"
				bind:value={model.slug}
				placeholder="e.g. research"
				required
				pattern="^[a-z]([a-z0-9-]*[a-z0-9])?$"
				autocomplete="off"
				disabled={model.busy}
				aria-describedby={described}
			/>
		{/snippet}
	</SettingsField>
{/if}

<style>
	.settings-field {
		display: grid;
		gap: var(--space-xxs);
		min-width: 0;
	}

	.label {
		font-weight: var(--font-semibold);
	}

	.settings-help {
		margin: 0;
		font-size: var(--text-s);
		color: var(--ink-dim);
	}

	.slug-fixed {
		overflow-wrap: anywhere;
		font-weight: var(--font-semibold);
		font-family: var(--font-mono);
	}
</style>

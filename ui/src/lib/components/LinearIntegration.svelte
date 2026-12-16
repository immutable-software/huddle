<script lang="ts">
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { integrationErrorText, setOrgIntegration, LINEAR_STAGES, LINEAR_STAGE_LABELS, type OrgIntegration } from '$lib/api/integrations';

	/**
	 * The stage overrides of a connected Linear workspace (IMM-3376): a Linear workflow state name mapped to one of the
	 * stages. Saved through the organization integration route; the server validates and its refusal is shown as it comes.
	 */
	let {
		orgID,
		cur,
		busy = false,
		onsaved
	}: { orgID: string; cur: OrgIntegration; busy?: boolean; onsaved: (next: OrgIntegration) => void } = $props();

	type Row = { name: string; stage: string };
	const initial = (): Row[] =>
		Object.entries((cur.config?.stage_overrides as Record<string, string> | undefined) ?? {}).map(([name, stage]) => ({ name, stage }));
	let rows = $state<Row[]>(initial());
	let saving = $state(false);
	let error: string | null = $state(null);
	let saved = $state(false);

	function add() {
		rows = [...rows, { name: '', stage: 'in_progress' }];
		saved = false;
	}

	function drop(i: number) {
		rows = rows.filter((_, j) => j !== i);
		saved = false;
	}

	async function save() {
		saving = true;
		error = null;
		saved = false;
		try {
			const stage_overrides: Record<string, string> = {};
			for (const r of rows) stage_overrides[r.name] = r.stage;
			onsaved(await setOrgIntegration(undefined, orgID, 'linear', { enabled: cur.enabled, config: { stage_overrides } }));
			saved = true;
		} catch (e) {
			error = integrationErrorText(e);
		} finally {
			saving = false;
		}
	}
</script>

<div class="overrides" role="group" aria-label="Stage overrides">
	<p class="meta">
		Stage overrides are optional. The defaults already colour Linear's usual states: a state named with "block" is blocked,
		with "review" in review, any other started state in progress, and backlog or unstarted states todo. Add a state here
		only when its default stage is wrong.
	</p>
	{#each rows as r, i (i)}
		<div class="orow">
			<input type="text" aria-label="State name {i + 1}" bind:value={r.name} oninput={() => (saved = false)} />
			<select aria-label="Stage {i + 1}" onchange={(e) => ((r.stage = e.currentTarget.value), (saved = false))}>
				{#each LINEAR_STAGES as s (s)}<option value={s} selected={s === r.stage}>{LINEAR_STAGE_LABELS[s]}</option>{/each}
			</select>
			<SettingsAction variant="danger" glyph="remove" label="Remove" ariaLabel="Remove override {i + 1}" disabled={busy || saving} onclick={() => drop(i)} />
		</div>
	{/each}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	{#if saved}<p class="notice" role="status">Stage overrides saved.</p>{/if}
	<div class="oactions">
		<SettingsAction glyph="add" label="Add override" disabled={busy || saving} onclick={add} />
		<SettingsAction variant="primary" glyph="save" label="Save overrides" disabled={busy || saving} onclick={save} />
	</div>
</div>

<style>
	.overrides {
		display: grid;
		gap: var(--space-xs);
	}
	.orow,
	.oactions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs);
	}
	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
	}
	.error {
		margin: 0;
		color: var(--red);
	}
	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
	}
	input,
	select {
		min-height: var(--control-h);
	}
</style>

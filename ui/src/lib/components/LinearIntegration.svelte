<script lang="ts">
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
			<button type="button" class="button danger" disabled={busy || saving} onclick={() => drop(i)}>
				<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" fill="none" stroke="currentColor" stroke-width="2" /></svg>
				<span>Remove<span class="sr-only"> override {i + 1}</span></span>
			</button>
		</div>
	{/each}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	{#if saved}<p class="notice" role="status">Stage overrides saved.</p>{/if}
	<div class="oactions">
		<button type="button" class="button" disabled={busy || saving} onclick={add}>
			<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M12 5v14M5 12h14" fill="none" stroke="currentColor" stroke-width="2" /></svg>
			<span>Add override</span>
		</button>
		<button type="button" class="button primary" disabled={busy || saving} onclick={save}>
			<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M5 12l5 5 9-10" fill="none" stroke="currentColor" stroke-width="2" /></svg>
			<span>Save overrides</span>
		</button>
	</div>
</div>

<style>
	.overrides {
		display: grid;
		gap: var(--space-xs, 0.25rem);
	}
	.orow,
	.oactions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs, 0.25rem);
	}
	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: 0.85rem;
	}
	.error {
		margin: 0;
		color: var(--tone-red);
	}
	.notice {
		margin: 0;
		color: var(--tone-green, inherit);
	}
	.overrides :global(.button) {
		min-height: var(--control-h);
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
	}
	input,
	select {
		min-height: var(--control-h);
	}
</style>

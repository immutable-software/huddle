<script lang="ts">
	import type { OrganizationWorkflowRun, WorkflowRunDetail } from '$lib/api/workflowRuns';
	import { projectWorkflowsHref } from '$lib/routing';
	import { sessionHref } from '$lib/sessions';
	import RunStateIcon, { RUN_STATUS_LABEL, type RunStatus } from '$lib/components/RunStateIcon.svelte';
	import WorkflowRunRow from '$lib/components/WorkflowRunRow.svelte';
	import { ROW_ICONS } from '$lib/components/rowActions';
	import type { Snippet } from 'svelte';

	/**
	 * One workflow run in the side menu's sessions list (IMM-3309): the run's row (IMM-3305) from the organization's run
	 * list, its state icon, and, when the row is opened, the steps that have run or are running, read from the run's
	 * detail the first time. A step that has a session links to it. The > opens the run in the main view (IMM-3342: the dashboard's main pane, beside the list).
	 */
	let {
		run,
		organizationSlug = '',
		loadRun,
		sessionHrefOf = sessionHref,
		onopen,
		runHrefOf,
		selected = false,
		pinned = false,
		flag = '',
		actions
	}: {
		run: OrganizationWorkflowRun;
		/** The run's organization, kept in the run page's address when known. */
		organizationSlug?: string;
		/** The run's detail, with its steps. */
		loadRun: (projectID: string, runID: string) => Promise<WorkflowRunDetail>;
		sessionHrefOf?: (id: string) => string;
		onopen?: (e: MouseEvent) => void;
		/** The run's own link (IMM-3342): the dashboard opens it in its main pane. Unset, the project's Workflows page. */
		runHrefOf?: (run: OrganizationWorkflowRun) => string;
		/** The run open in the main pane. */
		selected?: boolean;
		/** Pinned by the person (IMM-3300): a pin mark beside the state icon. */
		pinned?: boolean;
		/** 'Hidden' or 'Archived' when the list shows such a run (IMM-3327): a small marker beside the state icon. */
		flag?: string;
		/** The row's quick actions (IMM-3128, IMM-3300), passed to the row's actions slot. */
		actions?: Snippet;
	} = $props();

	let expanded = $state(false);
	let detail = $state<WorkflowRunDetail | null>(null);
	let loading = $state(false);
	let failed = $state(false);
	let asked = false;

	async function load() {
		loading = true;
		failed = false;
		try {
			detail = await loadRun(run.project_id, run.run_id);
		} catch {
			failed = true;
		} finally {
			loading = false;
		}
	}
	// Read the steps on the first expand only; a failed read is tried again with Retry.
	$effect(() => {
		if (!expanded || asked) return;
		asked = true;
		void load();
	});

	const href = $derived(runHrefOf ? runHrefOf(run) : projectWorkflowsHref({ slug: run.project_slug, organization_slug: organizationSlug || undefined }, { run: run.run_id }));
	const ordered = $derived([...(detail?.steps ?? [])].sort((a, b) => (a.created_at ?? '').localeCompare(b.created_at ?? '') || a.seq - b.seq));
	const stepLine = $derived(run.step_name ? run.step_name : '');
</script>

<WorkflowRunRow name={run.workflow_name} step={stepLine} {href} bind:expanded {onopen} {selected} {actions}>
	{#snippet state()}{#if flag}<span class="flagmark" data-testid="run-flag">{flag}</span>{/if}{#if pinned}<span class="pinmark" role="img" aria-label="Pinned" data-testid="run-pinned"><svg viewBox="0 0 24 24" width="12" height="12" aria-hidden="true" focusable="false"><path d={ROW_ICONS.pin} /></svg></span>{/if}<RunStateIcon status={run.state} />{/snippet}
	{#snippet steps()}
		{#if loading}
			<p class="note" role="status">Loading steps…</p>
		{:else if failed}
			<p class="note" role="alert">Could not load the steps. <button type="button" class="retry" onclick={() => void load()}>Retry</button></p>
		{:else if ordered.length === 0}
			<p class="note">No steps have run yet.</p>
		{:else}
			<ul class="steplist" aria-label="Steps of {run.workflow_name}">
				{#each ordered as s (s.id)}
					<li data-testid="run-step-item">
						{#if s.session_id}
							<a class="stepname" data-acc-item href={sessionHrefOf(s.session_id)}>{s.step_name}</a>
						{:else}
							<span class="stepname">{s.step_name}</span>
						{/if}
						<RunStateIcon status={s.status as RunStatus} />
					</li>
				{/each}
			</ul>
		{/if}
	{/snippet}
</WorkflowRunRow>

<style>
	.note {
		margin: 0;
		padding: 0.4rem 0.5rem;
		font-size: 0.8rem;
		color: var(--ink-dim);
	}

	.retry {
		font: inherit;
		color: var(--accent-text);
		background: none;
		border: 0;
		text-decoration: underline;
		cursor: pointer;
	}

	.steplist {
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.steplist li {
		display: flex;
		gap: 0.5rem;
		align-items: center;
		justify-content: space-between;
		min-height: var(--touch, 44px);
		padding: 0 0.75rem 0 1.75rem;
		font-size: 0.85rem;
	}

	.stepname {
		min-width: 0;
		overflow: hidden;
		color: inherit;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	a.stepname {
		text-decoration: none;
	}

	a.stepname:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: 2px;
	}
	.flagmark {
		flex: none;
		margin-right: 0.25rem;
		font-size: 0.7rem;
		color: var(--ink-dim);
	}

	.pinmark {
		display: inline-flex;
		flex: none;
		color: var(--ink-dim);
		margin-right: 0.25rem;
	}

	.pinmark svg {
		fill: none;
		stroke: currentColor;
		stroke-width: 2;
		stroke-linecap: round;
		stroke-linejoin: round;
	}
</style>

<script lang="ts">
	import { tick } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { runHref } from '$lib/sessions';
	import { withFilterParams } from '$lib/sessionFilters';
	import { newSessionHref } from '$lib/sessions';
	import { newSessionAsk } from '$lib/sessionsStore.svelte';
	import { MenuButton } from '$lib/menuButton.svelte';
	import { anchorBelow, anchorBeside, showInTopLayer } from '$lib/anchorBelow';
	import type { ProjectWorkflow, WorkflowRunDetail } from '$lib/api/workflowRuns';
	import { projectWorkflowsHref } from '$lib/routing';
	import RunWorkflowDialog, { type RunnableProject } from '$lib/components/RunWorkflowDialog.svelte';
	import WorkflowRunForm from '$lib/components/WorkflowRunForm.svelte';

	/**
	 * The + New button, shared by the sessions pane's header (IMM-3172) and the collapsed rail (IMM-3307): a menu with
	 * New session and Run workflow for a person who may run workflows in some project, the plain New session link for
	 * everyone else. `side` is where the menu opens: below the button (the header) or beside it (the rail).
	 */
	let {
		runnable = [],
		initialProject,
		side = 'below'
	}: { runnable?: readonly RunnableProject[]; /** The project the Run workflow dialog starts on. */ initialProject?: string; side?: 'below' | 'beside' } = $props();

	const uid = $props.id();

	// IMM-3497 follow-up: the menu is a top-layer popover placed from the button's rect, so the header row's clip (and the
	// rail) cannot cut it and the list cannot paint over it.
	const add = new MenuButton({
		popover: true,
		closeOnScroll: true,
		closeOnResize: true,
		place: (menu, trigger) => {
			showInTopLayer(menu);
			if (side === 'beside') anchorBeside(menu, trigger);
			else anchorBelow(menu, trigger);
		}
	});
	let picking = $state(false);
	let running = $state<{ project: RunnableProject; workflow: ProjectWorkflow } | null>(null);
	function newSession() {
		add.close(false);
		newSessionAsk.pending = true;
	}
	function runWorkflow() {
		add.close(false);
		picking = true;
	}
	/** The run form closed without a run: focus goes back to the + button, as the dialogs do. */
	async function backToPlus() {
		await tick();
		add.trigger?.focus();
	}
	function started(r: WorkflowRunDetail) {
		const p = running?.project;
		running = null;
		if (!p) return;
		// On the dashboard (a session open or not) the run opens in its main pane, as a run row's arrow does; the
		// session's page is never left for Settings (IMM-3493). Elsewhere (the rail on another page) it opens the project's Workflows page.
		if (page.url.pathname === '/') void goto(withFilterParams(runHref(p.id, r.id), page.url.searchParams));
		else void goto(projectWorkflowsHref(p, { run: r.id }));
	}
</script>

{#if runnable.length === 0}
	<a class="new" href={newSessionHref()} aria-label="New session" title="New session" onclick={() => void (newSessionAsk.pending = true)}>
		<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M12 5v14M5 12h14" /></svg>
	</a>
{:else}
	<div class="wrap">
		<button
			type="button"
			class="new"
			bind:this={add.trigger}
			aria-haspopup="menu"
			aria-expanded={add.open}
			aria-controls="{uid}-add"
			aria-label="New"
			title="New"
			onclick={(e) => add.toggle('first', e.currentTarget)}
			onkeydown={(e) => add.onTriggerKey(e)}
		>
			<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M12 5v14M5 12h14" /></svg>
		</button>
		{#if add.open}
			<div bind:this={add.menu} class="menu" popover="manual" id="{uid}-add" role="menu" tabindex="-1" aria-label="New" onkeydown={add.onMenuKey}>
				<a role="menuitem" href={newSessionHref()} onclick={newSession}>New session</a>
				<button type="button" role="menuitem" onclick={runWorkflow}>Run workflow</button>
			</div>
		{/if}
	</div>
{/if}
{#if runnable.length > 0}
	<RunWorkflowDialog
		bind:open={picking}
		opener={add.trigger}
		projects={runnable}
		{initialProject}
		onpick={(project, workflow) => {
			picking = false;
			running = { project, workflow };
		}}
	/>
{/if}
{#if running}
	<WorkflowRunForm projectID={running.project.id} workflow={running.workflow} canReadMode={running.project.canReadMode} canChooseMode={running.project.canChooseMode} onstarted={started} oncancel={() => ((running = null), void backToPlus())} />
{/if}

<style>
	.wrap {
		position: relative;
		flex: none;
	}

	.new {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--touch, 44px);
		min-height: var(--touch, 44px);
		padding: 0;
		font: inherit;
		color: var(--ink-dim);
		background: none;
		border: 0;
		border-radius: 0.35rem;
		text-decoration: none;
		cursor: pointer;
	}

	.new:hover {
		background: var(--hover);
	}

	.menu {
		/* A popover: top layer, placed from the button's rect by anchorBelow / anchorBeside. */
		position: fixed;
		inset: auto;
		margin: 0;
		display: grid;
		min-width: 13rem;
		padding: 0.25rem;
		color: var(--ink);
		background: var(--page);
		border: 1px solid var(--border);
		border-radius: 0.5rem;
		box-shadow: 0 6px 20px var(--shadow);
	}

	.menu:not(:popover-open) {
		display: none;
	}

	.menu button,
	.menu a {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		min-height: var(--touch, 44px);
		padding: 0 0.6rem;
		font: inherit;
		text-align: left;
		color: inherit;
		text-decoration: none;
		background: none;
		border: 0;
		border-radius: 0.35rem;
		cursor: pointer;
	}

	.menu button:hover,
	.menu button:focus-visible,
	.menu a:hover,
	.menu a:focus-visible {
		background: var(--selected);
	}
</style>

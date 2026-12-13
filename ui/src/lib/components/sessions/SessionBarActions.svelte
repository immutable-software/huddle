<script lang="ts">
	import type { RunnableProject } from '$lib/components/RunWorkflowDialog.svelte';
	import NewMenu from '$lib/components/NewMenu.svelte';
	import { MenuButton } from '$lib/menuButton.svelte';
	import { PROJECT_TABS, type ProjectPage } from '$lib/routing';
	import { sessionChrome } from './sessionChrome.svelte';
	import { switcherSections } from './agentSwitcherList';

	/**
	 * The action buttons at the right of a phone's session bar (IMM-3313): New session (the side menu header's New menu),
	 * Communication (the Chat tab), Files (the Files tab) and More, a menu of the secondary actions: Edit project, the
	 * Participants tab, Copy link and the agent switcher's list. Each is a 44px target.
	 */
	let {
		tab,
		hrefOf,
		runnable = [],
		projectID,
		editHref = '',
		peopleCount
	}: {
		/** The open tab. */
		tab?: ProjectPage;
		hrefOf: (tab: ProjectPage) => string;
		runnable?: readonly RunnableProject[];
		projectID?: string;
		/** Where Edit project goes; empty when the caller may not edit the project. */
		editHref?: string;
		/** The people in the session, once known. */
		peopleCount?: number;
	} = $props();

	const uid = $props.id();
	const icon = (id: ProjectPage) => PROJECT_TABS.find((t) => t.id === id)!.icon;
	const more = new MenuButton();
	const chrome = $derived(sessionChrome.current);
	const sections = $derived(switcherSections(chrome?.agents ?? []));
	const agents = $derived([...sections.live, ...sections.recent, ...sections.older]);

	function pick(id: string | null) {
		chrome?.select(id);
		more.close(true);
	}
	async function copyLink() {
		more.close(true);
		try {
			await navigator.clipboard.writeText(location.href);
		} catch {
			// Clipboard refused: the address is in the bar to copy.
		}
	}
</script>

<div class="actions" data-testid="bar-actions">
	<NewMenu {runnable} initialProject={projectID} />
	<a class="act" class:current={tab === 'chat'} href={hrefOf('chat')} data-sveltekit-noscroll="" aria-label="Communication" title="Communication" aria-current={tab === 'chat' ? 'page' : undefined}>
		<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false"><path d={icon('chat')} /></svg>
	</a>
	<a class="act" class:current={tab === 'files'} href={hrefOf('files')} data-sveltekit-noscroll="" aria-label="Files" title="Files" aria-current={tab === 'files' ? 'page' : undefined}>
		<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false"><path d={icon('files')} /></svg>
	</a>
	<div class="wrap">
		<button
			type="button"
			class="act"
			bind:this={more.trigger}
			aria-haspopup="menu"
			aria-expanded={more.open}
			aria-controls="{uid}-more"
			aria-label="More"
			title="More"
			data-testid="bar-more"
			onclick={(e) => more.toggle('first', e.currentTarget)}
			onkeydown={(e) => more.onTriggerKey(e)}
		>
			<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" stroke="none" aria-hidden="true" focusable="false"><circle cx="5" cy="12" r="1.8" /><circle cx="12" cy="12" r="1.8" /><circle cx="19" cy="12" r="1.8" /></svg>
		</button>
		{#if more.open}
			<div bind:this={more.menu} class="menu" id="{uid}-more" role="menu" tabindex="-1" aria-label="More" data-testid="bar-more-menu" onkeydown={more.onMenuKey}>
				{#if editHref}<a role="menuitem" href={editHref} onclick={() => more.close(false)}>Edit project</a>{/if}
				<a role="menuitem" href={hrefOf('participants')} data-sveltekit-noscroll="" aria-current={tab === 'participants' ? 'page' : undefined} onclick={() => more.close(false)}>Participants{peopleCount === undefined ? '' : ` (${peopleCount})`}</a>
				<button type="button" role="menuitem" onclick={copyLink}>Copy link</button>
				{#if chrome && agents.length > 0}
					<div class="group" role="presentation">Agent</div>
					<button type="button" role="menuitemradio" aria-checked={chrome.active === null} onclick={() => pick(null)}>Main</button>
					{#each agents as a (a.id)}
						<button type="button" role="menuitemradio" aria-checked={chrome.active === a.id} onclick={() => pick(a.id)}>{a.label}<span class="visually-hidden">{`, ${a.status}`}</span></button>
					{/each}
				{/if}
			</div>
		{/if}
	</div>
</div>

<style>
	.actions {
		flex: none;
		display: flex;
		align-items: center;
	}

	.wrap {
		position: relative;
		flex: none;
	}

	.act {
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

	.act:hover {
		background: var(--hover);
	}

	.act.current {
		color: var(--ink);
	}

	.act svg {
		fill: none;
		stroke: currentColor;
		stroke-width: 1.8;
		stroke-linecap: round;
		stroke-linejoin: round;
	}

	.act svg[fill='currentColor'] {
		fill: currentColor;
		stroke: none;
	}

	.menu {
		position: absolute;
		top: calc(100% + 0.25rem);
		right: 0;
		z-index: 20;
		display: grid;
		min-width: 12rem;
		max-width: calc(100vw - 1rem);
		padding: 0.25rem;
		background: var(--page);
		border: 1px solid var(--border);
		border-radius: 0.5rem;
		box-shadow: 0 6px 20px var(--shadow);
	}

	.menu button,
	.menu a {
		display: flex;
		align-items: center;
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

	.menu [aria-checked='true'],
	.menu [aria-current='page'] {
		font-weight: 600;
	}

	.group {
		padding: 0.4rem 0.6rem 0.1rem;
		font-size: 0.75rem;
		color: var(--ink-dim);
		border-top: 1px solid var(--divider);
	}
</style>

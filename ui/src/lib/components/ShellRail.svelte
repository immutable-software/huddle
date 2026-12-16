<script lang="ts">
	import { page } from '$app/state';
	import type { Me } from '$lib/api';
	import { shell } from '$lib/shell.svelte';
	import { runnableProjects } from '$lib/sessionsStore.svelte';
	import { openGoTo } from '$lib/goTo';
	import { isMacPlatform } from '$lib/commandPalette';
	import { MENU_ICONS } from '$lib/menuIcons';
	import AccountCorner from './AccountCorner.svelte';
	import NotificationsBell from './NotificationsBell.svelte';
	import NewMenu from './NewMenu.svelte';

	/**
	 * The collapsed left pane (IMM-2938, IMM-3307): a narrow rail with the avatar (IMM-3446, was at the bottom) and New (+) at the
	 * top, and at the bottom Go to (the compass, IMM-3325) and Settings (the gear, the same target as the header's). The handle on the pane's
	 * edge, which opens it again, is AppShell's.
	 */
	let { me, settingsHref }: { me: Me | null; settingsHref: string } = $props();

	const path = $derived(page.url.pathname);
</script>

{#snippet bell()}<NotificationsBell />{/snippet}

<nav class="rail" aria-label="Main (collapsed)" data-testid="shell-rail">
	<div class="group">
		{#if me}<AccountCorner {me} placement="below-start" before={bell} />{/if}
		<NewMenu runnable={runnableProjects.list} side="beside" />
	</div>
	{#if me}
		<div class="group">
			<button type="button" class="rail-button" aria-label="Go to..." aria-haspopup="dialog" aria-keyshortcuts={isMacPlatform() ? 'Meta+K' : 'Control+K'} title={isMacPlatform() ? 'Go to... (Cmd+K)' : 'Go to... (Ctrl+K)'} data-testid="go-to" onclick={() => openGoTo()}>
				<svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS['Go to']}</svg>
			</button>
			<a class="rail-button" href={settingsHref} aria-label="Settings" title="Settings" aria-current={path.startsWith(settingsHref) ? 'page' : undefined}>
				<svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS.Settings}</svg>
			</a>
		</div>
	{/if}
</nav>

<style>
	.rail {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: space-between;
		height: 100%;
		padding: 0.5rem 0;
	}

	.group {
		display: grid;
		gap: 0.25rem;
		justify-items: center;
	}

	.rail-button {
		display: flex;
		align-items: center;
		justify-content: center;
		width: var(--touch, 44px);
		height: var(--touch, 44px);
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		cursor: pointer;
	}

	.rail-button:hover {
		background: var(--hover);
	}

	.rail-button[aria-current='page'] {
		background: var(--selected);
		box-shadow: inset 3px 0 0 currentColor;
	}

	@media (forced-colors: active) {
		.rail-button[aria-current='page'] {
			outline: 2px solid Highlight;
			outline-offset: -2px;
		}
	}
</style>

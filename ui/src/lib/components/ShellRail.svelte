<script lang="ts">
	import { page } from '$app/state';
	import type { Me } from '$lib/api';
	import { newSessionHref } from '$lib/sessions';
	import { newSessionAsk } from '$lib/sessionsStore.svelte';
	import { MENU_ICONS } from '$lib/menuIcons';
	import AvatarPopout from './AvatarPopout.svelte';

	/**
	 * The collapsed left pane (IMM-2938, IMM-3307): a narrow rail with New (+) at the top, and Settings (the gear, the
	 * same target as the header's) and the avatar at the bottom. The handle on the pane's edge, which opens it again,
	 * is AppShell's. Go to stays on Ctrl/Cmd-K.
	 */
	let { me, settingsHref }: { me: Me | null; settingsHref: string } = $props();

	const path = $derived(page.url.pathname);
</script>

<nav class="rail" aria-label="Main (collapsed)" data-testid="shell-rail">
	<div class="group">
		<a class="rail-button" href={newSessionHref()} aria-label="New session" title="New session" data-testid="rail-new" onclick={() => void (newSessionAsk.pending = true)}>
			<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M12 5v14M5 12h14" /></svg>
		</a>
	</div>
	{#if me}
		<div class="group">
			<a class="rail-button" href={settingsHref} aria-label="Settings" title="Settings" aria-current={path.startsWith(settingsHref) ? 'page' : undefined}>
				<svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS.Settings}</svg>
			</a>
			<AvatarPopout {me} />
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

<script lang="ts">
	import type { Me } from '$lib/api';
	import { openGoTo } from '$lib/goTo';
	import { isMacPlatform } from '$lib/commandPalette';
	import { MENU_ICONS } from '$lib/menuIcons';
	import AvatarPopout from './AvatarPopout.svelte';
	import NotificationsBell from './NotificationsBell.svelte';

	/**
	 * The footer under the left pane's content (IMM-2938): the avatar on the left, the settings gear and the go-to
	 * button on the right. The avatar opens its popout (AvatarPopout, IMM-2940); the go-to button only asks `openGoTo()`.
	 *
	 * A pane whose own header holds the gear, the avatar and go to (the sessions pane, IMM-3306, IMM-3325) draws no
	 * footer at all: AppShell leaves it out there.
	 */
	let { me, settingsHref }: { me: Me; settingsHref: string } = $props();
</script>

<footer class="shell-footer" data-testid="shell-footer">
	<AvatarPopout {me} />
	<NotificationsBell />
	<span class="spacer"></span>
	<a class="foot-button" href={settingsHref} aria-label="Settings" title="Settings">
		<svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS.Settings}</svg>
	</a>
	<button type="button" class="foot-button" aria-label="Go to..." aria-haspopup="dialog" aria-keyshortcuts={isMacPlatform() ? 'Meta+K' : 'Control+K'} title={isMacPlatform() ? 'Go to... (Cmd+K)' : 'Go to... (Ctrl+K)'} data-testid="go-to" onclick={() => openGoTo()}>
		<svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS['Go to']}</svg>
	</button>
</footer>

<style>
	.shell-footer {
		flex: none;
		display: flex;
		align-items: center;
		gap: 0.25rem;
		padding: 0.35rem 0.5rem;
		border-top: 1px solid var(--divider);
		background: var(--page);
	}

	.spacer {
		flex: 1;
	}

	.foot-button {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--touch, 44px);
		min-height: var(--touch, 44px);
		padding: 0;
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		text-decoration: none;
		cursor: pointer;
	}

	.foot-button:hover {
		background: var(--hover);
	}
</style>

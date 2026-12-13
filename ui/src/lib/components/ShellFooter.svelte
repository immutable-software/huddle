<script lang="ts">
	import type { Me } from '$lib/api';
	import { openGoTo } from '$lib/goTo';
	import { isMacPlatform } from '$lib/commandPalette';
	import { MENU_ICONS } from '$lib/menuIcons';
	import AvatarPopout from './AvatarPopout.svelte';

	/**
	 * The footer under the left pane's content (IMM-2938): the avatar on the left, the settings gear and the go-to
	 * magnifier on the right. The avatar opens its popout (AvatarPopout, IMM-2940), step D renames the gear's target,
	 * step E fills the magnifier; the go-to button only asks `openGoTo()`, so none of them edits this file's layout.
	 *
	 * The sessions pane's header holds the gear and the avatar itself (IMM-3306), so there `account` is false and the
	 * footer keeps only the go-to button (IMM-3307).
	 */
	let { me, settingsHref, account = true }: { me: Me; settingsHref: string; account?: boolean } = $props();
</script>

<footer class="shell-footer" data-testid="shell-footer">
	{#if account}<AvatarPopout {me} />{/if}
	<span class="spacer"></span>
	{#if account}
		<a class="foot-button" href={settingsHref} aria-label="Settings" title="Settings">
			<svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS.Settings}</svg>
		</a>
	{/if}
	<button type="button" class="foot-button" aria-label="Go to" aria-haspopup="dialog" aria-keyshortcuts={isMacPlatform() ? 'Meta+K' : 'Control+K'} title="Go to" data-testid="go-to" onclick={() => openGoTo()}>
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

<script lang="ts">
	import { notifications } from '$lib/notificationsStore.svelte';
	import { badgeText } from '$lib/invitations';
	import { MENU_ICONS } from '$lib/menuIcons';

	/**
	 * The notifications bell (IMM-3442), beside the avatar in the account corner. The badge is the unread count across
	 * all organizations (owner decision 5), hidden at 0 and cut to 9+; the name carries the full number. A click toggles
	 * `notifications.panelOpen`, which the panel (IMM-3443) reads. The badge pulses once per new unread arrival, unless
	 * the person prefers reduced motion.
	 */
	const unread = $derived(notifications.unread);
	const label = $derived(unread > 0 ? `Notifications, ${unread} unread` : 'Notifications');
	// Keyed on the arrival count, so each arrival replays the animation.
	let pulsing = $state(0);
	let seen = notifications.pulse;
	$effect(() => {
		const p = notifications.pulse;
		if (p === seen) return;
		seen = p;
		pulsing = p;
	});
</script>

<span class="bell-wrap">
	<button type="button" class="bell" aria-label={label} aria-haspopup="dialog" aria-expanded={notifications.panelOpen} title="Notifications" data-testid="notifications-bell" onclick={() => (notifications.panelOpen = !notifications.panelOpen)}>
		<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">{@html MENU_ICONS.Notifications}</svg>
	</button>
	{#if unread > 0}
		{#key pulsing}<span class="badge" class:pulse={pulsing > 0} data-testid="notifications-badge" aria-hidden="true">{badgeText(unread)}</span>{/key}
	{/if}
</span>

<style>
	.bell-wrap {
		position: relative;
		display: inline-flex;
	}

	.bell {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--control-h, 36px);
		min-height: var(--control-h, 36px);
		padding: 0;
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		cursor: pointer;
	}

	.bell:hover,
	.bell[aria-expanded='true'] {
		background: var(--hover);
	}

	.badge {
		position: absolute;
		top: 0;
		right: 0;
		min-width: 1.1rem;
		height: 1.1rem;
		padding: 0 0.25rem;
		box-sizing: border-box;
		border-radius: 999px;
		background: var(--red-solid);
		color: var(--text-on-red);
		font-size: 0.7rem;
		font-weight: 700;
		line-height: 1.1rem;
		text-align: center;
		pointer-events: none;
	}

	.badge.pulse {
		animation: bell-pulse 0.6s ease-out 1;
	}

	@keyframes bell-pulse {
		0% {
			transform: scale(1);
		}
		40% {
			transform: scale(1.35);
		}
		100% {
			transform: scale(1);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.badge.pulse {
			animation: none;
		}
	}
</style>

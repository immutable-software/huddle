import { NotificationsController } from '$lib/notificationsController.svelte';

/**
 * The one NotificationsController the app shares (IMM-3441), as `sessionsStore` does for sessions: the bell, the
 * collapsed rail's badge, the tab title and the panel read the same count. Pair every `acquireNotifications()` with
 * one `releaseNotifications()`; the last release stops the polling and the next acquire builds a fresh controller.
 */
let current: NotificationsController | null = null;
let holders = 0;

export function acquireNotifications(): NotificationsController {
	if (!current) current = new NotificationsController();
	holders++;
	return current;
}

export function releaseNotifications(): void {
	if (holders === 0) return;
	holders--;
	if (holders === 0 && current) {
		current.destroy();
		current = null;
	}
}

/** How many times the controller was dropped; a holder compares it to know its reference went stale. */
export const notificationsDrops = $state({ count: 0 });

/** Stop everything for everyone now (sign out): the notifications belong to the user who left. */
export function dropNotifications(): void {
	holders = 0;
	notificationsDrops.count++;
	current?.destroy();
	current = null;
	resetNotifications();
}

/**
 * What the bell, the tab title and the panel (IMM-3443) share (IMM-3442). `unread` mirrors the controller's total
 * across all organizations (owner decision 5); `panelOpen` is the bell's toggle, which the panel reads to show itself
 * and ShellServices relays to the controller's open() and close(); `pulse` counts new-unread arrivals so the bell
 * animates once per arrival.
 */
export const notifications = $state({ unread: 0, panelOpen: false, pulse: 0 });

/** Back to nothing (sign out, tests). */
export function resetNotifications(): void {
	notifications.unread = 0;
	notifications.panelOpen = false;
	notifications.pulse = 0;
}

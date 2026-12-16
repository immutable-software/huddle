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
}

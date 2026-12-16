import { type Poller } from '$lib/activity';
import { listingFeed, type ListingFeed } from '$lib/listingFeed';
import { createLivePoller } from '$lib/livePoller';
import {
	dismissNotification,
	isUnread,
	listNotifications,
	markAllNotificationsRead,
	markNotificationRead,
	notificationCount,
	type Notification
} from '$lib/notifications';

export interface NotificationsApi {
	count: typeof notificationCount;
	list: typeof listNotifications;
	markRead: typeof markNotificationRead;
	dismiss: typeof dismissNotification;
	readAll: typeof markAllNotificationsRead;
}

const defaultApi: NotificationsApi = { count: notificationCount, list: listNotifications, markRead: markNotificationRead, dismiss: dismissNotification, readAll: markAllNotificationsRead };

/**
 * The state behind the bell and the panel (IMM-3441, docs/design/notifications.md section 8). It spans all
 * organizations (owner decision 5): `unread` is the total and every row names its organization. The cheap count is
 * read on each listing signal (not on an `events`-only one, which cannot create a notification), once on start and
 * after every reconnect, which createLivePoller does; a hidden tab keeps a slow stream for the count so the tab title
 * follows. The full list is read only while the panel is open.
 */
export class NotificationsController {
	/** Unread across all organizations. */
	unread = $state(0);
	/** The first count has answered. */
	loaded = $state(false);
	/** The rows, newest first; only filled once the panel has been opened. */
	rows: Notification[] = $state([]);
	/** The first list read has answered. */
	listLoaded = $state(false);
	/** The panel is open, so the list is being read. */
	isOpen = $state(false);
	/** Why the last read or action failed. */
	error: string | null = $state(null);

	private readonly countPoller: Poller;
	private readonly countSlowPoller: Poller;
	private readonly listPoller: Poller;
	private destroyed = false;

	constructor(
		private readonly api: NotificationsApi = defaultApi,
		feed: ListingFeed = listingFeed
	) {
		const readCount = async (run: { active: () => boolean; signal: AbortSignal; reason?: string }) => {
			if (run.reason === 'events') return;
			try {
				const c = await this.api.count({ signal: run.signal });
				if (!run.active()) return;
				this.unread = c.unread;
				this.loaded = true;
			} catch (e) {
				if (run.active()) this.error = 'Could not read notifications. Retrying.';
				throw e;
			}
		};
		this.countPoller = createLivePoller(readCount, { feed });
		this.countSlowPoller = createLivePoller(readCount, { feed, whileHidden: true });
		this.listPoller = createLivePoller(async (run) => {
			if (run.reason === 'events') return;
			try {
				const l = await this.api.list({ state: 'open' }, { signal: run.signal });
				if (!run.active()) return;
				this.rows = l.notifications;
				this.unread = l.unread;
				this.listLoaded = true;
				this.loaded = true;
				this.error = null;
			} catch (e) {
				if (run.active()) this.error = 'Could not read notifications. Retrying.';
				throw e;
			}
		}, { feed });
	}

	start() {
		if (this.destroyed) return;
		if (typeof document === 'undefined' || document.visibilityState !== 'hidden') this.countPoller.start();
		else this.countSlowPoller.start();
		if (typeof document !== 'undefined') document.addEventListener('visibilitychange', this.onVisibility);
	}

	// Hidden: only the slow count runs, and the list stops with the panel it belongs to. Shown: one read at once.
	private readonly onVisibility = () => {
		if (document.visibilityState === 'hidden') {
			this.countPoller.stop();
			this.listPoller.stop();
			this.countSlowPoller.start();
		} else {
			this.countSlowPoller.stop();
			this.countPoller.start();
			if (this.isOpen) this.listPoller.start();
		}
	};

	/** The panel opened: read the list now and on each signal while it stays open. */
	open() {
		if (this.destroyed || this.isOpen) return;
		this.isOpen = true;
		if (typeof document === 'undefined' || document.visibilityState !== 'hidden') this.listPoller.start();
	}

	/** The panel closed: stop reading the list; the rows stay for the next open. */
	close() {
		this.isOpen = false;
		this.listPoller.stop();
	}

	destroy() {
		this.destroyed = true;
		this.isOpen = false;
		if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', this.onVisibility);
		this.countPoller.stop();
		this.countSlowPoller.stop();
		this.listPoller.stop();
	}

	/** Mark one row read: local state moves at once, and the server's count corrects it on the next signal. */
	async markRead(id: string): Promise<boolean> {
		const row = this.rows.find((r) => r.id === id);
		try {
			const updated = await this.api.markRead(id);
			if (this.destroyed) return true;
			const was = row ? isUnread(row) : false;
			const readAt = updated?.read_at ?? new Date().toISOString();
			this.rows = this.rows.map((r) => (r.id === id ? { ...r, read_at: r.read_at ?? readAt } : r));
			if (was) this.unread = Math.max(0, this.unread - 1);
			this.error = null;
			return true;
		} catch {
			this.error = 'Could not mark the notification read. Try again.';
			return false;
		}
	}

	/** Dismiss one row: it leaves the list now. */
	async dismiss(id: string): Promise<boolean> {
		const row = this.rows.find((r) => r.id === id);
		try {
			await this.api.dismiss(id);
			if (this.destroyed) return true;
			this.rows = this.rows.filter((r) => r.id !== id);
			if (row && isUnread(row)) this.unread = Math.max(0, this.unread - 1);
			this.error = null;
			return true;
		} catch {
			this.error = 'Could not dismiss the notification. Try again.';
			return false;
		}
	}

	/** Mark every open unread row read, in all organizations. */
	async readAll(): Promise<boolean> {
		try {
			await this.api.readAll();
			if (this.destroyed) return true;
			const now = new Date().toISOString();
			this.rows = this.rows.map((r) => (isUnread(r) ? { ...r, read_at: now } : r));
			this.unread = 0;
			this.error = null;
			return true;
		} catch {
			this.error = 'Could not mark the notifications read. Try again.';
			return false;
		}
	}
}

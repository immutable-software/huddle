import { ApiError, type Problem } from '$lib/api';

/**
 * Notifications (IMM-3441, epic IMM-3435, docs/design/notifications.md sections 6 and 8): the client and the types.
 * The routes are written against the design while the API (IMM-3438) is built, so the paths and the wire shapes live
 * here and nowhere else. Per owner decision 5 they span ALL organizations: nothing here sends an organization, the
 * count is the total, and each row names its own organization.
 */

export const NOTIFICATIONS_PATH = '/api/v1/me/notifications';
export const NOTIFICATIONS_COUNT_PATH = `${NOTIFICATIONS_PATH}/count`;
export const NOTIFICATIONS_READ_ALL_PATH = `${NOTIFICATIONS_PATH}/read-all`;
export const notificationReadPath = (id: string) => `${NOTIFICATIONS_PATH}/${encodeURIComponent(id)}/read`;
export const notificationDismissPath = (id: string) => `${NOTIFICATIONS_PATH}/${encodeURIComponent(id)}/dismiss`;

/** The most rows one list read asks for (the design's default is 50, its largest 100). */
export const NOTIFICATIONS_LIMIT = 50;

/** What a notification is about; the server may add kinds, so a reader treats an unknown one as plain. */
export type NotificationKind = 'session_invitation' | 'session_mention' | (string & {});
/** How a row's ask ended: `acted` (joined or dismissed), `withdrawn` (cancelled or removed), `expired` (session gone or access lost). */
export type NotificationResolution = 'acted' | 'withdrawn' | 'expired';

/** One row of GET /me/notifications. Timestamps are RFC 3339 or null. */
export interface Notification {
	id: string;
	kind: NotificationKind;
	created_at: string;
	read_at: string | null;
	dismissed_at: string | null;
	resolved_at: string | null;
	resolution: NotificationResolution | null;
	organization: { id: string; slug: string; name: string };
	project: { id: string; slug: string; name: string };
	session: { id: string; title: string };
	actor: { user_id: string };
	excerpt: string;
}

/** GET /me/notifications: `unread` is the total across organizations. */
export interface NotificationList {
	notifications: Notification[];
	unread: number;
}

/** GET /me/notifications/count: the total, and each organization's share. */
export interface NotificationCount {
	unread: number;
	by_organization: { organization_id: string; unread: number }[];
}

export interface NotificationQuery {
	/** `open` (default) leaves out dismissed rows; `all` keeps them. */
	state?: 'open' | 'all';
	limit?: number;
	/** Cursor: rows created before this RFC 3339 time, newest first. */
	before?: string;
}

type Opts = { signal?: AbortSignal; fetch?: typeof globalThis.fetch };

async function call<T>(method: 'GET' | 'POST', path: string, opts: Opts, query?: Record<string, string>): Promise<T> {
	const qs = query && Object.keys(query).length > 0 ? `?${new URLSearchParams(query)}` : '';
	const res = await (opts.fetch ?? globalThis.fetch)(path + qs, { method, headers: { Accept: 'application/json' }, ...(opts.signal ? { signal: opts.signal } : {}) });
	if (!res.ok) {
		let problem: Problem | undefined;
		try {
			problem = (await res.json()) as Problem;
		} catch {
			// no problem body
		}
		throw new ApiError(res.status, `${method} ${path}`, problem);
	}
	return (await res.json()) as T;
}

/** GET /me/notifications: the caller's notifications across all organizations, newest first. */
export async function listNotifications(q: NotificationQuery = {}, opts: Opts = {}): Promise<NotificationList> {
	const query: Record<string, string> = {};
	if (q.state) query.state = q.state;
	query.limit = String(q.limit ?? NOTIFICATIONS_LIMIT);
	if (q.before) query.before = q.before;
	const data = await call<NotificationList>('GET', NOTIFICATIONS_PATH, opts, query);
	return { notifications: data.notifications ?? [], unread: data.unread ?? 0 };
}

/** GET /me/notifications/count: cheap; what the badge reads. */
export async function notificationCount(opts: Opts = {}): Promise<NotificationCount> {
	const data = await call<NotificationCount>('GET', NOTIFICATIONS_COUNT_PATH, opts);
	return { unread: data.unread ?? 0, by_organization: data.by_organization ?? [] };
}

/** POST /me/notifications/{id}/read: 200 with the row; idempotent. */
export function markNotificationRead(id: string, opts: Opts = {}): Promise<Notification> {
	return call('POST', notificationReadPath(id), opts);
}

/** POST /me/notifications/{id}/dismiss: 200 (the row is answered, not relied on); idempotent. */
export async function dismissNotification(id: string, opts: Opts = {}): Promise<void> {
	await call('POST', notificationDismissPath(id), opts);
}

/** POST /me/notifications/read-all: marks every open unread row read, in all organizations; answers `{updated}`. */
export function markAllNotificationsRead(opts: Opts = {}): Promise<{ updated: number }> {
	return call('POST', NOTIFICATIONS_READ_ALL_PATH, opts);
}

/** Whether a row counts as unread (the design's rule: not read, dismissed or resolved). */
export const isUnread = (n: Notification) => !n.read_at && !n.dismissed_at && !n.resolved_at;

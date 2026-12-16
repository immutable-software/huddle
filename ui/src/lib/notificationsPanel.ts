import type { SessionInvitation } from '$lib/api';
import { isUnread, type Notification } from '$lib/notifications';

/**
 * The pure parts of the notifications panel (IMM-3443, docs/design/notifications.md section 3). Rows span all
 * organizations (owner decision 5); each names its own organization.
 */

export const INVITATION_KIND = 'session_invitation';
export const MENTION_KIND = 'session_mention';

/**
 * The rows the panel shows. An invitation is one row per session: when the stored list holds two for the same session
 * (a re-invite after a dismiss keeps the old row resolved) only the newest stays, the rows being newest first. Other
 * kinds are kept as they come.
 */
export function panelRows(rows: readonly Notification[]): Notification[] {
	const seen = new Set<string>();
	const out: Notification[] = [];
	for (const r of rows) {
		if (r.dismissed_at) continue;
		if (r.kind === INVITATION_KIND) {
			if (seen.has(r.session.id)) continue;
			seen.add(r.session.id);
		}
		out.push(r);
	}
	return out;
}

/**
 * The open invitation a row stands for, by session id: the Sessions accordion's Invitations group (the controller's
 * list, which GET /session-invitations fills) is the source of truth for what can still be joined, so Join and Dismiss
 * act on that entry and a row it no longer holds has no buttons. This is the de-duplication by session id the design
 * names: one invitation, one set of actions, whichever list it is answered from.
 */
export function openInvitation(row: Notification, invitations: readonly SessionInvitation[]): SessionInvitation | undefined {
	if (row.kind !== INVITATION_KIND || row.resolved_at) return undefined;
	return invitations.find((i) => i.session_id === row.session.id);
}

/** What a row says about itself, without the actor (the row names the actor in its own element). */
export function rowVerb(row: Notification): string {
	if (row.kind === INVITATION_KIND) return 'invited you to';
	if (row.kind === MENTION_KIND) return 'mentioned you in';
	return 'wrote in';
}

/** The note on a resolved row ("Joined or dismissed", "Withdrawn", "Expired"); empty for an open one. */
export function resolvedText(row: Notification): string {
	if (!row.resolved_at) return '';
	if (row.resolution === 'withdrawn') return 'Withdrawn';
	if (row.resolution === 'expired') return 'Expired';
	return 'Answered';
}

export const unreadRow = isUnread;

/**
 * The status of an MCP server row (IMM-3631). It says only what is true: "Connected" is for an OAuth server that has a
 * connection, "Sign in needed" for an OAuth server that has none, "Sign in again" (IMM-3643) for one whose sign-in expired with nothing to renew it, "Unreachable" when the server could not be reached
 * (the list's status is `error`, or listing its tools failed), and "Disabled" for a server that is switched off (it is
 * never probed, so it is never an error). A reachable server that needs no sign-in has a green dot and no badge.
 */
export type McpStatusKind = 'connected' | 'ok' | 'signin' | 'expired' | 'unreachable' | 'disabled';

export type McpStatus = {
	kind: McpStatusKind;
	/** The badge text; empty for `ok`. */
	label: string;
	/** The dot's title: the label, plus the reason where there is one. */
	title: string;
};

type StatusSource = {
	auth_kind: string;
	oauth_connected?: boolean;
	/** connected, expired or not_connected (IMM-3643); absent from an older API. */
	auth?: string;
	status: string;
	status_detail?: string;
};

export function mcpStatusOf(s: StatusSource, toolsError?: string, enabled = true): McpStatus {
	if (!enabled) return { kind: 'disabled', label: 'Disabled', title: 'Disabled' };
	if (s.status === 'error' || toolsError) {
		const why = toolsError || s.status_detail || '';
		return { kind: 'unreachable', label: 'Unreachable', title: why ? `Unreachable: ${why}` : 'Unreachable' };
	}
	if (s.auth_kind === 'oauth') {
		// A stored token that has run out with no refresh token behind it, or one whose renewal failed, is never Connected.
		if (s.auth === 'expired' || (s.oauth_connected && s.status === 'needs_auth')) {
			return { kind: 'expired', label: 'Sign in again', title: s.status_detail || 'The sign-in expired: reconnect' };
		}
		return s.oauth_connected && s.auth !== 'not_connected'
			? { kind: 'connected', label: 'Connected', title: 'Connected' }
			: { kind: 'signin', label: 'Sign in needed', title: s.status_detail || 'Sign in needed' };
	}
	return { kind: 'ok', label: '', title: 'Working, no sign-in needed' };
}

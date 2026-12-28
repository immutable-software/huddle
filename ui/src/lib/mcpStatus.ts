/**
 * The status of an MCP server row (IMM-3631). It says only what is true: "Connected" is for an OAuth server that has a
 * connection, "Sign in needed" for an OAuth server that has none, "Unreachable" when the server could not be reached
 * (the list's status is `error`, or listing its tools failed), and a reachable server that needs no sign-in shows
 * nothing at all (a dot, no badge).
 */
export type McpStatusKind = 'connected' | 'signin' | 'unreachable' | 'none';

export type McpStatus = {
	kind: McpStatusKind;
	/** The badge text; empty for `none`. */
	label: string;
	/** The dot's title: the label, plus the reason where there is one. */
	title: string;
};

type StatusSource = {
	auth_kind: string;
	oauth_connected?: boolean;
	status: string;
	status_detail?: string;
};

export function mcpStatusOf(s: StatusSource, toolsError?: string): McpStatus {
	if (s.status === 'error' || toolsError) {
		const why = toolsError || s.status_detail || '';
		return { kind: 'unreachable', label: 'Unreachable', title: why ? `Unreachable: ${why}` : 'Unreachable' };
	}
	if (s.auth_kind === 'oauth') {
		return s.oauth_connected
			? { kind: 'connected', label: 'Connected', title: 'Connected' }
			: { kind: 'signin', label: 'Sign in needed', title: s.status_detail || 'Sign in needed' };
	}
	return { kind: 'none', label: '', title: 'No sign-in needed' };
}

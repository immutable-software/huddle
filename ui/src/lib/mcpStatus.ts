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

/** What a stored server's tools listing says about its row (IMM-3684). */
export type McpToolsStatus = {
	/** The tool count of a listing that succeeded (0 for a server that lists none). */
	count?: number;
	/** The failure in fixed words: the row is Unreachable with it as the reason. */
	error?: string;
	/** The server refused the stored sign-in: the row says "Sign in again". */
	reauth?: boolean;
};

/** One answer of `GET .../mcp-servers/{id}/tools` (the Test result) as a row's status; undefined says nothing about the row. */
export function mcpToolsStatusOf(r: { ok: boolean; reason: string; message: string; tool_count: number }): McpToolsStatus | undefined {
	if (r.ok) return { count: r.tool_count };
	switch (r.reason) {
		case 'no_tools':
			return { count: 0 };
		case 'disabled':
		case 'needs_connect': // never connected: the row already says "Sign in needed"
			return undefined;
		case 'unauthorized':
			// A refused stored sign-in is "Sign in again"; refused header credentials are a failure.
			return { error: r.message, reauth: true };
		default:
			return { error: r.message || 'The server could not be reached.' };
	}
}

export function mcpStatusOf(s: StatusSource, toolsError?: string, enabled = true, reauth = false): McpStatus {
	if (!enabled) return { kind: 'disabled', label: 'Disabled', title: 'Disabled' };
	if (reauth && s.auth_kind === 'oauth' && s.oauth_connected) {
		return { kind: 'expired', label: 'Sign in again', title: toolsError || 'The server refused the sign-in: reconnect' };
	}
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

/** The key under which a server's listing was asked: an edit or a connect changes it, so the list asks again. */
export function mcpToolsKey(s: { id: string; updated_at?: string; oauth_connected?: boolean }): string {
	return `${s.id}|${s.updated_at ?? ''}|${s.oauth_connected ? 'c' : ''}`;
}

/**
 * Ask each switched-on server's tools once per key, without blocking the page (listing dials the remote server; the
 * API caches it briefly). A failed ask says nothing about the row.
 */
export function askToolsStatuses<S extends { id: string; updated_at?: string; oauth_connected?: boolean }>(
	servers: S[],
	asked: Set<string>,
	isOn: (s: S) => boolean,
	fetchOne: (id: string) => Promise<{ ok: boolean; reason: string; message: string; tool_count: number }>,
	apply: (id: string, st: McpToolsStatus | undefined) => void
): void {
	for (const s of servers) {
		const key = mcpToolsKey(s);
		if (!isOn(s) || asked.has(key)) continue;
		asked.add(key);
		Promise.resolve()
			.then(() => fetchOne(s.id))
			.then((r) => apply(s.id, mcpToolsStatusOf(r)))
			.catch(() => {});
	}
}

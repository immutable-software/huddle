import { mcpHeaderProblem } from './mcpRules';

/**
 * Custom request headers of an MCP server (IMM-3623, IMM-3624): the rows of the Headers editor and the rules the API
 * applies to them, so a form can say what is wrong before it sends. A secret value is write-only: the API never returns
 * it, so a stored secret row comes back with an empty value and `stored` set, and sending it empty keeps the stored value.
 *
 * A project server's secret header is different (`refs`): it names a secret the project's sessions receive (the
 * project's own or its organization's) instead of holding a value. Its row's `value` is that secret's name, which the
 * API does return, so it round-trips like a plain value.
 */

/** At most this many headers per server. */
export const MCP_HEADERS_MAX = 10;

/** Headers the MCP proxy sets itself, or that frame or route a request: refused as custom headers. */
const RESERVED = new Set([
	'host',
	'content-length',
	'content-type',
	'content-encoding',
	'transfer-encoding',
	'connection',
	'keep-alive',
	'upgrade',
	'te',
	'trailer',
	'expect',
	'proxy-authorization',
	'accept',
	'accept-encoding',
	'mcp-session-id',
	'mcp-protocol-version',
	'last-event-id'
]);

/** One row of the editor. */
export type McpHeaderRow = { name: string; value: string; secret: boolean; stored: boolean };

/** A header as the API shows it. */
export type McpHeaderOut = { name: string; secret: boolean; value?: string; secret_name?: string };

/** A header as a create or a patch sends it. */
export type McpHeaderIn = { name: string; value?: string; secret?: boolean; secret_name?: string };

/** A secret's name, as the project Secrets page takes it. */
export const SECRET_NAME_PATTERN = /^[A-Z_][A-Z0-9_]{0,63}$/;

/** The editor's rows for a server's stored headers. With `refs`, a secret row's value is the secret it names. */
export function headerRowsOf(headers: McpHeaderOut[] | null | undefined, refs = false): McpHeaderRow[] {
	return (headers ?? []).map((h) => {
		if (refs && h.secret) return { name: h.name, value: h.secret_name ?? '', secret: true, stored: false };
		return { name: h.name, value: h.secret ? '' : (h.value ?? ''), secret: h.secret, stored: h.secret };
	});
}

/** The rows as the API takes them. A stored secret left blank is sent with no value, which keeps it. */
export function headerInputsOf(rows: McpHeaderRow[], refs = false): McpHeaderIn[] {
	return rows.map((r) => {
		const name = r.name.trim();
		if (r.secret && refs) return { name, secret: true, secret_name: r.value.trim() };
		if (r.secret) return r.value === '' ? { name, secret: true } : { name, value: r.value, secret: true };
		return { name, value: r.value };
	});
}

/** A short list of a server's headers for its row: names only, a secret one marked. */
export function headerSummary(headers: McpHeaderOut[] | null | undefined): string {
	return (headers ?? []).map((h) => (h.secret ? `${h.name} (secret${h.secret_name ? ` ${h.secret_name}` : ''})` : h.name)).join(', ');
}

/** Why a header name may not be used on a server of this sign-in kind, or null. */
export function mcpCustomHeaderProblem(name: string, authKind: string): string | null {
	const p = mcpHeaderProblem(name);
	if (p) return p;
	const lower = name.toLowerCase();
	if (lower === 'authorization' && authKind === 'oauth') return 'Authorization is the OAuth sign-in’s own. Choose None to send your own.';
	if (RESERVED.has(lower) || lower.startsWith('proxy-')) return `${name} is set by the MCP proxy or frames the request, so it cannot be a custom header.`;
	return null;
}

/**
 * The first problem with the rows, or null. `moved` is a changed address: a stored secret must be entered again.
 * `refs` is a project server, whose secret rows name a secret.
 */
export function mcpHeadersProblem(rows: McpHeaderRow[], authKind: string, moved = false, refs = false): string | null {
	if (rows.length > MCP_HEADERS_MAX) return `A server has at most ${MCP_HEADERS_MAX} headers.`;
	const seen = new Set<string>();
	for (const r of rows) {
		const name = r.name.trim();
		const p = mcpCustomHeaderProblem(name, authKind);
		if (p) return p;
		const lower = name.toLowerCase();
		if (seen.has(lower)) return `${name} is listed twice.`;
		seen.add(lower);
		if (r.secret && refs) {
			const secret = r.value.trim();
			if (secret === '') return `Name the secret whose value ${name} sends.`;
			if (!SECRET_NAME_PATTERN.test(secret)) return `A secret name is upper-case letters, digits and underscores (${name}).`;
			continue;
		}
		if (r.value === '') {
			if (!r.secret) return `Enter a value for ${name}.`;
			if (!r.stored) return `Enter the secret value for ${name}.`;
			if (moved) return `Enter the secret value for ${name} again: the address changed.`;
		}
		// eslint-disable-next-line no-control-regex
		if (/[\x00-\x08\x0a-\x1f\x7f]/.test(r.value)) return `The value of ${name} has a line break or control character.`;
	}
	return null;
}

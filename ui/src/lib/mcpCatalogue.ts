import { MCP_NAME_MAX, MCP_PERSONAL_PREFIX } from './mcpRules';

/**
 * Helpers for the shared MCP sign-in apps and the catalogue built from them (IMM-3678, server IMM-3671).
 * The server is the authority for every rule here; these mirror it so the form can say what a save does before it
 * is sent.
 */

/** Google's authorization server, the issuer a Google url is pinned to. */
export const GOOGLE_ISSUER = 'https://accounts.google.com';

/** What the notice says while a Google app is in Testing mode (docs/mcp-oauth.md). */
export const GOOGLE_TESTING_NOTE =
	'While the Google app is in Testing mode, only the test users listed on it (up to 100) can connect. Add each person in the Google Cloud console, or publish the app.';

/** The detail the server sets on a server signed out by an app change (MCPDetailSharedClientChanged). */
export const SHARED_CLIENT_CHANGED = "The administrator changed or removed this server's sign-in app: connect again.";

/** True for the notice, whichever apostrophe the API used. */
export function isSharedClientChanged(detail: string | undefined): boolean {
	return !!detail && detail.replace(/[’']/g, "'").startsWith('The administrator changed or removed this server');
}

/** Whether a server url is one of Google's (Gmail, Calendar, Drive and so on). */
export function isGoogleUrl(raw: string): boolean {
	try {
		const h = new URL(raw.trim()).hostname.toLowerCase();
		return h === 'googleapis.com' || h.endsWith('.googleapis.com');
	} catch {
		return false;
	}
}

/** The issuer to prefill for a url: Google's for a Google url, otherwise none. */
export function suggestedIssuer(raw: string): string {
	return isGoogleUrl(raw) ? GOOGLE_ISSUER : '';
}

/** The key the server matches urls by: scheme, host and path, a trailing slash ignored. */
function resourceKey(raw: string): string {
	try {
		const u = new URL(raw.trim());
		return `${u.protocol}//${u.host}${u.pathname.replace(/\/+$/, '')}`.toLowerCase();
	} catch {
		return raw.trim();
	}
}

export function sameResource(a: string, b: string): boolean {
	return resourceKey(a) === resourceKey(b);
}

export type RotationInput = {
	url: string;
	issuer: string;
	clientID: string;
	/** A secret typed in the Replace field; empty when none. */
	secret: string;
	scope: string;
};

export type Rotation = {
	/** The fields whose change signs every connected user out. */
	signsOut: string[];
	/** The fields whose change keeps every connection. */
	keeps: string[];
};

/**
 * What saving an edit does to the users connected through the app: a new client id, server url or issuer signs them
 * all out (their tokens were issued to the old client); a new secret or scope keeps them (same client id).
 */
export function rotationEffects(was: { server_url: string; issuer: string; client_id: string; scope: string }, now: RotationInput): Rotation {
	const signsOut: string[] = [];
	const keeps: string[] = [];
	if (now.clientID.trim() !== was.client_id) signsOut.push('client id');
	if (!sameResource(now.url, was.server_url)) signsOut.push('server url');
	if (now.issuer.trim() !== was.issuer) signsOut.push('issuer');
	if (now.secret !== '') keeps.push('client secret');
	if (now.scope.trim() !== was.scope) keeps.push('scope');
	return { signsOut, keeps };
}

/** "3 users" and so on, for the signed_out count after a save or a delete. */
export function signedOutText(n: number): string {
	if (n <= 0) return 'No one was signed out.';
	return `${n} ${n === 1 ? 'user was' : 'users were'} signed out and must connect again.`;
}

/** The personal server name for a catalogue entry: my_ then the entry's name as the name rules allow. */
export function catalogueServerName(entryName: string, taken: Set<string> = new Set()): string {
	const room = MCP_NAME_MAX - MCP_PERSONAL_PREFIX.length;
	let base = entryName
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, '_')
		.replace(/^_+|_+$/g, '');
	if (!/^[a-z]/.test(base)) base = `app${base}`;
	base = base.slice(0, room).replace(/_+$/, '');
	let name = `${MCP_PERSONAL_PREFIX}${base}`;
	for (let i = 2; taken.has(name); i++) {
		const suffix = `_${i}`;
		name = `${MCP_PERSONAL_PREFIX}${base.slice(0, room - suffix.length).replace(/_+$/, '')}${suffix}`;
	}
	return name;
}

/** A glyph for a catalogue entry, from its name or url (decorative: the name stays the label). */
export function catalogueIcon(name: string, url: string): string {
	const n = name.toLowerCase();
	if (n.includes('mail')) return '✉';
	if (n.includes('calendar')) return '📅';
	if (n.includes('drive') || n.includes('docs') || n.includes('sheets')) return '🗂';
	return isGoogleUrl(url) ? 'G' : '⊕';
}

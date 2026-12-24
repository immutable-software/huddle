/**
 * Where to go back to after signing in. Sign-in is a server redirect that always lands on `/` (the server ignores a
 * return_to), so a page that sends a signed-out visitor to sign in keeps its address in this tab's sessionStorage,
 * and the home page goes there once it sees the user signed in. Only a path of this app counts: never another origin.
 * An entry is for the sign-in it was made for: it lasts RETURN_TTL_MS, and the first signed-in read takes it either way.
 */

const KEY = 'huddle.signInReturn';
/** Long enough for a Google sign-in, short enough that an abandoned one does not steer a later visit. */
export const RETURN_TTL_MS = 15 * 60 * 1000;

/** A path of this app: starts with one `/`, not `//` or `/\` (which a browser reads as another host). */
function isLocalPath(path: unknown): path is string {
	return typeof path === 'string' && path.startsWith('/') && !path.startsWith('//') && !path.startsWith('/\\');
}

/** Remember `path` (with its search) to return to after signing in. */
export function rememberSignInReturn(path: string, now = Date.now()): void {
	if (!isLocalPath(path)) return;
	try {
		sessionStorage.setItem(KEY, JSON.stringify({ path, at: now }));
	} catch {
		// A blocked store: the visitor lands on the home page, as before.
	}
}

/**
 * The remembered path, once: it is forgotten as it is read. Null when there is none, it has expired, or it is not a
 * path of this app.
 */
export function takeSignInReturn(now = Date.now()): string | null {
	try {
		const raw = sessionStorage.getItem(KEY);
		sessionStorage.removeItem(KEY);
		if (raw === null) return null;
		const { path, at } = JSON.parse(raw) as { path?: unknown; at?: unknown };
		if (typeof at !== 'number' || now - at < 0 || now - at > RETURN_TTL_MS) return null;
		return isLocalPath(path) ? path : null;
	} catch {
		return null;
	}
}

/** What a stored return address points at, named from the address alone: a signed-out visitor may call no API. */
export type SignInTarget = { kind: 'file'; file: string; project: string } | { kind: 'session' | 'project'; project: string } | { kind: 'link' };

/** The remembered path without taking it: the sign-in page reads it to say what was shared; the home page takes it after sign-in. */
export function peekSignInReturn(now = Date.now()): string | null {
	try {
		const raw = sessionStorage.getItem(KEY);
		if (raw === null) return null;
		const { path, at } = JSON.parse(raw) as { path?: unknown; at?: unknown };
		if (typeof at !== 'number' || now - at < 0 || now - at > RETURN_TTL_MS) return null;
		return isLocalPath(path) ? path : null;
	} catch {
		return null;
	}
}

function decoded(s: string): string {
	try {
		return decodeURIComponent(s);
	} catch {
		return s;
	}
}

/** Name what a return address points at: a project file (its name and project), a session or a project (by slug), else a neutral link. */
export function describeSignInReturn(path: string): SignInTarget {
	const [pathname, search = ''] = path.split('#')[0].split('?');
	const seg = pathname.split('/').filter(Boolean).map(decoded);
	if (seg[0] !== 'projects' || !seg[1]) return { kind: 'link' };
	const project = seg[1];
	const file = new URLSearchParams(search).get('file');
	if (seg[2] === 'files' && file) return { kind: 'file', file: file.split('/').pop() || file, project };
	if (seg[2] === 'activity' && seg[3]) return { kind: 'session', project };
	return { kind: 'project', project };
}

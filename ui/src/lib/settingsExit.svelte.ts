import { isGlobalAdmin, type Me } from '$lib/api';
import { SESSION_PARAM } from '$lib/sessions';

/**
 * Leaving Settings (IMM-3618). Settings is the project, organization and account pages. Where a person entered it from
 * is kept per browser tab (sessionStorage, so it survives a reload and a second tab keeps its own), and Close goes
 * there, not to the previous settings page. With nothing kept (a settings link opened directly) Close goes to the last
 * open session, else the sessions list. The shell's Settings bar draws the crumbs a settings layout registers.
 */
export const RETURN_KEY = 'huddle.settingsReturn';

export type SettingsReturn = { href: string; scroll: number };
export type SettingsCrumb = { label: string; href?: string };

/** Top-level paths that are Settings: a project's pages, the organization's, Settings itself and the account's. */
const ROOTS = new Set(['projects', 'orgs', 'settings', 'account', 'admin']);

/** Whether a path is a settings page. */
export function isSettingsPath(pathname: string): boolean {
	const root = pathname.split('/').filter(Boolean)[0];
	return root !== undefined && ROOTS.has(root);
}

export function readReturn(): SettingsReturn | null {
	try {
		const raw = sessionStorage.getItem(RETURN_KEY);
		if (raw === null) return null;
		const v = JSON.parse(raw) as Record<string, unknown>;
		// Only an app address of our own, never a scheme or another host.
		if (typeof v.href !== 'string' || !v.href.startsWith('/') || v.href.startsWith('//')) return null;
		return { href: v.href, scroll: typeof v.scroll === 'number' ? v.scroll : 0 };
	} catch {
		return null;
	}
}

export function writeReturn(r: SettingsReturn): void {
	try {
		sessionStorage.setItem(RETURN_KEY, JSON.stringify(r));
	} catch {
		// A blocked store: Close falls back to the last session.
	}
}

export function clearReturn(): void {
	try {
		sessionStorage.removeItem(RETURN_KEY);
	} catch {
		// Nothing to clear.
	}
}

/**
 * A navigation from `from` to `to` (paths with their query): entering Settings from outside records where from; leaving
 * Settings forgets it. Moving between settings pages keeps it. A first load (no `from`) changes nothing, so a reload keeps it.
 */
export function trackNavigation(from: { pathname: string; search: string } | null, to: { pathname: string } | null, scroll: number): void {
	if (!from || !to) return;
	const fromIn = isSettingsPath(from.pathname);
	const toIn = isSettingsPath(to.pathname);
	if (toIn && !fromIn) writeReturn({ href: from.pathname + from.search, scroll });
	else if (!toIn && fromIn) clearReturn();
}

/** Where Close goes: the kept return point, else the last open session, else the sessions list. */
export function closeTarget(lastSession: string | null): SettingsReturn {
	return readReturn() ?? { href: lastSession ? `/?${SESSION_PARAM}=${encodeURIComponent(lastSession)}` : '/', scroll: 0 };
}

/** What Close names: the session when the address opens one, else the page's name. */
export function closeLabel(href: string): string {
	const url = new URL(href, 'http://x');
	if (url.searchParams.has(SESSION_PARAM)) return 'your session';
	if (url.pathname === '/') return 'Sessions';
	const root = url.pathname.split('/').filter(Boolean)[0];
	return root ? root.charAt(0).toUpperCase() + root.slice(1) : 'Sessions';
}

/** The crumbs the open settings page registered (null elsewhere), and a note owed after Close. */
class SettingsChrome {
	crumbs = $state.raw<readonly SettingsCrumb[] | null>(null);
	/** A change that needs a session restart to take effect, said once on the page Close lands on. */
	restartNote = $state('');

	register(items: readonly SettingsCrumb[]): () => void {
		this.crumbs = items;
		return () => {
			if (this.crumbs === items) this.crumbs = null;
		};
	}
}

export const settingsChrome = new SettingsChrome();

/** The Settings crumb's address: the install admin area for a global Admin, the only person it admits; else their own account settings. */
export function settingsRootHref(me: Me | null): string {
	return isGlobalAdmin(me) ? '/settings' : '/account/appearance';
}

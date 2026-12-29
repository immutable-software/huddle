import type { SectionMenuItem } from '$lib/sectionMenu';

/**
 * The Account section's menu (IMM-2941). Subscriptions (IMM-2957) is the user's own Claude subscriptions. General (IMM-3634) is `/account` itself, the landing page; MCP Servers
 * (`/account/mcp-servers`) is where a personal MCP sign-in ends, and the old Connections page redirects to it. Activity is the Sessions page: the Activity page became it (IMM-2847, `/activity`
 * redirects there), so the entry leaves the section for it and is never the open one.
 */
export function accountMenu(pathname: string): SectionMenuItem[] {
	const path = pathname.replace(/\/+$/, '') || '/';
	return [
		{ key: 'general', label: 'General', href: '/account', current: path === '/account' },
		{ key: 'mcp-servers', label: 'MCP Servers', href: '/account/mcp-servers', current: path === '/account/mcp-servers' },
		{ key: 'subscriptions', label: 'Subscriptions', href: '/account/subscriptions', current: path === '/account/subscriptions' },
		{ key: 'tokens', label: 'Tokens', href: '/account/tokens', current: path === '/account/tokens' },
		{ key: 'appearance', label: 'Appearance', href: '/account/appearance', current: path === '/account/appearance' },
		{ key: 'activity', label: 'Activity', href: '/' }
	];
}

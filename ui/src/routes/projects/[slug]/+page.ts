import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';
import { PROJECT_SEGMENTS, projectSectionOfTab } from '$lib/routing';

/**
 * The bare `/projects/<ref>` and its old `?tab=` form (IMM-2779) are not a page since IMM-3310: they go to the
 * project's page the tab names (Sessions without one; `default` is Providers, `kubernetes` General). The rest of the
 * query is kept: it names the organization, the folder and file, a run, an MCP sign-in result. `<ref>` is a slug or an
 * old id; the layout resolves either.
 */
export const load: PageLoad = ({ params, url }) => {
	const rest = new URLSearchParams(url.searchParams);
	const section = projectSectionOfTab(rest.get('tab'), 'sessions');
	rest.delete('tab');
	const q = rest.toString();
	redirect(308, `/projects/${encodeURIComponent(params.slug)}/${PROJECT_SEGMENTS[section]}${q ? `?${q}` : ''}`);
};

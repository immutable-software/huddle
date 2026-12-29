import { redirect } from '@sveltejs/kit';
import type { PageLoad } from './$types';

/** The old Account > Connections page (IMM-3634) is MCP Servers now; a bookmark and a sign-in return still land there. */
export const load: PageLoad = ({ url }) => {
	redirect(308, `/account/mcp-servers${url.search}`);
};

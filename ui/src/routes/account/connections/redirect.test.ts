import { describe, it, expect } from 'vitest';
import { load } from './+page';

function target(href: string): { status: number; location: string } {
	try {
		(load as unknown as (e: { url: URL }) => void)({ url: new URL(href) });
	} catch (e) {
		return e as { status: number; location: string };
	}
	throw new Error('did not redirect');
}

describe('/account/connections redirects to MCP Servers (IMM-3634)', () => {
	it('is a permanent redirect', () => {
		const r = target('https://huddle.test/account/connections');
		expect(r.status).toBe(308);
		expect(r.location).toBe('/account/mcp-servers');
	});

	it('keeps a sign-in outcome in the address', () => {
		expect(target('https://huddle.test/account/connections?mcp_result=connected&mcp_server=my_wiki').location).toBe(
			'/account/mcp-servers?mcp_result=connected&mcp_server=my_wiki'
		);
	});
});

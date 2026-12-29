import { describe, expect, it } from 'vitest';
import { accountMenu } from './accountMenu';

describe('the Account menu (IMM-2941)', () => {
	it('lists General, MCP Servers, Subscriptions, Tokens, Appearance and Activity, with their addresses', () => {
		expect(accountMenu('/account').map((i) => [i.label, i.href])).toEqual([
			['General', '/account'],
			['MCP Servers', '/account/mcp-servers'],
			['Subscriptions', '/account/subscriptions'],
			['Tokens', '/account/tokens'],
			['Appearance', '/account/appearance'],
			['Activity', '/']
		]);
	});

	it.each([
		['/account', 'general'],
		['/account/', 'general'],
		['/account/mcp-servers', 'mcp-servers'],
		['/account/subscriptions', 'subscriptions'],
		['/account/tokens', 'tokens'],
		['/account/appearance', 'appearance']
	])('marks only %s as the open entry (%s)', (path, key) => {
		expect(accountMenu(path).filter((i) => i.current).map((i) => i.key)).toEqual([key]);
	});

	it('never marks Activity: it leaves the section for the home page (step H gives it a target)', () => {
		expect(accountMenu('/').filter((i) => i.current)).toEqual([]);
	});
});

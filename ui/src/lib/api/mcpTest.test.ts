import { describe, expect, it, vi } from 'vitest';
import { mcpRegistry } from './mcpRegistry';
import { testMcpServer } from './personalMcp';
import type { ApiClient } from './index';

const answer = { ok: true, reason: 'ok', message: 'Reached the server, 1 tool.', tool_count: 1, tools: ['a'] };

function client() {
	const POST = vi.fn(async (_path: string, _opts: unknown) => ({ data: answer, error: undefined, response: { ok: true, status: 200 } }));
	return { c: { POST } as unknown as ApiClient, POST };
}

describe('the Test routes (IMM-3636)', () => {
	it.each([
		[{ tier: 'project', id: 'p1' } as const, undefined, '/api/v1/projects/{projectID}/mcp-servers/test', { projectID: 'p1' }],
		[{ tier: 'project', id: 'p1' } as const, 's1', '/api/v1/projects/{projectID}/mcp-servers/{serverID}/test', { projectID: 'p1', serverID: 's1' }],
		[{ tier: 'organization', id: 'o1' } as const, undefined, '/api/v1/orgs/{orgID}/mcp-servers/test', { orgID: 'o1' }],
		[{ tier: 'organization', id: 'o1' } as const, 's1', '/api/v1/orgs/{orgID}/mcp-servers/{serverID}/test', { orgID: 'o1', serverID: 's1' }],
		[{ tier: 'install' } as const, undefined, '/api/v1/admin/mcp-servers/test', {}],
		[{ tier: 'install' } as const, 's1', '/api/v1/admin/mcp-servers/{serverID}/test', { serverID: 's1' }]
	])('%j %s posts to its tier', async (scope, serverID, path, params) => {
		const { c, POST } = client();
		const r = await mcpRegistry(scope, c).test(serverID, { url: 'https://x.example' });
		expect(r.tool_count).toBe(1);
		expect(POST).toHaveBeenCalledWith(path, { params: { path: params }, body: { url: 'https://x.example' } });
	});

	it('the personal routes', async () => {
		const { c, POST } = client();
		await testMcpServer(c, undefined, { url: 'https://x.example' });
		await testMcpServer(c, 's1', {});
		expect(POST.mock.calls[0][0]).toBe('/api/v1/me/mcp-servers/test');
		expect(POST.mock.calls[1]).toEqual(['/api/v1/me/mcp-servers/{serverID}/test', { params: { path: { serverID: 's1' } }, body: {} }]);
	});
});

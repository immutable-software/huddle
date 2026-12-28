import { describe, expect, it } from 'vitest';
import { headerInputsOf, headerRowsOf, mcpHeadersProblem, MCP_HEADERS_MAX, type McpHeaderRow } from './mcpHeaders';

const row = (over: Partial<McpHeaderRow> = {}): McpHeaderRow => ({ name: 'X-A', value: 'v', secret: false, stored: false, ...over });

describe('MCP custom headers (IMM-3623)', () => {
	it('reads a stored secret as blank and sends it back with no value, which keeps it', () => {
		const rows = headerRowsOf([
			{ name: 'X-Key', secret: true },
			{ name: 'X-Tenant', secret: false, value: 'acme' }
		]);
		expect(rows).toEqual([
			{ name: 'X-Key', value: '', secret: true, stored: true },
			{ name: 'X-Tenant', value: 'acme', secret: false, stored: false }
		]);
		expect(headerInputsOf(rows)).toEqual([{ name: 'X-Key', secret: true }, { name: 'X-Tenant', value: 'acme' }]);
		expect(mcpHeadersProblem(rows, 'none')).toBeNull();
	});

	it('refuses protected names, duplicates, missing values and too many', () => {
		for (const name of ['Host', 'content-length', 'Connection', 'Transfer-Encoding', 'Mcp-Session-Id', 'Accept', 'Proxy-Foo', 'bad name', ''])
			expect(mcpHeadersProblem([row({ name })], 'none'), name).not.toBeNull();
		expect(mcpHeadersProblem([row({ name: 'Authorization' })], 'oauth')).toMatch(/OAuth/);
		expect(mcpHeadersProblem([row({ name: 'Authorization' })], 'none')).toBeNull();
		expect(mcpHeadersProblem([row({ name: 'X-A' }), row({ name: 'x-a' })], 'none')).toMatch(/twice/);
		expect(mcpHeadersProblem([row({ value: '' })], 'none')).toMatch(/Enter a value/);
		expect(mcpHeadersProblem([row({ value: '', secret: true })], 'none')).toMatch(/secret value/);
		expect(mcpHeadersProblem([row({ value: '', secret: true, stored: true })], 'none', true)).toMatch(/address changed/);
		expect(mcpHeadersProblem([row({ value: 'a\nb' })], 'none')).toMatch(/line break/);
		const many = Array.from({ length: MCP_HEADERS_MAX + 1 }, (_, i) => row({ name: `X-${i}` }));
		expect(mcpHeadersProblem(many, 'none')).toMatch(/at most/);
	});
});

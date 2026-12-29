import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import McpTestButton from './McpTestButton.svelte';
import McpEditForm from './McpEditForm.svelte';
import { ApiError } from '$lib/api';
import { mcpAddress } from '$lib/mcpRules';
import type { McpTestResult } from '$lib/api/mcpTest';

afterEach(cleanup);

const ok: McpTestResult = { ok: true, reason: 'ok', message: 'Reached the server, 12 tools.', tool_count: 12, tools: ['a', 'b', 'c'] };

describe('McpTestButton (IMM-3636)', () => {
	it('sends the form body and shows the count with the first names', async () => {
		const send = vi.fn(async () => ok);
		render(McpTestButton, { body: () => ({ url: 'https://x.example/mcp' }), send });
		await fireEvent.click(screen.getByRole('button', { name: /Test/ }));
		const r = await screen.findByTestId('mcp-test-result');
		expect(send).toHaveBeenCalledWith({ url: 'https://x.example/mcp' });
		expect(r.textContent).toContain('Reached the server, 12 tools.');
		expect(r.textContent).toContain('a, b, c, …');
	});

	it('shows a failure with its words, and a problem in the form without calling the server', async () => {
		const send = vi.fn(async () => ({ ok: false, reason: 'tls', message: 'The TLS handshake failed: the certificate has expired.', tool_count: 0, tools: [] }));
		let problem: string | null = null;
		render(McpTestButton, { body: () => problem ?? { url: 'https://x.example' }, send });
		await fireEvent.click(screen.getByRole('button', { name: /Test/ }));
		expect((await screen.findByTestId('mcp-test-result')).textContent).toContain('TLS handshake failed');
		problem = 'Enter an address.';
		await fireEvent.click(screen.getByRole('button', { name: /Test/ }));
		await waitFor(() => expect(screen.getByTestId('mcp-test-result').textContent).toContain('Enter an address.'));
		expect(send).toHaveBeenCalledTimes(1);
	});

	it('says what a 429 means', async () => {
		const send = vi.fn(async () => {
			throw new ApiError(429, 'POST /x', undefined);
		});
		render(McpTestButton, { body: () => ({}), send });
		await fireEvent.click(screen.getByRole('button', { name: /Test/ }));
		expect((await screen.findByTestId('mcp-test-result')).textContent).toContain('Too many tests');
	});
});

describe('McpEditForm Test button (IMM-3636)', () => {
	const server = {
		name: 'wiki',
		url: 'https://wiki.example/mcp',
		transport: 'http',
		auth_kind: 'none',
		headers: [{ name: 'X-Key', secret: true }]
	};

	it('tests with every value of the form, a stored secret left blank, without saving', async () => {
		const ontest = vi.fn(async () => ok);
		const onsave = vi.fn();
		render(McpEditForm, { server, onsave, oncancel: () => {}, ontest });
		await fireEvent.click(screen.getByRole('button', { name: /Test/ }));
		await screen.findByTestId('mcp-test-result');
		expect(ontest).toHaveBeenCalledWith({
			url: 'https://wiki.example/mcp',
			transport: 'http',
			auth_kind: 'none',
			headers: [{ name: 'X-Key', secret: true }]
		});
		expect(onsave).not.toHaveBeenCalled();
	});

	it('refuses to test a moved address while a stored secret is blank', async () => {
		const ontest = vi.fn(async () => ok);
		render(McpEditForm, { server, onsave: vi.fn(), oncancel: () => {}, ontest });
		await fireEvent.input(screen.getByLabelText('Server address'), { target: { value: 'https://other.example/mcp' } });
		await fireEvent.click(screen.getByRole('button', { name: /Test/ }));
		expect((await screen.findByTestId('mcp-test-result')).textContent).toContain('again');
		expect(ontest).not.toHaveBeenCalled();
	});

	it('has no Test button without a test route', () => {
		render(McpEditForm, { server, onsave: vi.fn(), oncancel: () => {} });
		expect(screen.queryByRole('button', { name: /Test/ })).toBeNull();
	});
});

describe('mcpAddress', () => {
	it('keeps the scheme, host, port and path, without a trailing slash', () => {
		expect(mcpAddress('http://litellm.llm.svc:4000/mcp')).toBe('http://litellm.llm.svc:4000/mcp');
		expect(mcpAddress('https://x.example/')).toBe('https://x.example');
	});
});

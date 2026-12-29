import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import { goto } from '$app/navigation';
import Page from './+page.svelte';
import { listMcpServers } from '$lib/api/personalMcp';

const state = vi.hoisted(() => ({ search: '' }));
vi.mock('$app/navigation', () => ({ goto: vi.fn(async () => {}) }));
vi.mock('$app/state', () => ({
	page: {
		get url() {
			return new URL('http://x/account/mcp-servers' + state.search);
		}
	}
}));
vi.mock('$lib/api/personalMcp', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listMcpServers: vi.fn() };
});

beforeEach(() => {
	vi.clearAllMocks();
	state.search = '';
	vi.mocked(listMcpServers).mockResolvedValue([]);
});

describe('/account/mcp-servers (IMM-3634)', () => {
	it('shows the personal servers with the same list and Add button as the other tiers, and no Connections heading', async () => {
		render(Page);
		expect(screen.getByRole('heading', { level: 1, name: 'Account' })).toBeTruthy();
		expect(await screen.findByText('You have no personal MCP servers yet.')).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Add server...' })).toBeTruthy();
		expect(screen.queryByRole('heading', { name: 'Connections' })).toBeNull();
		expect(screen.queryByRole('form', { name: 'Add a personal MCP server' })).toBeNull();
	});

	it('shows where a personal sign-in ended and then drops it from the address', async () => {
		state.search = '?mcp_result=connected&mcp_server=my_wiki';
		render(Page);
		expect(await screen.findByText(/Connected my_wiki\./)).toBeTruthy();
		await waitFor(() => expect(goto).toHaveBeenCalledWith('/account/mcp-servers', { replaceState: true }));
	});
});

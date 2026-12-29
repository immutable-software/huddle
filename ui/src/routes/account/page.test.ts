import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent, within } from '@testing-library/svelte';
import { goto } from '$app/navigation';
import Page from './+page.svelte';
import { getMe, listOrganizations } from '$lib/api';

const state = vi.hoisted(() => ({ search: '' }));
vi.mock('$app/navigation', () => ({ goto: vi.fn(async () => {}) }));
vi.mock('$app/state', () => ({
	page: {
		get url() {
			return new URL('http://x/account' + state.search);
		}
	}
}));
vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, getMe: vi.fn(), listOrganizations: vi.fn() };
});

const ACME = '11111111-1111-4111-8111-111111111111';
const ZED = '22222222-2222-4222-8222-222222222222';

beforeEach(() => {
	vi.clearAllMocks();
	state.search = '';
	vi.mocked(getMe).mockResolvedValue({
		id: 'g-1234',
		name: 'Robin Banks',
		email: 'r@example.com',
		avatar: '',
		created_at: '2026-03-04T05:06:07Z',
		roles: [
			{ domain: `org:${ZED}`, role: 'Contributor' },
			{ domain: `org:${ACME}`, role: 'Organization Owner' },
			{ domain: `org:${ACME}`, role: 'Provider Manager' },
			{ domain: 'global', role: 'Admin' }
		],
		multiple_organizations: true
	} as never);
	vi.mocked(listOrganizations).mockResolvedValue([
		{ id: ACME, name: 'Acme', slug: 'acme' },
		{ id: ZED, name: 'Zed', slug: 'zed' }
	] as never);
});

describe('/account General (IMM-3634)', () => {
	it('summarises the account: name, email, Google sign-in, creation date and organizations with roles', async () => {
		render(Page);
		expect(screen.getByRole('heading', { level: 1, name: 'Account' })).toBeTruthy();
		expect(await screen.findByText('Robin Banks')).toBeTruthy();
		expect(screen.getByText('Signed in with Google (r@example.com)')).toBeTruthy();
		expect(screen.getByText(new Date('2026-03-04T05:06:07Z').toLocaleDateString(undefined, { dateStyle: 'medium' }))).toBeTruthy();
		const list = screen.getByRole('list', { name: 'Organizations' });
		expect(within(list).getAllByRole('listitem').map((li) => li.textContent?.replace(/\s+/g, ' ').trim())).toEqual([
			'Acme Organization Owner, Provider Manager',
			'Zed Contributor'
		]);
		expect(screen.getByText('Installation: Admin')).toBeTruthy();
		expect(screen.queryByRole('heading', { name: 'Connections' })).toBeNull();
	});

	it('leaves the creation date out when the server does not know it', async () => {
		vi.mocked(getMe).mockResolvedValue({ id: 'g-1', name: 'Rowan', email: '', avatar: '', roles: [], multiple_organizations: false } as never);
		render(Page);
		await screen.findByText('Rowan');
		expect(screen.queryByText('Created')).toBeNull();
		expect(screen.getByText('None yet.')).toBeTruthy();
	});

	it('names an organization by its id when the list could not be read', async () => {
		vi.mocked(listOrganizations).mockRejectedValue(new Error('x'));
		render(Page);
		expect(await screen.findByText(ACME)).toBeTruthy();
	});

	it('shows the signed-in id as a labelled code element in a Details row', async () => {
		render(Page);
		const code = await screen.findByText('g-1234');
		expect(code.tagName).toBe('CODE');
		expect(screen.getByLabelText('User id').textContent).toBe('g-1234');
		expect(within(screen.getByRole('region', { name: 'Details' })).getByText('g-1234')).toBeTruthy();
	});

	it('Copy writes the id to the clipboard', async () => {
		const writeText = vi.fn(async () => {});
		Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
		render(Page);
		await screen.findByText('g-1234');
		await fireEvent.click(screen.getByRole('button', { name: 'Copy user id' }));
		expect(writeText).toHaveBeenCalledWith('g-1234');
		expect((await screen.findByRole('status')).textContent).toBe('Copied');
	});

	it('a refused clipboard selects the id instead', async () => {
		Object.defineProperty(navigator, 'clipboard', { value: { writeText: vi.fn(async () => { throw new Error('no'); }) }, configurable: true });
		render(Page);
		await screen.findByText('g-1234');
		await fireEvent.click(screen.getByRole('button', { name: 'Copy user id' }));
		await waitFor(() => expect(window.getSelection()?.toString()).toBe('g-1234'));
		expect(screen.getByRole('status').textContent).toMatch(/Could not copy/);
	});

	it('says so when the account cannot be loaded', async () => {
		vi.mocked(getMe).mockRejectedValue(new Error('x'));
		render(Page);
		expect((await screen.findByRole('alert')).textContent).toContain('Could not load your account');
	});

	it('passes an old personal sign-in return (/account?mcp_result=...) on to MCP Servers', async () => {
		state.search = '?mcp_result=connected&mcp_server=my_wiki';
		render(Page);
		await waitFor(() => expect(goto).toHaveBeenCalledWith('/account/mcp-servers?mcp_result=connected&mcp_server=my_wiki', { replaceState: true }));
	});
});

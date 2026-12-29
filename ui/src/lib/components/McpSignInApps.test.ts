import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import McpSignInApps from './McpSignInApps.svelte';
import { ApiError } from '$lib/api';
import { createSharedClient, deleteSharedClient, listSharedClients, patchSharedClient, type SharedClient } from '$lib/api/mcpOAuthClients';

vi.mock('$lib/api/mcpOAuthClients', () => ({
	listSharedClients: vi.fn(),
	createSharedClient: vi.fn(),
	patchSharedClient: vi.fn(),
	deleteSharedClient: vi.fn()
}));

Element.prototype.scrollIntoView = vi.fn();

const listMock = vi.mocked(listSharedClients);
const createMock = vi.mocked(createSharedClient);
const patchMock = vi.mocked(patchSharedClient);
const deleteMock = vi.mocked(deleteSharedClient);

const SECRET = 'GOCSPX-super-secret-value';
const app = (over: Partial<SharedClient> = {}): SharedClient => ({
	id: '44444444-4444-4444-8444-444444444444',
	name: 'Gmail',
	server_url: 'https://gmailmcp.googleapis.com/mcp/v1self',
	issuer: 'https://accounts.google.com',
	client_id: 'client-123.apps.googleusercontent.com',
	client_secret_set: true,
	scope: '',
	created_by: 'a',
	updated_by: 'a',
	created_at: '2026-12-29T00:00:00Z',
	updated_at: '2026-12-29T00:00:00Z',
	...over
});

beforeEach(() => {
	vi.clearAllMocks();
	listMock.mockResolvedValue([app()]);
	createMock.mockResolvedValue(app());
	patchMock.mockResolvedValue({ client: app(), signed_out: 0 });
	deleteMock.mockResolvedValue(2);
});
afterEach(cleanup);

async function openEdit() {
	await fireEvent.click(await screen.findByRole('button', { name: 'Edit Gmail' }));
	return screen.findByRole('form', { name: 'Edit Gmail' });
}

describe('sign-in apps (IMM-3678)', () => {
	it('lists apps with a secret badge and never renders the secret or a field holding it', async () => {
		render(McpSignInApps);
		expect(await screen.findByText('secret set')).toBeTruthy();
		expect(screen.getByText('client-123.apps.googleusercontent.com')).toBeTruthy();
		const form = await openEdit();
		// The secret is behind Replace: no password field until asked for.
		expect(form.querySelector('input[type="password"]')).toBeNull();
		expect(document.body.innerHTML).not.toContain(SECRET);
		await fireEvent.click(within(form).getByRole('button', { name: 'Replace the client secret' }));
		expect(form.querySelector('input[type="password"]')).not.toBeNull();
	});

	it('adds an app: prefills Google’s issuer, shows the Testing note, sends the secret once and clears it', async () => {
		listMock.mockResolvedValueOnce([]);
		render(McpSignInApps);
		await fireEvent.click(await screen.findByRole('button', { name: 'Add sign-in app' }));
		await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Gmail' } });
		await fireEvent.input(screen.getByLabelText('Server address'), { target: { value: 'https://gmailmcp.googleapis.com/mcp/v1self' } });
		expect((screen.getByLabelText('Issuer') as HTMLInputElement).value).toBe('https://accounts.google.com');
		expect(screen.getByTestId('google-testing-note').textContent).toContain('Testing mode');
		await fireEvent.input(screen.getByLabelText('Client id'), { target: { value: 'cid' } });
		await fireEvent.input(screen.getByLabelText('Client secret'), { target: { value: SECRET } });
		await fireEvent.click(screen.getByRole('button', { name: /Add app/ }));
		await waitFor(() =>
			expect(createMock).toHaveBeenCalledWith(undefined, {
				name: 'Gmail',
				server_url: 'https://gmailmcp.googleapis.com/mcp/v1self',
				issuer: 'https://accounts.google.com',
				client_id: 'cid',
				client_secret: SECRET
			})
		);
		await waitFor(() => expect(document.body.innerHTML).not.toContain(SECRET));
		expect(await screen.findByText(/Gmail added/)).toBeTruthy();
	});

	it('a blank secret keeps the stored one: the patch carries no client_secret', async () => {
		render(McpSignInApps);
		const form = await openEdit();
		await fireEvent.input(within(form).getByLabelText('Name'), { target: { value: 'Gmail 2' } });
		await fireEvent.click(within(form).getByRole('button', { name: /Save/ }));
		await waitFor(() => expect(patchMock).toHaveBeenCalled());
		expect(patchMock.mock.calls[0][2]).not.toHaveProperty('client_secret');
		expect(patchMock.mock.calls[0][2]).toMatchObject({ name: 'Gmail 2' });
	});

	it('shows the rotation effects before saving: a secret keeps users, a client id signs them out after a confirm', async () => {
		patchMock.mockResolvedValue({ client: app({ client_id: 'new' }), signed_out: 4 });
		render(McpSignInApps);
		const form = await openEdit();
		expect(within(form).getByTestId('rotation-effects').textContent).toContain('No change that affects users');
		await fireEvent.click(within(form).getByRole('button', { name: 'Replace the client secret' }));
		await fireEvent.input(within(form).getByLabelText('Client secret'), { target: { value: SECRET } });
		expect(within(form).getByTestId('rotation-effects').textContent).toContain('keeps every user connected');
		await fireEvent.input(within(form).getByLabelText('Client id'), { target: { value: 'new' } });
		expect(within(form).getByTestId('rotation-effects').textContent).toContain('signs out every user');
		await fireEvent.click(within(form).getByRole('button', { name: /Save/ }));
		expect(patchMock).not.toHaveBeenCalled();
		const dialog = await screen.findByRole('alertdialog', { name: 'Sign every connected user out?' });
		await fireEvent.click(within(dialog).getByRole('button', { name: /Save and sign out/ }));
		await waitFor(() => expect(patchMock).toHaveBeenCalledWith(undefined, app().id, expect.objectContaining({ client_id: 'new', client_secret: SECRET })));
		expect(await screen.findByText(/4 users were signed out/)).toBeTruthy();
		expect(document.body.innerHTML).not.toContain(SECRET);
	});

	it('removing asks first and reports how many users were signed out', async () => {
		render(McpSignInApps);
		await fireEvent.click(await screen.findByRole('button', { name: 'Remove Gmail' }));
		const dialog = await screen.findByRole('alertdialog', { name: 'Remove Gmail?' });
		expect(deleteMock).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: /Remove/ }));
		await waitFor(() => expect(deleteMock).toHaveBeenCalledWith(undefined, app().id));
		expect(await screen.findByText(/2 users were signed out/)).toBeTruthy();
	});

	it('shows the server’s refusal in the form', async () => {
		listMock.mockResolvedValueOnce([]);
		createMock.mockRejectedValue(new ApiError(409, 'POST x', { status: 409, title: 'x', detail: 'another shared sign-in app already has this name or server url' } as never));
		render(McpSignInApps);
		await fireEvent.click(await screen.findByRole('button', { name: 'Add sign-in app' }));
		await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Gmail' } });
		await fireEvent.input(screen.getByLabelText('Server address'), { target: { value: 'https://x.example.com/mcp' } });
		await fireEvent.input(screen.getByLabelText('Client id'), { target: { value: 'cid' } });
		await fireEvent.click(screen.getByRole('button', { name: /Add app/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('already has this name');
	});
});

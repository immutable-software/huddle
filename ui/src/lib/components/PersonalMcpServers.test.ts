import { pickMenu, menuLabels, addHeader, fillHeaderDialog, openHeaderDialog, saveHeaderDialog } from '$lib/mcpFormTestUtils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import PersonalMcpServers from './PersonalMcpServers.svelte';
import { ApiError } from '$lib/api';
import {
	completeMcpOAuth,
	connectMcpServer,
	createMcpServer,
	deleteMcpServer,
	disconnectMcpServer,
	getMyMcpToolsStatus,
	listMcpServers,
	listCatalogue,
	patchMcpServer,
	setMcpClient,
	type McpServer
} from '$lib/api/personalMcp';

vi.mock('$lib/api/personalMcp', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return {
		...actual,
		listMcpServers: vi.fn(),
		getMyMcpToolsStatus: vi.fn(),
		listCatalogue: vi.fn(),
		createMcpServer: vi.fn(),
		patchMcpServer: vi.fn(),
		deleteMcpServer: vi.fn(),
		connectMcpServer: vi.fn(),
		completeMcpOAuth: vi.fn(),
		disconnectMcpServer: vi.fn(),
		setMcpClient: vi.fn()
	};
});

Element.prototype.scrollIntoView = vi.fn();

const listMock = vi.mocked(listMcpServers);
const statusMock = vi.mocked(getMyMcpToolsStatus);
const catalogueMock = vi.mocked(listCatalogue);
const createMock = vi.mocked(createMcpServer);
const patchMock = vi.mocked(patchMcpServer);
const deleteMock = vi.mocked(deleteMcpServer);
const connectMock = vi.mocked(connectMcpServer);
const completeMock = vi.mocked(completeMcpOAuth);
const disconnectMock = vi.mocked(disconnectMcpServer);
const clientMock = vi.mocked(setMcpClient);

const server = (over: Partial<McpServer> = {}): McpServer => ({
	id: '11111111-1111-4111-8111-111111111111',
	name: 'my_wiki',
	tier: 'personal',
	url: 'https://wiki.example.com/mcp',
	transport: 'http',
	auth_kind: 'oauth',
	oauth_callback: 'web',
	enabled: true,
	status: 'needs_auth',
	status_detail: 'Not connected: sign in to connect this server.',
	oauth_connected: false,
	client_secret_set: false,
	created_by: 'u1',
	updated_by: 'u1',
	created_at: '2026-11-25T00:00:00Z',
	updated_at: '2026-11-25T00:00:00Z',
	...over
});

const openAdd = () => fireEvent.click(screen.getByRole('button', { name: 'Add server...' }));

const problem = (status: number, detail: string, extra: object = {}) =>
	new ApiError(status, 'POST x', {
		status,
		title: 'x',
		detail,
		...extra
	} as never);

beforeEach(() => {
	vi.clearAllMocks();
	listMock.mockResolvedValue([server()]);
	catalogueMock.mockResolvedValue([]);
	createMock.mockResolvedValue(server({ name: 'my_notes' }));
	patchMock.mockResolvedValue(server({ enabled: false }));
	deleteMock.mockResolvedValue(undefined);
	completeMock.mockResolvedValue(server({ status: 'connected', oauth_connected: true }));
	connectMock.mockResolvedValue({
		authorize_url: 'https://auth.example.com/authorize?state=abc'
	});
	disconnectMock.mockResolvedValue(undefined);
	clientMock.mockResolvedValue(undefined);
});
afterEach(cleanup);

async function row(name: string): Promise<HTMLElement> {
	const list = await screen.findByRole('list', { name: 'Your MCP servers' });
	return within(list).getByText(name, { selector: 'code' }).closest('li') as HTMLElement;
}

describe('the personal list (IMM-2750)', () => {
	it('calls the personal list route and says when there are none', async () => {
		listMock.mockResolvedValue([]);
		render(PersonalMcpServers);
		expect(await screen.findByText('You have no personal MCP servers yet.')).toBeTruthy();
		expect(listMock).toHaveBeenCalledWith();
	});

	it('a disabled server says Disabled, not Unreachable (IMM-3633)', async () => {
		listMock.mockResolvedValue([server({ name: 'my_off', enabled: false, status: 'error', status_detail: 'The server could not be reached.' })]);
		render(PersonalMcpServers);
		const r = await row('my_off');
		expect(within(r).getByText('Disabled')).toBeTruthy();
		expect(within(r).queryByText('Unreachable')).toBeNull();
		expect(r.querySelector('.dot.disabled')).not.toBeNull();
	});

	it('an expired sign-in with no refresh token is never Connected: red dot, Sign in again, Reconnect in the menu (IMM-3643)', async () => {
		listMock.mockResolvedValue([server({ name: 'my_x', status: 'connected', oauth_connected: true, auth: 'expired', expires_at: '2026-12-29T10:00:00Z' })]);
		render(PersonalMcpServers);
		const r = await row('my_x');
		expect(within(r).getByText('Sign in again')).toBeTruthy();
		expect(within(r).queryByText('Connected')).toBeNull();
		expect(r.querySelector('.dot.expired')).not.toBeNull();
	});

	it('is one non-wrapping row per server: dot, name, host, status, switch and a ⋯ menu, with the right status for each case (IMM-3631)', async () => {
		listMock.mockResolvedValue([
			server({ name: 'my_a', status: 'connected', status_detail: '', oauth_connected: true }),
			server({ id: '2', name: 'my_b', status: 'error', status_detail: 'The server could not be reached.' }),
			server({ id: '3', name: 'my_c', status: 'needs_auth', oauth_connected: false }),
			server({ id: '4', name: 'my_d', auth_kind: 'none', status: 'connected' })
		]);
		render(PersonalMcpServers);
		const a = await row('my_a');
		expect(within(a).getByText('Connected')).toBeTruthy();
		expect(a.textContent).toContain('wiki.example.com');
		expect(a.textContent).not.toMatch(/paste-back|OAuth|No sign-in/);
		expect(a.querySelector('.dot.connected')).not.toBeNull();
		const b = await row('my_b');
		expect(within(b).getByText('Unreachable')).toBeTruthy();
		expect(b.querySelector('.dot')?.getAttribute('title')).toContain('The server could not be reached.');
		expect(b.querySelector('.chip.unreachable')).not.toBeNull();
		expect(within(await row('my_c')).getByText('Sign in needed')).toBeTruthy();
		// A reachable server with no sign-in has no badge at all, and no "Connected".
		const d = await row('my_d');
		expect(d.querySelector('.chip')).toBeNull();
		expect(d.querySelector('.dot.ok')).not.toBeNull();
		expect(within(d).queryByText('Connected')).toBeNull();
		// No wide button on the row: the switch and the ⋯ button only.
		expect(within(a).getAllByRole('button').map((x) => x.getAttribute('aria-label'))).toEqual(['Edit my_a', 'Actions for my_a']);
		expect(within(a).getByRole('switch', { name: 'Enabled my_a' })).toBeTruthy();
	});

	it('puts Connect, or Reconnect and Disconnect, in the ⋯ menu by whether the server is signed in', async () => {
		listMock.mockResolvedValue([server(), server({ id: '2', name: 'my_b', status: 'connected', oauth_connected: true })]);
		render(PersonalMcpServers);
		expect(await menuLabels(await row('my_wiki'))).toEqual(['Connect', 'Edit', 'Delete']);
		expect(await menuLabels(await row('my_b'))).toEqual(['Reconnect', 'Disconnect', 'Edit', 'Delete']);
	});

	it('a server with no sign-in has Edit and Delete in the menu, and the Enabled switch', async () => {
		listMock.mockResolvedValue([server({ auth_kind: 'none', status: 'connected' })]);
		render(PersonalMcpServers);
		const r = await row('my_wiki');
		expect(await menuLabels(r)).toEqual(['Edit', 'Delete']);
		expect(within(r).getByRole('switch', { name: /Enabled/ })).toBeTruthy();
	});

	it('shows the list error as text', async () => {
		listMock.mockRejectedValue(problem(500, 'boom'));
		render(PersonalMcpServers);
		expect(await screen.findByText('Could not load your MCP servers. Please try again.')).toBeTruthy();
	});

	it('gives every field and every button the compact control height', () => {
		const css = import.meta.glob('./PersonalMcpServers.svelte', {
			query: '?raw',
			import: 'default',
			eager: true
		});
		const text = Object.values(css)[0] as string;
		// Buttons and fields are one compact control high (IMM-3352).
		expect(text).not.toMatch(/min-height: 44px/);
		expect(text).toMatch(/\.mcp :global\(\.button\)\s*\{[^}]*min-height: var\(--control-h\)/);
	});
});

describe('connect, reconnect and disconnect', () => {
	it('asks first, says only the user acts, then sends the browser to the sign-in address', async () => {
		const navigate = vi.fn();
		render(PersonalMcpServers, { navigate });
		await pickMenu(await row('my_wiki'), /^Connect/);
		const dialog = await screen.findByRole('alertdialog', {
			name: 'Connect my_wiki?'
		});
		expect(dialog.textContent).toContain('Sessions you start act as you on wiki.example.com');
		expect(connectMock).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Connect' }));
		await waitFor(() => expect(navigate).toHaveBeenCalledWith('https://auth.example.com/authorize?state=abc'));
		expect(connectMock).toHaveBeenCalledWith(undefined, '11111111-1111-4111-8111-111111111111', { allow_write: false });
	});

	it('is short: one warning line, the two advanced options behind More options, one line each (IMM-3634)', async () => {
		render(PersonalMcpServers);
		await pickMenu(await row('my_wiki'), /^Connect/);
		const dialog = await screen.findByRole('alertdialog', { name: 'Connect my_wiki?' });
		expect(within(dialog).getByRole('note').textContent).toBe('Sessions you start act as you on wiki.example.com. Nobody else can use this connection.');
		const more = dialog.querySelector('details') as HTMLDetailsElement;
		expect(more.open).toBe(false);
		expect(more.querySelector('summary')?.textContent).toContain('More options');
		expect(more.contains(within(dialog).getByLabelText('Allow changes (write access)'))).toBe(true);
		expect(more.contains(within(dialog).getByLabelText('Sign in by pasting the address back'))).toBe(true);
		expect(dialog.textContent).not.toContain('cannot be reached');
	});

	it('never navigates to an address that is not plain https', async () => {
		connectMock.mockResolvedValue({ authorize_url: 'javascript:alert(1)' });
		const navigate = vi.fn();
		render(PersonalMcpServers, { navigate });
		await pickMenu(await row('my_wiki'), /^Connect/);
		await fireEvent.click(
			within(await screen.findByRole('alertdialog')).getByRole('button', {
				name: 'Connect'
			})
		);
		expect(await screen.findByRole('alert')).toBeTruthy();
		expect(navigate).not.toHaveBeenCalled();
	});

	it('shows the server’s own refusal text when a connect is refused', async () => {
		connectMock.mockRejectedValue(problem(502, 'invalid_scope: no such scope', { code: 'oauth_refused' }));
		render(PersonalMcpServers, { navigate: vi.fn() });
		await pickMenu(await row('my_wiki'), /^Connect/);
		await fireEvent.click(
			within(await screen.findByRole('alertdialog')).getByRole('button', {
				name: 'Connect'
			})
		);
		expect((await screen.findByRole('alert')).textContent).toContain('The MCP server said: invalid_scope: no such scope');
	});

	it('opens the manual client form on a needs_manual_client 409', async () => {
		connectMock.mockRejectedValue(problem(409, 'needs a client', { code: 'needs_manual_client' }));
		render(PersonalMcpServers, { navigate: vi.fn() });
		await pickMenu(await row('my_wiki'), /^Connect/);
		await fireEvent.click(
			within(await screen.findByRole('alertdialog')).getByRole('button', {
				name: 'Connect'
			})
		);
		const form = await screen.findByRole('form', {
			name: 'OAuth client for my_wiki'
		});
		await fireEvent.input(within(form).getByLabelText('Client id'), {
			target: { value: 'cid' }
		});
		await fireEvent.submit(form);
		await waitFor(() => expect(clientMock).toHaveBeenCalledWith(undefined, '11111111-1111-4111-8111-111111111111', { client_id: 'cid' }));
	});

	it('disconnects after a confirmation and reloads', async () => {
		listMock.mockResolvedValue([server({ status: 'connected', oauth_connected: true })]);
		render(PersonalMcpServers);
		await pickMenu(await row('my_wiki'), 'Disconnect');
		const dialog = await screen.findByRole('alertdialog', {
			name: 'Disconnect my_wiki?'
		});
		expect(disconnectMock).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Disconnect' }));
		await waitFor(() => expect(disconnectMock).toHaveBeenCalledWith(undefined, '11111111-1111-4111-8111-111111111111'));
		expect(await screen.findByText(/my_wiki disconnected/)).toBeTruthy();
		expect(listMock).toHaveBeenCalledTimes(2);
	});

	it('finishes a paste-back sign-in and says so', async () => {
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		render(PersonalMcpServers);
		await pickMenu(await row('my_wiki'), 'Paste address');
		const form = await screen.findByRole('form', {
			name: 'Finish signing in to my_wiki'
		});
		await fireEvent.input(within(form).getByLabelText(/Address of the page/), {
			target: { value: 'http://127.0.0.1:33418/callback?code=c&state=s' }
		});
		await fireEvent.submit(form);
		await waitFor(() =>
			expect(completeMock).toHaveBeenCalledWith(
				undefined,
				'11111111-1111-4111-8111-111111111111',
				'http://127.0.0.1:33418/callback?code=c&state=s'
			)
		);
		expect(await screen.findByText('my_wiki connected.')).toBeTruthy();
	});
});

describe('add, enable and remove', () => {
	const fill = async (name: string, url: string) => {
		await fireEvent.input(screen.getByLabelText('Server address'), {
			target: { value: url }
		});
		await fireEvent.input(screen.getByLabelText('Name'), {
			target: { value: name }
		});
	};

	it('adds a server by the personal route with a my_ name, and offers only OAuth or none', async () => {
		render(PersonalMcpServers);
		await screen.findByRole('list');
		await openAdd();
		expect(screen.queryAllByRole('radio')).toHaveLength(0);
		expect(screen.getByRole('switch', { name: 'OAuth' }).getAttribute('aria-checked')).toBe('false');
		await fill('my_notes', 'https://notes.example.com/mcp');
		await fireEvent.click(screen.getByRole('switch', { name: 'OAuth' }));
		await fireEvent.submit(screen.getByRole('form', { name: 'Add a personal MCP server' }));
		await waitFor(() =>
			expect(createMock).toHaveBeenCalledWith(undefined, {
				name: 'my_notes',
				url: 'https://notes.example.com/mcp',
				transport: 'http',
				auth_kind: 'oauth',
				oauth_callback: 'web',
				enabled: true
			})
		);
		expect(await screen.findByText('my_notes added. Connect it to sign in.')).toBeTruthy();
	});

	it('refuses a name without the my_ prefix before calling the API', async () => {
		render(PersonalMcpServers);
		await screen.findByRole('list');
		await openAdd();
		await fill('wiki', 'https://notes.example.com/mcp');
		await fireEvent.submit(screen.getByRole('form', { name: 'Add a personal MCP server' }));
		expect(createMock).not.toHaveBeenCalled();
		expect(screen.getByText('A personal server’s name starts with my_.')).toBeTruthy();
	});

	it('shows the API’s refusal text when an add fails', async () => {
		createMock.mockRejectedValue(problem(409, 'you already have 10 servers'));
		render(PersonalMcpServers);
		await screen.findByRole('list');
		await openAdd();
		await fill('my_notes', 'https://notes.example.com/mcp');
		await fireEvent.submit(screen.getByRole('form', { name: 'Add a personal MCP server' }));
		expect((await screen.findByRole('alert')).textContent).toContain('you already have 10 servers');
	});

	it('toggles enabled through the personal patch route', async () => {
		render(PersonalMcpServers);
		await fireEvent.click(within(await row('my_wiki')).getByRole('switch'));
		await waitFor(() => expect(patchMock).toHaveBeenCalledWith(undefined, '11111111-1111-4111-8111-111111111111', { enabled: false }));
	});

	it('deletes after a confirmation', async () => {
		render(PersonalMcpServers);
		await pickMenu(await row('my_wiki'), 'Delete');
		const dialog = await screen.findByRole('alertdialog', {
			name: 'Delete my_wiki?'
		});
		expect(deleteMock).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(deleteMock).toHaveBeenCalledWith(undefined, '11111111-1111-4111-8111-111111111111'));
	});

	it('shows a delete refusal and reloads on a 404', async () => {
		deleteMock.mockRejectedValue(problem(404, 'gone'));
		render(PersonalMcpServers);
		await pickMenu(await row('my_wiki'), 'Delete');
		await fireEvent.click(
			within(await screen.findByRole('alertdialog')).getByRole('button', {
				name: 'Delete'
			})
		);
		expect((await screen.findByRole('alert')).textContent).toContain('That server is already gone.');
		expect(listMock).toHaveBeenCalledTimes(2);
	});
});

describe('Escape on a confirm (IMM-2803)', () => {
	it('closes Connect, Disconnect and Delete without calling the server', async () => {
		listMock.mockResolvedValue([server({ status: 'connected', oauth_connected: true })]);
		render(PersonalMcpServers);
		for (const [button, title] of [
			[/^Reconnect/, 'Reconnect my_wiki?'],
			[/^Disconnect/, 'Disconnect my_wiki?'],
			[/^Delete/, 'Delete my_wiki?']
		] as const) {
			await pickMenu(await row('my_wiki'), button);
			await fireEvent.keyDown(await screen.findByRole('alertdialog', { name: title }), { key: 'Escape' });
			expect(screen.queryByRole('alertdialog')).toBeNull();
		}
		expect(connectMock).not.toHaveBeenCalled();
		expect(disconnectMock).not.toHaveBeenCalled();
		expect(deleteMock).not.toHaveBeenCalled();
	});
});

describe('the sign-in outcome', () => {
	it('shows a connected callback once and hands it back', async () => {
		const handled = vi.fn();
		render(PersonalMcpServers, {
			callback: { result: 'connected', server: 'my_wiki', error: '' },
			onCallbackHandled: handled
		});
		expect(await screen.findByText(/Connected my_wiki\./)).toBeTruthy();
		expect(handled).toHaveBeenCalledTimes(1);
	});

	it('shows an error callback with its fixed text', async () => {
		render(PersonalMcpServers, {
			callback: { result: 'error', server: 'my_wiki', error: 'denied' }
		});
		expect((await screen.findByRole('alert')).textContent).toContain('The sign-in was cancelled or refused at the server.');
	});
});

describe('custom headers (IMM-3623)', () => {
	const fill = async (name: string, url: string) => {
		await fireEvent.input(screen.getByLabelText('Server address'), { target: { value: url } });
		await fireEvent.input(screen.getByLabelText('Name'), { target: { value: name } });
	};

	it('adds a server with a secret and a plain header', async () => {
		render(PersonalMcpServers);
		await screen.findByRole('list');
		await openAdd();
		await fill('my_gateway', 'https://llm.example.com/mcp');
		expect(screen.getByRole('switch', { name: 'OAuth' }).getAttribute('aria-checked')).toBe('false');
		const dialog = await openHeaderDialog(document);
		await fillHeaderDialog(dialog, { name: 'x-litellm-api-key', secret: true, value: 'sk-123' });
		expect((within(dialog).getByLabelText('Value') as HTMLInputElement).type).toBe('password');
		await saveHeaderDialog(dialog);
		await addHeader(document, { name: 'X-Tenant', value: 'acme' });
		await fireEvent.submit(screen.getByRole('form', { name: 'Add a personal MCP server' }));
		await waitFor(() =>
			expect(createMock).toHaveBeenCalledWith(undefined, {
				name: 'my_gateway',
				url: 'https://llm.example.com/mcp',
				transport: 'http',
				auth_kind: 'none',
				oauth_callback: 'web',
				enabled: true,
				headers: [
					{ name: 'x-litellm-api-key', value: 'sk-123', secret: true },
					{ name: 'X-Tenant', value: 'acme' }
				]
			})
		);
	});

	it('refuses a protected header before calling the API', async () => {
		render(PersonalMcpServers);
		await screen.findByRole('list');
		await openAdd();
		await fill('my_gateway', 'https://llm.example.com/mcp');
		await fireEvent.click(screen.getByRole('switch', { name: 'OAuth' }));
		await addHeader(document, { name: 'Authorization', value: 'Bearer x' });
		await fireEvent.submit(screen.getByRole('form', { name: 'Add a personal MCP server' }));
		expect(await screen.findByText(/Authorization is the OAuth sign-in’s own/)).toBeTruthy();
		expect(createMock).not.toHaveBeenCalled();
	});

	it('edits headers: a stored secret shows blank and is kept, a plain one changes, one is removed', async () => {
		const s = server({
			auth_kind: 'none',
			status: 'connected',
			headers: [
				{ name: 'x-litellm-api-key', secret: true },
				{ name: 'X-Tenant', secret: false, value: 'acme' },
				{ name: 'X-Old', secret: false, value: 'gone' }
			]
		});
		listMock.mockResolvedValue([s]);
		patchMock.mockResolvedValue({ ...s, headers: [s.headers![0], { name: 'X-Tenant', secret: false, value: 'other' }] });
		render(PersonalMcpServers);
		const r = await row('my_wiki');
		await pickMenu(r, 'Edit');
		const form = await screen.findByRole('form', { name: 'Edit my_wiki' });
		const dialog = await openHeaderDialog(form, 'x-litellm-api-key');
		const secret = within(dialog).getByLabelText('Value') as HTMLInputElement;
		expect(secret.value).toBe('');
		expect(secret.type).toBe('password');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
		const plain = await openHeaderDialog(form, 'X-Tenant');
		await fillHeaderDialog(plain, { value: 'other' });
		await saveHeaderDialog(plain);
		await fireEvent.click(within(form).getByRole('button', { name: 'Remove header X-Old' }));
		await fireEvent.submit(form);
		await waitFor(() =>
			expect(patchMock).toHaveBeenCalledWith(undefined, s.id, {
				headers: [
					{ name: 'x-litellm-api-key', secret: true },
					{ name: 'X-Tenant', value: 'other' }
				]
			})
		);
		expect(await screen.findByText(/my_wiki saved/)).toBeTruthy();
	});

	it('asks for a value when a stored secret is turned plain', async () => {
		listMock.mockResolvedValue([server({ auth_kind: 'none', headers: [{ name: 'X-Key', secret: true }] })]);
		render(PersonalMcpServers);
		const r = await row('my_wiki');
		await pickMenu(r, 'Edit');
		const form = await screen.findByRole('form', { name: 'Edit my_wiki' });
		await fireEvent.click(within(form).getByRole('button', { name: 'Secret X-Key' }));
		await fireEvent.submit(form);
		expect(await within(form).findByText('Enter a value for X-Key.')).toBeTruthy();
		expect(patchMock).not.toHaveBeenCalled();
	});
});

describe('Edit server (IMM-3635)', () => {
	const open = async (over: Partial<McpServer> = {}) => {
		listMock.mockResolvedValue([server({ auth_kind: 'none', status: 'connected', ...over })]);
		render(PersonalMcpServers);
		const r = await row('my_wiki');
		await fireEvent.click(within(r).getByRole('button', { name: 'Edit my_wiki' }));
		return screen.findByRole('form', { name: 'Edit my_wiki' });
	};

	it('opens from a tap on the row with the name read-only and the stored values', async () => {
		const form = await open();
		expect((within(form).getByLabelText('Name') as HTMLInputElement).readOnly).toBe(true);
		expect((within(form).getByLabelText('Server address') as HTMLInputElement).value).toBe('https://wiki.example.com/mcp');
		expect((within(form).getByLabelText('Transport') as HTMLSelectElement).value).toBe('http');
	});

	it('opens from the ⋯ menu too', async () => {
		listMock.mockResolvedValue([server()]);
		render(PersonalMcpServers);
		await pickMenu(await row('my_wiki'), 'Edit');
		expect(await screen.findByRole('form', { name: 'Edit my_wiki' })).toBeTruthy();
	});

	it('sends only what changed, and closes with a notice', async () => {
		const form = await open();
		await fireEvent.change(within(form).getByLabelText('Transport'), { target: { value: 'sse' } });
		patchMock.mockResolvedValue(server({ transport: 'sse' }));
		await fireEvent.submit(form);
		await waitFor(() => expect(patchMock).toHaveBeenCalledWith(undefined, '11111111-1111-4111-8111-111111111111', { transport: 'sse' }));
		expect(await screen.findByText('my_wiki saved. Sessions started from now on use it.')).toBeTruthy();
		expect(screen.queryByRole('form', { name: 'Edit my_wiki' })).toBeNull();
	});

	it('says an address change signs a connected OAuth server out, and asks for secret values again', async () => {
		const form = await open({ auth_kind: 'oauth', oauth_connected: true, headers: [{ name: 'X-Key', secret: true }] });
		await fireEvent.input(within(form).getByLabelText('Server address'), { target: { value: 'https://other.example.com/mcp' } });
		expect(within(form).getByRole('note').textContent).toMatch(/signs the server out.*every secret header value entered again/);
		await fireEvent.submit(form);
		expect(await within(form).findByText('Enter the secret value for X-Key again: the address changed.')).toBeTruthy();
		expect(patchMock).not.toHaveBeenCalled();
	});

	it('sends the address with the headers when the address changes', async () => {
		const form = await open({ headers: [{ name: 'X-Tenant', secret: false, value: 'acme' }] });
		await fireEvent.input(within(form).getByLabelText('Server address'), { target: { value: ' https://other.example.com/mcp ' } });
		patchMock.mockResolvedValue(server({ url: 'https://other.example.com/mcp' }));
		await fireEvent.submit(form);
		await waitFor(() =>
			expect(patchMock).toHaveBeenCalledWith(undefined, '11111111-1111-4111-8111-111111111111', {
				url: 'https://other.example.com/mcp',
				headers: [{ name: 'X-Tenant', value: 'acme' }]
			})
		);
	});

	it('refuses a bad address before sending, and shows the server’s refusal', async () => {
		const form = await open();
		const url = within(form).getByLabelText('Server address');
		await fireEvent.input(url, { target: { value: 'ftp://x' } });
		await fireEvent.submit(form);
		expect(patchMock).not.toHaveBeenCalled();
		await fireEvent.input(url, { target: { value: 'https://other.example.com/mcp' } });
		patchMock.mockRejectedValueOnce(problem(422, 'that address is not allowed'));
		await fireEvent.submit(form);
		expect(await within(form).findByText(/not allowed/)).toBeTruthy();
		expect(screen.getByRole('form', { name: 'Edit my_wiki' })).toBeTruthy();
	});

	it('Cancel and an unchanged Save send nothing', async () => {
		const form = await open();
		await fireEvent.submit(form);
		await waitFor(() => expect(screen.queryByRole('form', { name: 'Edit my_wiki' })).toBeNull());
		expect(patchMock).not.toHaveBeenCalled();
	});
});

describe('status from loading tools (IMM-3684)', () => {
	const res = (over: object) => ({ ok: false, reason: 'unreachable', message: '', tool_count: 0, tools: [], ...over });
	const connected = { oauth_connected: true, status: 'connected' as const, auth: 'connected' as const };
	afterEach(() => cleanup());

	it('shows the tool count of a listing that worked', async () => {
		listMock.mockResolvedValue([server(connected)]);
		statusMock.mockResolvedValue(res({ ok: true, reason: 'ok', tool_count: 7 }));
		render(PersonalMcpServers);
		expect((await screen.findByTestId('mcp-tool-count')).textContent).toContain('7');
		expect(screen.getByText('Connected')).toBeTruthy();
	});
	it('is Unreachable, never Connected, when the listing failed', async () => {
		listMock.mockResolvedValue([server(connected)]);
		statusMock.mockResolvedValue(res({ message: 'The server could not be reached.' }));
		render(PersonalMcpServers);
		expect(await screen.findByText('Unreachable')).toBeTruthy();
		expect(screen.queryByText('Connected')).toBeNull();
	});
	it('says Sign in again when the server refused the stored sign-in', async () => {
		listMock.mockResolvedValue([server(connected)]);
		statusMock.mockResolvedValue(res({ reason: 'unauthorized', message: 'The server refused the stored sign-in (401). Connect it again.' }));
		render(PersonalMcpServers);
		expect(await screen.findByText('Sign in again')).toBeTruthy();
	});
	it('does not list a switched-off server', async () => {
		statusMock.mockClear();
		listMock.mockResolvedValue([server({ ...connected, enabled: false })]);
		render(PersonalMcpServers);
		await screen.findByText('Disabled');
		expect(statusMock).not.toHaveBeenCalled();
	});
});

describe('the catalogue (IMM-3678)', () => {
	const gmail = { id: '22222222-2222-4222-8222-222222222222', name: 'Gmail', url: 'https://gmailmcp.googleapis.com/mcp/v1self' };

	it('offers an entry first, creates my_gmail at its url and goes straight to Connect', async () => {
		listMock.mockResolvedValueOnce([]);
		catalogueMock.mockResolvedValue([gmail]);
		const made = server({ id: '33333333-3333-4333-8333-333333333333', name: 'my_gmail', url: gmail.url });
		createMock.mockResolvedValue(made);
		const navigate = vi.fn();
		render(PersonalMcpServers, { navigate });
		const group = await screen.findByRole('group', { name: 'Add from the catalogue' });
		listMock.mockResolvedValue([made]);
		await fireEvent.click(within(group).getByRole('button', { name: /Gmail/ }));
		await waitFor(() =>
			expect(createMock).toHaveBeenCalledWith(undefined, {
				name: 'my_gmail',
				url: gmail.url,
				transport: 'http',
				auth_kind: 'oauth',
				oauth_callback: 'web',
				enabled: true
			})
		);
		const dialog = await screen.findByRole('alertdialog', { name: 'Connect my_gmail?' });
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Connect' }));
		await waitFor(() => expect(connectMock).toHaveBeenCalledWith(undefined, made.id, { allow_write: false }));
		await waitFor(() => expect(navigate).toHaveBeenCalledWith('https://auth.example.com/authorize?state=abc'));
	});

	it('connects a server the user already has at the entry url instead of adding another', async () => {
		catalogueMock.mockResolvedValue([gmail]);
		listMock.mockResolvedValue([server({ name: 'my_gmail', url: gmail.url + '/' })]);
		render(PersonalMcpServers, { navigate: vi.fn() });
		await fireEvent.click(await screen.findByRole('button', { name: /Gmail/ }));
		expect(await screen.findByRole('alertdialog', { name: 'Connect my_gmail?' })).toBeTruthy();
		expect(createMock).not.toHaveBeenCalled();
	});

	it('says only listed test users can connect while a Google app is in Testing, and shows no client field', async () => {
		catalogueMock.mockResolvedValue([gmail]);
		render(PersonalMcpServers);
		const note = await screen.findByTestId('catalogue-google-note');
		expect(note.textContent).toContain('Testing mode');
		expect(note.textContent).toContain('100');
		expect(screen.queryByLabelText(/client/i)).toBeNull();
	});

	it('shows no catalogue when there are no entries or the list cannot load, and custom servers still add', async () => {
		catalogueMock.mockRejectedValue(new ApiError(500, 'GET x', undefined));
		render(PersonalMcpServers);
		await screen.findByRole('list', { name: 'Your MCP servers' });
		expect(screen.queryByRole('group', { name: 'Add from the catalogue' })).toBeNull();
		expect(screen.getByRole('button', { name: 'Add server...' })).toBeTruthy();
	});

	it('shows the changed-app notice on a signed-out server with a Connect button', async () => {
		listMock.mockResolvedValue([
			server({ name: 'my_gmail', status_detail: "The administrator changed or removed this server's sign-in app: connect again." })
		]);
		render(PersonalMcpServers);
		const r = await row('my_gmail');
		expect(within(r).getByText(/administrator changed or removed/)).toBeTruthy();
		await fireEvent.click(within(r).getByRole('button', { name: /Connect/ }));
		expect(await screen.findByRole('alertdialog', { name: 'Connect my_gmail?' })).toBeTruthy();
	});
});

import { openRowMenu, pickMenu, menuLabels, addHeader, fillHeaderDialog, openHeaderDialog, saveHeaderDialog } from '$lib/mcpFormTestUtils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { projectSectionHref } from '$lib/routing';
import ProjectMcpServers from './ProjectMcpServers.svelte';
import { ApiError, listInheritedSecrets, listProjectSecrets } from '$lib/api';
import {
	completeMcpOAuth,
	connectMcpServer,
	createMcpServer,
	deleteMcpServer,
	disconnectMcpServer,
	listMcpServers,
	patchMcpServer,
	setMcpClient,
	setMcpOverride,
	getMcpTools,
	type McpServer
} from '$lib/api/mcpServers';

vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listProjectSecrets: vi.fn(), listInheritedSecrets: vi.fn().mockResolvedValue([]) };
});
vi.mock('$lib/api/mcpServers', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return {
		...actual,
		listMcpServers: vi.fn(),
		createMcpServer: vi.fn(),
		patchMcpServer: vi.fn(),
		deleteMcpServer: vi.fn(),
		connectMcpServer: vi.fn(),
		completeMcpOAuth: vi.fn(),
		disconnectMcpServer: vi.fn(),
		setMcpClient: vi.fn(),
		setMcpOverride: vi.fn(),
		getMcpTools: vi.fn(async () => { throw new Error('not listed'); })
	};
});

vi.mock('$lib/api/huddleMail', () => ({
	getHuddleMail: vi.fn(() => new Promise(() => {})),
	setHuddleMail: vi.fn()
}));

Element.prototype.scrollIntoView = vi.fn();

const listMock = vi.mocked(listMcpServers);
const toolsMock = vi.mocked(getMcpTools);
const createMock = vi.mocked(createMcpServer);
const patchMock = vi.mocked(patchMcpServer);
const deleteMock = vi.mocked(deleteMcpServer);
const connectMock = vi.mocked(connectMcpServer);
const completeMock = vi.mocked(completeMcpOAuth);
const disconnectMock = vi.mocked(disconnectMcpServer);
const clientMock = vi.mocked(setMcpClient);
const secretsMock = vi.mocked(listProjectSecrets);
const orgSecretsMock = vi.mocked(listInheritedSecrets);
const PROJECT = '33333333-3333-4333-8333-333333333333';

const server = (over: Partial<McpServer> = {}): McpServer => ({
	id: '11111111-1111-4111-8111-111111111111',
	name: 'monarch',
	tier: 'project',
	url: 'https://api.monarch.com/mcp',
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
	created_at: '2026-11-23T00:00:00Z',
	updated_at: '2026-11-23T00:00:00Z',
	...over
});

const problem = (status: number, detail: string, extra: object = {}) =>
	new ApiError(status, 'POST x', { status, title: 'x', detail, ...extra } as never);

beforeEach(() => {
	vi.clearAllMocks();
	listMock.mockResolvedValue([server()]);
	createMock.mockResolvedValue(server({ name: 'notes' }));
	patchMock.mockResolvedValue(server({ enabled: false }));
	deleteMock.mockResolvedValue(undefined);
	completeMock.mockResolvedValue(server({ status: 'connected', oauth_connected: true, oauth_callback: 'loopback' }));
	connectMock.mockResolvedValue({ authorize_url: 'https://auth.monarch.com/authorize?state=abc' });
	disconnectMock.mockResolvedValue(undefined);
	clientMock.mockResolvedValue(undefined);
	secretsMock.mockResolvedValue([]);
});
afterEach(cleanup);

const mount = (props: Record<string, unknown> = {}) => render(ProjectMcpServers, { projectID: PROJECT, project: { slug: 'research', organization_slug: 'acme' }, canManage: true, ...props });

// Every button on a row but the Tools button, which only shows the project's choice of tools (IMM-2870).
// The row's own buttons (the ⋯ menu button is not one of its actions: menuLabels lists those).
const controls = (el: HTMLElement) => within(el).queryAllByRole('button').filter((b) => !/^(Actions for|Edit) /.test(b.getAttribute('aria-label') ?? '')).map((b) => b.textContent?.trim());

async function row(name: string): Promise<HTMLElement> {
	const list = await screen.findByRole('list', { name: 'MCP servers' });
	return within(list).getByText(name, { selector: 'code' }).closest('li') as HTMLElement;
}

describe('the list (IMM-2677)', () => {
	it('says when there are no servers', async () => {
		listMock.mockResolvedValue([]);
		mount();
		expect(await screen.findByText('No MCP servers yet.')).toBeTruthy();
	});

	it('an expired sign-in with no refresh token is never Connected: red dot, Sign in again, Reconnect in the menu (IMM-3643)', async () => {
		listMock.mockResolvedValue([server({ name: 'x', status: 'connected', oauth_connected: true, auth: 'expired', expires_at: '2026-12-29T10:00:00Z' })]);
		mount();
		const r = await row('x');
		expect(within(r).getByText('Sign in again')).toBeTruthy();
		expect(within(r).queryByText('Connected')).toBeNull();
		expect(r.querySelector('.dot.expired')).not.toBeNull();
	});

	it('is one non-wrapping row per server with the status that is true for each case (IMM-3631)', async () => {
		listMock.mockResolvedValue([
			server({ name: 'a', status: 'connected', status_detail: '', oauth_connected: true }),
			server({ id: '2', name: 'b', status: 'needs_auth' }),
			server({ id: '3', name: 'c', status: 'error', status_detail: 'The server could not be reached.', auth_kind: 'none', url: 'https://c.example:8443/mcp' }),
			server({ id: '4', name: 'd', status: 'connected', auth_kind: 'none', url: 'https://d.example/mcp' })
		]);
		mount();
		const a = await row('a');
		expect(within(a).getByText('Connected')).toBeTruthy();
		expect(a.textContent).toContain('api.monarch.com');
		// The sign-in kind is not row text.
		expect(a.textContent).not.toMatch(/OAuth|paste-back|No sign-in|client secret/);
		const b = await row('b');
		expect(within(b).getByText('Sign in needed')).toBeTruthy();
		expect(b.querySelector('.dot.signin')).not.toBeNull();
		const c = await row('c');
		expect(within(c).getByText('Unreachable')).toBeTruthy();
		expect(c.textContent).toContain('c.example:8443');
		expect(c.querySelector('.dot.unreachable')?.getAttribute('title')).toContain('The server could not be reached.');
		// A reachable server that needs no sign-in has no badge, and never says Connected.
		const d = await row('d');
		expect(d.querySelector('.chip')).toBeNull();
		expect(within(d).queryByText('Connected')).toBeNull();
		// Nothing on the row wraps: every text is truncated by the stylesheet, not broken per letter.
		for (const li of [a, b, c, d]) {
			expect(li.querySelector('.name')).not.toBeNull();
			expect(li.querySelector('.host')).not.toBeNull();
			expect(controls(li)).toEqual([]);
		}
	});

	it('a working no-sign-in server has a green dot and no badge (IMM-3633)', async () => {
		listMock.mockResolvedValue([server({ name: 'plain', status: 'connected', auth_kind: 'none' })]);
		toolsMock.mockResolvedValue({ tools: [{ name: 't' }] } as never);
		mount();
		const r = await row('plain');
		expect(r.querySelector('.dot.ok')).not.toBeNull();
		expect(r.querySelector('.chip')).toBeNull();
	});

	it('a disabled server says Disabled with a grey dot, is never probed, and never says Unreachable (IMM-3633)', async () => {
		listMock.mockResolvedValue([server({ name: 'off', enabled: false, status: 'error', status_detail: 'The server could not be reached.' })]);
		mount();
		const r = await row('off');
		expect(within(r).getByText('Disabled')).toBeTruthy();
		expect(within(r).queryByText('Unreachable')).toBeNull();
		expect(r.querySelector('.dot.disabled')).not.toBeNull();
		expect(toolsMock).not.toHaveBeenCalled();
	});

	it('a disabled server has its switch off, and its row says nothing else', async () => {
		listMock.mockResolvedValue([server({ enabled: false, client_secret_set: true })]);
		mount();
		const r = await row('monarch');
		expect(within(r).getByRole('switch', { name: /Enabled/ }).getAttribute('aria-checked')).toBe('false');
		expect(r.textContent).not.toContain('client secret');
	});

	it('shows a load failure, and a 403 with its own words', async () => {
		listMock.mockRejectedValueOnce(new ApiError(500, 'GET x'));
		mount();
		expect((await screen.findByRole('alert')).textContent).toContain('Could not load the MCP servers');
		cleanup();
		listMock.mockRejectedValueOnce(new ApiError(403, 'GET x'));
		mount();
		expect((await screen.findByRole('alert')).textContent).toContain('do not have permission to see');
	});
});

describe('read only, for a Contributor', () => {
	it('lists the servers and offers nothing to change', async () => {
		listMock.mockResolvedValue([server({ oauth_connected: true, status: 'connected' })]);
		mount({ canManage: false });
		const r = await row('monarch');
		expect(controls(r)).toEqual([]);
		expect(await menuLabels(r)).toEqual(['Tools']);
		expect(within(r).queryByRole('switch')).toBeNull();
		expect(screen.queryByRole('form', { name: 'Add an MCP server' })).toBeNull();
		expect(screen.queryByRole('button', { name: /Add server/ })).toBeNull();
	});
});

describe('inherited servers (IMM-2742)', () => {
	it('shows a tier badge and no sign-in, edit or delete controls, even to a manager: the project routes cannot change it', async () => {
		listMock.mockResolvedValue([
			server({ name: 'wiki', tier: 'organization', oauth_connected: true, status: 'connected' }),
			server({ id: '22222222-2222-4222-8222-222222222222', name: 'docs', tier: 'install' }),
			server({ id: '33333333-3333-4333-8333-333333333334', name: 'own' })
		]);
		mount();
		const org = await row('wiki');
		expect(within(org).getByText('Org')).toBeTruthy();
		expect(controls(org)).toEqual([]);
		// The one switch is the project's own choice (IMM-2745), not the server's enabled flag; the menu has Tools and the link.
		expect(within(org).getAllByRole('switch')).toHaveLength(1);
		expect(within(org).getByRole('switch', { name: /Use in this project/ })).toBeTruthy();
		expect(await menuLabels(org)).toEqual(['Tools', 'Manage in Settings']);
		const inst = await row('docs');
		expect(within(inst).getByText('Install')).toBeTruthy();
		expect(controls(inst)).toEqual([]);
		expect(await menuLabels(inst)).toEqual(['Tools', 'Manage in Settings']);
		await openRowMenu(inst);
		expect(within(inst).getByRole('menuitem', { name: /Manage in Settings/ }).getAttribute('href')).toBe('/settings/mcp-servers');
		// The project's own server keeps its controls and has no badge.
		const own = await row('own');
		expect(within(own).queryByText('Organization')).toBeNull();
		expect(await menuLabels(own)).toEqual(['Connect', 'Edit', 'Tools', 'Delete']);
		expect(within(own).getByRole('switch', { name: /Enabled/ })).toBeTruthy();
	});
});

describe('the add form', () => {
	const form = () => screen.getByRole('form', { name: 'Add an MCP server' });
	const openForm = () => fireEvent.click(screen.getByRole('button', { name: 'Add server...' }));

	it('defaults to OAuth off and HTTP (IMM-3634)', async () => {
		mount();
		await row('monarch');
		await openForm();
		expect(within(form()).getByRole('switch', { name: 'OAuth' }).getAttribute('aria-checked')).toBe('false');
		expect((within(form()).getByLabelText('Transport') as HTMLSelectElement).value).toBe('http');
	});

	it('shows the name rule broken as it is typed, tied to the field', async () => {
		mount();
		await row('monarch');
		await openForm();
		const name = within(form()).getByLabelText('Name') as HTMLInputElement;
		expect(name.getAttribute('aria-invalid')).toBeNull();
		await fireEvent.input(name, { target: { value: 'Bad__name' } });
		const preview = screen.getByTestId('mcp-name-preview');
		expect(preview.textContent).toBe('mcp__Bad__name__tool');
		expect(preview.classList.contains('invalid')).toBe(true);
		// The rule's message shows when the person leaves the field.
		expect(screen.queryByText(/starts with a lower-case letter/)).toBeNull();
		await fireEvent.blur(name);
		const reason = screen.getByText(/starts with a lower-case letter/);
		expect(name.getAttribute('aria-invalid')).toBe('true');
		expect(name.getAttribute('aria-describedby')).toContain(reason.id);
		await fireEvent.input(name, { target: { value: 'a__b' } });
		expect(screen.getByText(/no double underscore/)).toBeTruthy();
		await fireEvent.input(name, { target: { value: 'huddle' } });
		expect(screen.getByText(/reserved/)).toBeTruthy();
		await fireEvent.input(name, { target: { value: 'a'.repeat(21) } });
		expect(screen.getByText(/at most 20/)).toBeTruthy();
		await fireEvent.input(name, { target: { value: 'ok_name' } });
		expect(screen.queryByText(/reserved|double underscore|at most 20/)).toBeNull();
		expect(name.getAttribute('aria-invalid')).toBeNull();
		expect(preview.textContent).toBe('mcp__ok_name__tool');
		expect(preview.classList.contains('invalid')).toBe(false);
		await fireEvent.input(name, { target: { value: '' } });
		expect(preview.textContent).toBe('mcp__<name>__tool');
		expect(preview.classList.contains('invalid')).toBe(false);
	});

	it('shows the address rule, tied to the field', async () => {
		mount();
		await row('monarch');
		await openForm();
		const url = within(form()).getByLabelText('Server address') as HTMLInputElement;
		expect(url.getAttribute('aria-invalid')).toBeNull();
		await fireEvent.input(url, { target: { value: 'http://x.example/mcp' } });
		expect(url.getAttribute('aria-invalid')).toBeNull();
		await fireEvent.input(url, { target: { value: 'ftp://x.example/mcp' } });
		expect(screen.getByText('The address must start with http:// or https://.')).toBeTruthy();
		expect(url.getAttribute('aria-invalid')).toBe('true');
		expect(url.getAttribute('aria-describedby')).toContain('mcp-url-error');
		await fireEvent.input(url, { target: { value: 'https://x.example/mcp?k=1' } });
		expect(document.getElementById('mcp-url-error')?.textContent).toMatch(/query string/);
		await fireEvent.input(url, { target: { value: 'https://u:p@x.example/mcp' } });
		expect(document.getElementById('mcp-url-error')?.textContent).toMatch(/user name or password/);
	});

	it('does not send an invalid form, and says what is missing', async () => {
		mount();
		await row('monarch');
		await openForm();
		await fireEvent.submit(form());
		expect(createMock).not.toHaveBeenCalled();
		expect(screen.getByText('Enter a name.')).toBeTruthy();
		expect(screen.getByText('Enter the server’s address.')).toBeTruthy();
	});

	it('does not send while any one field is wrong', async () => {
		secretsMock.mockResolvedValue([]);
		mount();
		await row('monarch');
		await openForm();
		const set = async (label: string, value: string) => fireEvent.input(within(form()).getByLabelText(label), { target: { value } });
		await addHeader(form(), { name: 'X-Key', secret: true, value: 'OK_SECRET' });
		await set('Server address', 'https://ok.example/mcp');
		await set('Name', 'okname');
		// Each in turn is the only wrong one.
		for (const [label, bad, good] of [
			['Name', 'Bad', 'okname'],
			['Server address', 'ftp://x', 'https://ok.example/mcp']
		]) {
			await set(label, bad);
			await fireEvent.submit(form());
			expect(createMock, label).not.toHaveBeenCalled();
			await set(label, good);
		}
		// A bad secret name is the only wrong thing.
		const dialog = await openHeaderDialog(form(), 'X-Key');
		await fillHeaderDialog(dialog, { value: 'lower' });
		await saveHeaderDialog(dialog);
		await fireEvent.submit(form());
		expect(createMock, 'secret name').not.toHaveBeenCalled();
		const again = await openHeaderDialog(form(), 'X-Key');
		await fillHeaderDialog(again, { value: 'OK_SECRET' });
		await saveHeaderDialog(again);
		await fireEvent.submit(form());
		await waitFor(() => expect(createMock).toHaveBeenCalledTimes(1));
	});

	it('reads the secret names only once the form is open', async () => {
		mount();
		await row('monarch');
		expect(secretsMock).not.toHaveBeenCalled();
		await openForm();
		await waitFor(() => expect(secretsMock).toHaveBeenCalledTimes(1));
		expect(orgSecretsMock).toHaveBeenCalledTimes(1);
	});

	it('adds an OAuth server, clears the form and points at Connect', async () => {
		mount();
		await row('monarch');
		await openForm();
		await fireEvent.input(within(form()).getByLabelText('Server address'), { target: { value: ' https://notes.example/mcp ' } });
		await fireEvent.input(within(form()).getByLabelText('Name'), { target: { value: 'notes' } });
		await fireEvent.click(within(form()).getByRole('switch', { name: 'OAuth' }));
		await fireEvent.submit(form());
		await waitFor(() =>
			expect(createMock).toHaveBeenCalledWith(undefined, PROJECT, {
				name: 'notes',
				url: 'https://notes.example/mcp',
				transport: 'http',
				auth_kind: 'oauth',
				oauth_callback: 'web',
				enabled: true
			})
		);
		expect(await screen.findByText('notes added. Connect it to sign in.')).toBeTruthy();
		await waitFor(() => expect(screen.queryByRole('form', { name: 'Add an MCP server' })).toBeNull());
		await openForm();
		expect((within(form()).getByLabelText('Name') as HTMLInputElement).value).toBe('');
	});

	it('sends the address and name trimmed', async () => {
		mount();
		await row('monarch');
		await openForm();
		await fireEvent.input(within(form()).getByLabelText('Server address'), { target: { value: '   https://pad.example/mcp  ' } });
		await fireEvent.input(within(form()).getByLabelText('Name'), { target: { value: 'padded' } });
		await fireEvent.submit(form());
		await waitFor(() => expect(createMock).toHaveBeenCalled());
		expect(createMock.mock.calls[0][2].url).toBe('https://pad.example/mcp');
	});

	it('shows the server’s 422 reason inline, keeps what was typed, and ties it to the form', async () => {
		createMock.mockRejectedValue(problem(422, 'url host resolves to a private address'));
		mount();
		await row('monarch');
		await openForm();
		await fireEvent.input(within(form()).getByLabelText('Server address'), { target: { value: 'https://internal.example/mcp' } });
		await fireEvent.input(within(form()).getByLabelText('Name'), { target: { value: 'internal' } });
		await fireEvent.submit(form());
		const err = await screen.findByText('url host resolves to a private address');
		expect(err.getAttribute('role')).toBe('alert');
		expect(form().getAttribute('aria-describedby')).toBe(err.id);
		expect((within(form()).getByLabelText('Name') as HTMLInputElement).value).toBe('internal');
	});

	it('a secret header names a project or organization secret, offered by name, never a value (IMM-3624)', async () => {
		secretsMock.mockResolvedValue([{ name: 'MONARCH_KEY' } as never]);
		orgSecretsMock.mockResolvedValue([{ name: 'ORG_KEY' } as never]);
		mount({ canLinkSecrets: true });
		await row('monarch');
		await openForm();
		expect(within(form()).queryByRole('radio', { name: /header/ })).toBeNull();
		const dialog = await openHeaderDialog(form(), 'add');
		await fillHeaderDialog(dialog, { secret: true });
		await waitFor(() =>
			expect([...document.querySelectorAll('#mcp-add-headers-secrets option')].map((o) => o.getAttribute('value'))).toEqual(['MONARCH_KEY', 'ORG_KEY'])
		);
		expect((within(dialog).getByLabelText('Secret name') as HTMLInputElement).type).toBe('text');
		await fillHeaderDialog(dialog, { name: 'X-Api-Key' });
		await saveHeaderDialog(dialog);
		expect(within(form()).getByRole('link', { name: 'Open the Secrets page' }).getAttribute('href')).toBe(projectSectionHref({ slug: 'research', organization_slug: 'acme' }, 'secrets'));
		await fireEvent.input(within(form()).getByLabelText('Server address'), { target: { value: 'https://k.example/mcp' } });
		await fireEvent.input(within(form()).getByLabelText('Name'), { target: { value: 'keyed' } });
		await fireEvent.submit(form());
		expect(createMock).not.toHaveBeenCalled();
		expect(screen.getByText('Name the secret whose value X-Api-Key sends.')).toBeTruthy();
		const named = await openHeaderDialog(form(), 'X-Api-Key');
		await fillHeaderDialog(named, { value: 'ORG_KEY' });
		await saveHeaderDialog(named);
		await fireEvent.submit(form());
		await waitFor(() => expect(createMock).toHaveBeenCalled());
		expect(createMock.mock.calls[0][2]).toMatchObject({ auth_kind: 'none', headers: [{ name: 'X-Api-Key', secret: true, secret_name: 'ORG_KEY' }] });
	});

	it('does not link the Secrets page to a caller who cannot open it, and still works when secrets cannot be listed', async () => {
		secretsMock.mockRejectedValue(new ApiError(403, 'GET x'));
		orgSecretsMock.mockRejectedValue(new ApiError(403, 'GET x'));
		mount({ canLinkSecrets: false });
		await row('monarch');
		await openForm();
		const dialog = await openHeaderDialog(form(), 'add');
		await fillHeaderDialog(dialog, { name: 'X-Key', secret: true });
		expect(within(dialog).getByLabelText('Secret name')).toBeTruthy();
		await saveHeaderDialog(dialog);
		expect(within(form()).queryByRole('link')).toBeNull();
	});

	it('edits a project server’s headers: a secret reference round-trips by name, and a header is removed', async () => {
		listMock.mockResolvedValue([
			server({ auth_kind: 'none', status: 'connected', headers: [{ name: 'X-Api-Key', secret: true, secret_name: 'MONARCH_KEY' }, { name: 'X-Tenant', secret: false, value: 'acme' }] })
		]);
		patchMock.mockResolvedValue(server({ auth_kind: 'none', status: 'connected', headers: [{ name: 'X-Api-Key', secret: true, secret_name: 'MONARCH_KEY' }] }));
		mount();
		const r = await row('monarch');
		await pickMenu(r, 'Edit');
		const edit = await screen.findByRole('form', { name: 'Edit monarch' });
		const dialog = await openHeaderDialog(edit, 'X-Api-Key');
		expect((within(dialog).getByLabelText('Secret name') as HTMLInputElement).value).toBe('MONARCH_KEY');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		await fireEvent.click(within(edit).getByRole('button', { name: 'Remove header X-Tenant' }));
		await fireEvent.submit(edit);
		await waitFor(() =>
			expect(patchMock).toHaveBeenCalledWith(undefined, PROJECT, '11111111-1111-4111-8111-111111111111', {
				headers: [{ name: 'X-Api-Key', secret: true, secret_name: 'MONARCH_KEY' }]
			})
		);
		await waitFor(() => expect(screen.queryByRole('form', { name: 'Edit monarch' })).toBeNull());
	});
});

describe('Connect and Reconnect', () => {
	it('warns that every member acts as the caller, before anything is sent', async () => {
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		const dialog = screen.getByRole('alertdialog', { name: 'Connect monarch?' });
		expect(within(dialog).getByRole('note').textContent).toBe('Everyone using this server acts as the account you connect. Use a service account.');
		expect(connectMock).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		expect(screen.queryByRole('alertdialog')).toBeNull();
		expect(connectMock).not.toHaveBeenCalled();
	});

	it('keeps the advanced options behind More options, closed (IMM-3634)', async () => {
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		const dialog = screen.getByRole('alertdialog', { name: 'Connect monarch?' });
		const more = dialog.querySelector('details') as HTMLDetailsElement;
		expect(more.open).toBe(false);
		expect(more.querySelector('summary')?.textContent).toContain('More options');
		expect(more.contains(within(dialog).getByLabelText('Allow changes (write access)'))).toBe(true);
		expect(more.contains(within(dialog).getByLabelText(/pasting the address back/))).toBe(true);
	});

	it('offers write access, off by default, and sends the choice', async () => {
		mount({ navigate: vi.fn() });
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		const box = screen.getByLabelText('Allow changes (write access)') as HTMLInputElement;
		expect(box.checked).toBe(false);
		await fireEvent.click(box);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		await waitFor(() => expect(connectMock).toHaveBeenCalledWith(undefined, PROJECT, server().id, { allow_write: true }));
	});

	it('turns write access off again each time the dialog opens', async () => {
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(screen.getByLabelText('Allow changes (write access)'));
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));
		await pickMenu(r, /^Connect/);
		expect((screen.getByLabelText('Allow changes (write access)') as HTMLInputElement).checked).toBe(false);
	});

	it('connects, then navigates to the authorize url', async () => {
		const navigate = vi.fn();
		mount({ navigate });
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		await waitFor(() => expect(navigate).toHaveBeenCalledWith('https://auth.monarch.com/authorize?state=abc'));
		expect(connectMock).toHaveBeenCalledWith(undefined, PROJECT, server().id, { allow_write: false });
	});

	it('says Reconnect for a server that holds a sign-in', async () => {
		listMock.mockResolvedValue([server({ oauth_connected: true, status: 'needs_auth', status_detail: 'The sign-in expired and could not be renewed: reconnect.' })]);
		mount();
		const r = await row('monarch');
		expect(await menuLabels(r)).toContain('Reconnect');
		await pickMenu(r, /^Reconnect/);
		expect(screen.getByRole('alertdialog', { name: 'Reconnect monarch?' })).toBeTruthy();
	});

	it('refuses to navigate to an address that is not https', async () => {
		connectMock.mockResolvedValue({ authorize_url: 'javascript:alert(1)' });
		const navigate = vi.fn();
		mount({ navigate });
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		expect((await screen.findByRole('alert')).textContent).toContain('not a plain https');
		expect(navigate).not.toHaveBeenCalled();
	});

	it.each(['http://auth.monarch.com/a', 'https://user:pw@auth.monarch.com/a', 'https://user@auth.monarch.com/a', 'https://:pw@auth.monarch.com/a', 'not a url', 'data:text/html,x'])(
		'refuses the authorize address %s',
		async (bad) => {
			connectMock.mockResolvedValue({ authorize_url: bad });
			const navigate = vi.fn();
			mount({ navigate });
			const r = await row('monarch');
			await pickMenu(r, /^Connect/);
			await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
			expect((await screen.findByRole('alert')).textContent).toContain('not a plain https');
			expect(navigate).not.toHaveBeenCalled();
		}
	);

	it('shows a refusal from connect', async () => {
		connectMock.mockRejectedValue(problem(502, 'upstream said: secret-token-abc'));
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		const alert = (await screen.findByRole('alert')).textContent;
		expect(alert).toContain('could not be set up');
		expect(alert).not.toContain('secret-token-abc');
		expect(screen.queryByRole('form', { name: /OAuth client/ })).toBeNull();
	});

	it('shows the MCP server\'s own error as text, with no retry hint for a redirect refusal', async () => {
		const said = 'Redirect URI is not supported. <img src=x onerror=alert(1)> Request it at https://app.monarch.com/settings/integrations.';
		connectMock.mockRejectedValue(problem(502, said, { code: 'oauth_refused', oauth_error: 'invalid_redirect_uri' }));
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toBe(`The MCP server said: ${said}`);
		expect(alert.textContent).not.toMatch(/try again/i);
		expect(alert.querySelector('img, a')).toBeNull();
	});

	it('suggests trying again when the refusal may pass', async () => {
		connectMock.mockRejectedValue(problem(502, 'Registration is closed for now.', { code: 'oauth_refused', oauth_error: 'temporarily_unavailable' }));
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		expect((await screen.findByRole('alert')).textContent).toBe('The MCP server said: Registration is closed for now. Try again later.');
	});

	it('offers no Connect for a header or no-auth server', async () => {
		listMock.mockResolvedValue([server({ auth_kind: 'header', status: 'connected' }), server({ id: '2', name: 'open', auth_kind: 'none', status: 'connected' })]);
		mount();
		for (const n of ['monarch', 'open']) {
			const r = await row(n);
			expect(within(r).queryByRole('button', { name: /Connect|Reconnect/ })).toBeNull();
		}
	});
});

describe('the OAuth callback flags', () => {
	it('shows a success, once, and tells the page to clean the URL', async () => {
		const handled = vi.fn();
		mount({ callback: { result: 'connected', server: 'monarch', error: '' }, onCallbackHandled: handled });
		const note = await screen.findByText(/Connected monarch\./);
		expect(note.closest('[role]')?.getAttribute('role')).toBe('status');
		expect(handled).toHaveBeenCalledTimes(1);
	});

	it('shows an error as an alert with the fixed reason', async () => {
		const handled = vi.fn();
		mount({ callback: { result: 'error', server: 'monarch', error: 'denied' }, onCallbackHandled: handled });
		const note = await screen.findByText(/Could not connect monarch: The sign-in was cancelled/);
		expect(note.closest('[role]')?.getAttribute('role')).toBe('alert');
		expect(handled).toHaveBeenCalledTimes(1);
	});

	it('shows nothing without a flag', async () => {
		mount({ callback: null });
		await row('monarch');
		expect(screen.queryByText(/Could not connect|Connected monarch/)).toBeNull();
	});
});

describe('connect failures show fixed text by status', () => {
	it.each([
		[422, /does not use OAuth/],
		[503, /not set up on this Huddle/],
		[409, /cannot be connected right now/],
		[500, /Could not start the sign-in/]
	])('%i', async (status, text) => {
		connectMock.mockRejectedValue(problem(status, 'upstream: leaked-text'));
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		const t = (await screen.findByRole('alert')).textContent ?? '';
		expect(t).toMatch(text);
		expect(t).not.toContain('leaked-text');
	});

	it('a 409 without the manual-client code does not open the client form', async () => {
		connectMock.mockRejectedValue(problem(409, 'x'));
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		await screen.findByRole('alert');
		expect(screen.queryByRole('form', { name: /OAuth client/ })).toBeNull();
	});
});

describe('the manual client form', () => {
	async function needClient() {
		connectMock.mockRejectedValueOnce(problem(409, 'no dynamic registration', { code: 'needs_manual_client' }));
		const r = await row('monarch');
		await pickMenu(r, /^Connect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Connect' }));
		return await screen.findByRole('form', { name: 'OAuth client for monarch' });
	}

	it('opens when connect says the server needs a client, with a write-only secret', async () => {
		mount();
		const f = await needClient();
		const secret = within(f).getByLabelText('Client secret') as HTMLInputElement;
		expect(secret.type).toBe('password');
		expect(within(f).getByLabelText('Client id')).toBeTruthy();
		expect(screen.queryByRole('alert')).toBeNull();
	});

	it('says that a new client drops the old sign-in', async () => {
		mount();
		const f = await needClient();
		expect(f.textContent).toMatch(/old sign-in\s+is dropped/);
	});

	it('needs a client id, tied to the field', async () => {
		mount();
		const f = await needClient();
		await fireEvent.submit(f);
		expect(clientMock).not.toHaveBeenCalled();
		const id = within(f).getByLabelText('Client id');
		expect(id.getAttribute('aria-invalid')).toBe('true');
		expect(id.getAttribute('aria-describedby')).toBe('mcp-client-id-error');
	});

	it('saves the client, clears the secret, then asks again with the warning before connecting', async () => {
		const navigate = vi.fn();
		mount({ navigate });
		const f = await needClient();
		await fireEvent.input(within(f).getByLabelText('Client id'), { target: { value: 'cid-1' } });
		await fireEvent.input(within(f).getByLabelText('Client secret'), { target: { value: 'shh' } });
		await fireEvent.submit(f);
		await waitFor(() => expect(clientMock).toHaveBeenCalledWith(undefined, PROJECT, server().id, { client_id: 'cid-1', client_secret: 'shh' }));
		const dialog = await screen.findByRole('alertdialog', { name: 'Connect monarch?' });
		expect(within(dialog).getByRole('note').textContent).toBe('Everyone using this server acts as the account you connect. Use a service account.');
		expect(connectMock).toHaveBeenCalledTimes(1);
		expect(navigate).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Connect' }));
		await waitFor(() => expect(navigate).toHaveBeenCalled());
		expect(screen.queryByRole('form', { name: /OAuth client/ })).toBeNull();
		expect(document.body.innerHTML).not.toContain('shh');
	});

	it('leaves the secret out when blank, and shows "set" for a stored one without its value', async () => {
		listMock.mockResolvedValue([server({ client_secret_set: true })]);
		mount();
		const f = await needClient();
		const secret = within(f).getByLabelText('Client secret') as HTMLInputElement;
		expect(secret.placeholder).toBe('set');
		expect(secret.value).toBe('');
		await fireEvent.input(within(f).getByLabelText('Client id'), { target: { value: 'cid-1' } });
		await fireEvent.submit(f);
		await waitFor(() => expect(clientMock).toHaveBeenCalledWith(undefined, PROJECT, server().id, { client_id: 'cid-1' }));
	});

	it('shows the server’s refusal and keeps the form open', async () => {
		clientMock.mockRejectedValue(problem(422, 'client_id is too long'));
		mount();
		const f = await needClient();
		await fireEvent.input(within(f).getByLabelText('Client id'), { target: { value: 'x' } });
		await fireEvent.submit(f);
		expect((await within(f).findByRole('alert')).textContent).toBe('client_id is too long');
		expect(connectMock).toHaveBeenCalledTimes(1);
	});
});

describe('Disconnect, Delete and Enabled', () => {
	it('disconnects only after a confirm', async () => {
		listMock.mockResolvedValue([server({ oauth_connected: true, status: 'connected' })]);
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Disconnect/);
		expect(disconnectMock).not.toHaveBeenCalled();
		const dialog = screen.getByRole('alertdialog', { name: 'Disconnect monarch?' });
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		expect(disconnectMock).not.toHaveBeenCalled();
		await pickMenu(r, /^Disconnect/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Disconnect' }));
		await waitFor(() => expect(disconnectMock).toHaveBeenCalledWith(undefined, PROJECT, server().id));
		expect(await screen.findByText(/monarch disconnected/)).toBeTruthy();
	});

	it('offers no Disconnect for a server that holds no sign-in', async () => {
		mount();
		const r = await row('monarch');
		expect(within(r).queryByRole('button', { name: /Disconnect/ })).toBeNull();
	});

	it('deletes only after a confirm', async () => {
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Delete/);
		expect(deleteMock).not.toHaveBeenCalled();
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));
		expect(deleteMock).not.toHaveBeenCalled();
		await pickMenu(r, /^Delete/);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Delete' }));
		await waitFor(() => expect(deleteMock).toHaveBeenCalledWith(undefined, PROJECT, server().id));
		expect(await screen.findByText(/monarch deleted/)).toBeTruthy();
	});

	it('shows a refused delete and a 404 reloads the list', async () => {
		deleteMock.mockRejectedValue(new ApiError(404, 'DELETE x'));
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Delete/);
		listMock.mockResolvedValue([]);
		await fireEvent.click(within(screen.getByRole('alertdialog')).getByRole('button', { name: 'Delete' }));
		expect(await screen.findByText('That server is already gone.')).toBeTruthy();
		expect(await screen.findByText('No MCP servers yet.')).toBeTruthy();
	});

	it('turns a server off and on', async () => {
		mount();
		const r = await row('monarch');
		const box = within(r).getByRole('switch', { name: /Enabled/ });
		expect(box.getAttribute('aria-checked')).toBe('true');
		await fireEvent.click(box);
		await waitFor(() => expect(patchMock).toHaveBeenCalledWith(undefined, PROJECT, server().id, { enabled: false }));
		await waitFor(async () => expect(within(await row('monarch')).getByRole('switch', { name: /Enabled/ }).getAttribute('aria-checked')).toBe('false'));
	});

	it('shows a refused change', async () => {
		patchMock.mockRejectedValue(new ApiError(403, 'PATCH x'));
		mount();
		const r = await row('monarch');
		await fireEvent.click(within(r).getByRole('switch', { name: /Enabled/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('do not have permission to change');
	});
});

describe('Escape on a confirm (IMM-2803)', () => {
	it('closes Reconnect, Disconnect and Delete without calling the server', async () => {
		listMock.mockResolvedValue([server({ oauth_connected: true, status: 'connected' })]);
		mount();
		for (const [button, title] of [
			[/^Reconnect/, 'Reconnect monarch?'],
			[/^Disconnect/, 'Disconnect monarch?'],
			[/^Delete/, 'Delete monarch?']
		] as const) {
			await pickMenu(await row('monarch'), button);
			await fireEvent.keyDown(screen.getByRole('alertdialog', { name: title }), { key: 'Escape' });
			expect(screen.queryByRole('alertdialog')).toBeNull();
		}
		expect(connectMock).not.toHaveBeenCalled();
		expect(disconnectMock).not.toHaveBeenCalled();
		expect(deleteMock).not.toHaveBeenCalled();
	});
});

describe('paste-back sign-in (IMM-2708)', () => {
	const LOOPBACK = 'http://127.0.0.1:33418/callback?code=C0DE&state=ST8';

	async function openConnect(name = 'monarch') {
		const r = await row(name);
		await pickMenu(r, /^(Re)?[Cc]onnect/);
		return within(screen.getByRole('alertdialog'));
	}

	it('offers the choice in the connect dialog, off for a web server', async () => {
		mount();
		const d = await openConnect();
		const box = d.getByRole('checkbox', { name: /pasting the address back/ }) as HTMLInputElement;
		expect(box.checked).toBe(false);
		expect(d.getByText(/sent to the server to sign in/)).toBeTruthy();
	});

	it('changes the setting first, then connects, and shows the paste box instead of navigating', async () => {
		const navigate = vi.fn();
		patchMock.mockResolvedValue(server({ oauth_callback: 'loopback' }));
		mount({ navigate });
		const d = await openConnect();
		await fireEvent.click(d.getByRole('checkbox', { name: /pasting the address back/ }));
		await fireEvent.click(d.getByRole('button', { name: 'Connect' }));
		const form = await screen.findByRole('form', { name: /Finish signing in to monarch/ });
		expect(patchMock).toHaveBeenCalledWith(undefined, PROJECT, server().id, { oauth_callback: 'loopback' });
		expect(patchMock.mock.invocationCallOrder[0]).toBeLessThan(connectMock.mock.invocationCallOrder[0]);
		expect(navigate).not.toHaveBeenCalled();
		const link = within(form).getByRole('link', { name: 'Open the sign-in page' }) as HTMLAnchorElement;
		expect(link.getAttribute('href')).toBe('https://auth.monarch.com/authorize?state=abc');
		expect(link.getAttribute('rel')).toContain('noopener');
		expect(form.textContent).toContain('your browser shows a page that can’t be reached. Copy that page’s address and paste it here.');
		expect(within(form).getByRole('textbox')).toBeTruthy();
		expect(within(form).getByRole('button', { name: 'Finish' })).toBeTruthy();
	});

	it('does not change the setting when it was not touched', async () => {
		mount({ navigate: vi.fn() });
		const d = await openConnect();
		await fireEvent.click(d.getByRole('button', { name: 'Connect' }));
		await waitFor(() => expect(connectMock).toHaveBeenCalled());
		expect(patchMock).not.toHaveBeenCalled();
	});

	it('finishes: sends the pasted address trimmed, clears the box, shows connected, reloads', async () => {
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		mount();
		const r = await row('monarch');
		await pickMenu(r, /^Paste address/);
		const form = await screen.findByRole('form', { name: /Finish signing in/ });
		expect(form.textContent).toContain('Start with Connect if you have not signed in yet.');
		await fireEvent.input(within(form).getByRole('textbox'), { target: { value: `  ${LOOPBACK}\n` } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Finish' }));
		await waitFor(() => expect(completeMock).toHaveBeenCalledWith(undefined, PROJECT, server().id, LOOPBACK));
		expect(await screen.findByText('monarch connected.')).toBeTruthy();
		expect(screen.queryByRole('form', { name: /Finish signing in/ })).toBeNull();
		expect(listMock).toHaveBeenCalledTimes(2);
	});

	it('asks for an address before sending anything', async () => {
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		mount();
		await pickMenu(await row('monarch'), /^Paste address/);
		const form = await screen.findByRole('form', { name: /Finish signing in/ });
		await fireEvent.click(within(form).getByRole('button', { name: 'Finish' }));
		expect((await within(form).findByRole('alert')).textContent).toContain('Paste the address');
		expect(completeMock).not.toHaveBeenCalled();
	});

	it('shows a refusal as text, empties the box (the code is single use) and never echoes the address', async () => {
		completeMock.mockRejectedValue(problem(410, 'this sign-in has expired or was already used: start it again with Connect'));
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		mount();
		await pickMenu(await row('monarch'), /^Paste address/);
		const form = await screen.findByRole('form', { name: /Finish signing in/ });
		const box = within(form).getByRole('textbox') as HTMLInputElement;
		await fireEvent.input(box, { target: { value: LOOPBACK } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Finish' }));
		// A used sign-in closes the form and says so where it was.
		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('expired or was already used');
		expect(screen.queryByRole('form', { name: /Finish signing in/ })).toBeNull();
		expect(document.body.textContent).not.toContain('C0DE');
	});

	it('keeps the pasted value after a plain 422 so it can be corrected, and sends it again', async () => {
		completeMock.mockRejectedValueOnce(problem(422, 'that is not the sign-in page’s address: it should use port 33418'));
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		mount();
		await pickMenu(await row('monarch'), /^Paste address/);
		const form = await screen.findByRole('form', { name: /Finish signing in/ });
		const box = within(form).getByRole('textbox') as HTMLInputElement;
		await fireEvent.input(box, { target: { value: 'http://127.0.0.1:8080/callback?code=C0DE&state=ST8' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Finish' }));
		expect((await within(form).findByRole('alert')).textContent).toContain('port 33418');
		expect(box.value).toBe('http://127.0.0.1:8080/callback?code=C0DE&state=ST8');
		await fireEvent.input(box, { target: { value: LOOPBACK } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Finish' }));
		await waitFor(() => expect(completeMock).toHaveBeenLastCalledWith(undefined, PROJECT, server().id, LOOPBACK));
	});

	it('empties the box on a provider refusal, a 403 and Cancel', async () => {
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		mount();
		for (const err of [
			problem(422, 'You said no', { code: 'oauth_refused', oauth_error: 'access_denied' }),
			problem(403, 'this sign-in was started by someone else')
		]) {
			completeMock.mockRejectedValueOnce(err);
			await pickMenu(await row('monarch'), /^Paste address/);
			const form = await screen.findByRole('form', { name: /Finish signing in/ });
			const box = within(form).getByRole('textbox') as HTMLInputElement;
			await fireEvent.input(box, { target: { value: LOOPBACK } });
			await fireEvent.click(within(form).getByRole('button', { name: 'Finish' }));
			await within(form).findByRole('alert');
			expect(box.value).toBe('');
		}
		const form = await screen.findByRole('form', { name: /Finish signing in/ });
		const box = within(form).getByRole('textbox') as HTMLInputElement;
		await fireEvent.input(box, { target: { value: LOOPBACK } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Cancel' }));
		await pickMenu(await row('monarch'), /^Paste address/);
		expect((within(await screen.findByRole('form', { name: /Finish signing in/ })).getByRole('textbox') as HTMLInputElement).value).toBe('');
	});

	it('says the setting changed and the server is signed out when Connect fails after the change, without reverting it', async () => {
		patchMock.mockResolvedValue(server({ oauth_callback: 'loopback' }));
		connectMock.mockRejectedValue(problem(502, 'x'));
		mount();
		const d = await openConnect();
		await fireEvent.click(d.getByRole('checkbox', { name: /pasting the address back/ }));
		await fireEvent.click(d.getByRole('button', { name: 'Connect' }));
		const alert = await screen.findByRole('alert');
		expect(alert.textContent).toContain('sign-in method was changed');
		expect(alert.textContent).toContain('monarch is now signed out');
		expect(alert.textContent).toContain('Press Connect again');
		expect(patchMock).toHaveBeenCalledTimes(1);
		expect(patchMock).not.toHaveBeenCalledWith(undefined, PROJECT, server().id, { oauth_callback: 'web' });
	});

	it('a failed Connect with no setting change says nothing of a change', async () => {
		connectMock.mockRejectedValue(problem(502, 'x'));
		mount();
		const d = await openConnect();
		await fireEvent.click(d.getByRole('button', { name: 'Connect' }));
		expect((await screen.findByRole('alert')).textContent).not.toContain('was changed');
	});

	it('shows the provider\'s own refusal as inert text', async () => {
		completeMock.mockRejectedValue(problem(422, 'You said no <img src=x onerror=alert(1)>', { code: 'oauth_refused', oauth_error: 'access_denied' }));
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		mount();
		await pickMenu(await row('monarch'), /^Paste address/);
		const form = await screen.findByRole('form', { name: /Finish signing in/ });
		await fireEvent.input(within(form).getByRole('textbox'), { target: { value: '?error=access_denied' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Finish' }));
		const alert = await within(form).findByRole('alert');
		expect(alert.textContent).toBe('The MCP server said: You said no <img src=x onerror=alert(1)>');
		expect(alert.querySelector('img')).toBeNull();
	});

	it('closes on an expired sign-in so Connect starts a new one, and Cancel closes it', async () => {
		completeMock.mockRejectedValue(problem(410, 'this sign-in has expired or was already used: start it again with Connect'));
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		mount();
		await pickMenu(await row('monarch'), /^Paste address/);
		let form = await screen.findByRole('form', { name: /Finish signing in/ });
		await fireEvent.input(within(form).getByRole('textbox'), { target: { value: LOOPBACK } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Finish' }));
		await waitFor(() => expect(screen.queryByRole('form', { name: /Finish signing in/ })).toBeNull());
		expect((await screen.findByRole('alert')).textContent).toContain('expired or was already used');
		await pickMenu(await row('monarch'), /^Paste address/);
		form = await screen.findByRole('form', { name: /Finish signing in/ });
		await fireEvent.click(within(form).getByRole('button', { name: 'Cancel' }));
		expect(screen.queryByRole('form', { name: /Finish signing in/ })).toBeNull();
	});

	it('offers Paste address for a loopback server only', async () => {
		listMock.mockResolvedValue([server({ name: 'web' }), server({ id: '2', name: 'lb', oauth_callback: 'loopback' })]);
		mount();
		expect(await menuLabels(await row('web'))).not.toContain('Paste address');
		expect(await menuLabels(await row('lb'))).toContain('Paste address');
	});

	it('a refused sign-in address is never opened', async () => {
		connectMock.mockResolvedValue({ authorize_url: 'javascript:alert(1)' });
		listMock.mockResolvedValue([server({ oauth_callback: 'loopback' })]);
		mount();
		const d = await openConnect();
		await fireEvent.click(d.getByRole('button', { name: 'Connect' }));
		expect((await screen.findByRole('alert')).textContent).toContain('not a plain https address');
		expect(screen.queryByRole('link', { name: 'Open the sign-in page' })).toBeNull();
	});
});

describe('the Huddle Mail row (IMM-2755)', () => {
	it('is on the tab beside the servers and gets the organization link', async () => {
		mount({ orgEmailHref: '/orgs/acme/email' });
		await row('monarch');
		expect(screen.getByRole('heading', { name: 'Huddle Mail' })).toBeTruthy();
		expect(screen.getByText(/only Huddle users can receive mail/i)).toBeTruthy();
	});
});

describe('ProjectMcpServers heading (IMM-3312)', () => {
	it('shows its own heading by default, and with heading={false} leaves it out while the section keeps its name', async () => {
		const { unmount } = mount();
		expect(await screen.findByRole('heading', { name: 'MCP servers' })).toBeTruthy();
		unmount();
		mount({ heading: false });
		await screen.findByRole('region', { name: 'MCP servers' });
		expect(screen.queryByRole('heading', { name: 'MCP servers' })).toBeNull();
	});
});

describe('the add form behind a button (IMM-3333)', () => {
	it('has no opening paragraph, hides the form until Add server..., and puts it above the list', async () => {
		mount();
		const list = await screen.findByRole('list', { name: 'MCP servers' });
		expect(screen.queryByText(/Remote MCP servers/)).toBeNull();
		expect(screen.queryByRole('form', { name: 'Add an MCP server' })).toBeNull();
		const button = screen.getByRole('button', { name: 'Add server...' });
		expect(button.getAttribute('aria-expanded')).toBe('false');
		await fireEvent.click(button);
		const form = screen.getByRole('form', { name: 'Add an MCP server' });
		expect(button.getAttribute('aria-expanded')).toBe('true');
		expect(form.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		await waitFor(() => expect(document.activeElement).toBe(within(form).getByLabelText('Server address')));
	});

	it('hides on Cancel and after a successful add, returning focus to the button', async () => {
		mount();
		await row('monarch');
		const button = screen.getByRole('button', { name: 'Add server...' });
		await fireEvent.click(button);
		await fireEvent.click(within(screen.getByRole('form', { name: 'Add an MCP server' })).getByRole('button', { name: 'Cancel' }));
		expect(screen.queryByRole('form', { name: 'Add an MCP server' })).toBeNull();
		await waitFor(() => expect(document.activeElement).toBe(button));

		await fireEvent.click(button);
		const form = screen.getByRole('form', { name: 'Add an MCP server' });
		await fireEvent.input(within(form).getByLabelText('Server address'), { target: { value: 'https://notes.example/mcp' } });
		await fireEvent.input(within(form).getByLabelText('Name'), { target: { value: 'notes' } });
		await fireEvent.submit(form);
		await waitFor(() => expect(screen.queryByRole('form', { name: 'Add an MCP server' })).toBeNull());
		await waitFor(() => expect(document.activeElement).toBe(button));
	});
});

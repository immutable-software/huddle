import { openRowMenu, pickMenu, menuLabels, fillHeaderDialog, openHeaderDialog, saveHeaderDialog } from '$lib/mcpFormTestUtils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import ProjectMcpServers from './ProjectMcpServers.svelte';
import { ApiError } from '$lib/api';
import { mcpRegistry, type McpRegistry } from '$lib/api/mcpRegistry';
import { listMcpServers, setMcpOverride, type McpServer } from '$lib/api/mcpServers';

// The tiers of the MCP servers list (IMM-2745, epic IMM-2724): the project's
// inherited rows and their switch, and the organization and install pages,
// which are the same component over another registry.

vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listProjectSecrets: vi.fn().mockResolvedValue([]) };
});
vi.mock('$lib/api/mcpServers', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listMcpServers: vi.fn(), setMcpOverride: vi.fn() };
});
vi.mock('$lib/api/mcpRegistry', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, mcpRegistry: vi.fn() };
});
vi.mock('$lib/api/huddleMail', () => ({
	getHuddleMail: vi.fn(() => new Promise(() => {})),
	setHuddleMail: vi.fn()
}));

Element.prototype.scrollIntoView = vi.fn();

const PROJECT = '33333333-3333-4333-8333-333333333333';
const listMock = vi.mocked(listMcpServers);
const overrideMock = vi.mocked(setMcpOverride);
const registryMock = vi.mocked(mcpRegistry);
const realRegistry = (await vi.importActual<typeof import('$lib/api/mcpRegistry')>('$lib/api/mcpRegistry')).mcpRegistry;

const server = (over: Partial<McpServer> = {}): McpServer => ({
	id: '11111111-1111-4111-8111-111111111111',
	name: 'wiki',
	tier: 'organization',
	url: 'https://wiki.example.com/mcp',
	transport: 'http',
	auth_kind: 'oauth',
	oauth_callback: 'web',
	enabled: true,
	status: 'connected',
	status_detail: '',
	oauth_connected: true,
	client_secret_set: false,
	created_by: 'u1',
	updated_by: 'u1',
	created_at: '2026-11-23T00:00:00Z',
	updated_at: '2026-11-23T00:00:00Z',
	effective_enabled: true,
	...over
});

// Every button on a row but the Tools button, which only shows the project's choice of tools (IMM-2870).
const controls = (el: HTMLElement) => within(el).queryAllByRole('button').filter((b) => !b.getAttribute('aria-label')?.startsWith('Actions for')).map((b) => b.textContent?.trim());

async function row(name: string): Promise<HTMLElement> {
	const list = await screen.findByRole('list', { name: 'MCP servers' });
	return within(list).getByText(name, { selector: 'code' }).closest('li') as HTMLElement;
}

beforeEach(() => {
	vi.clearAllMocks();
	// The project page runs the real registry over the (mocked) project functions.
	registryMock.mockImplementation(realRegistry);
	listMock.mockResolvedValue([]);
	overrideMock.mockResolvedValue(server());
});
afterEach(cleanup);

describe('a project’s inherited servers', () => {
	const inherited = () => [
		server({ id: 'a', name: 'wiki', tier: 'organization' }),
		server({ id: 'b', name: 'docs', tier: 'install', override_enabled: false, effective_enabled: false }),
		server({ id: 'c', name: 'dead', tier: 'install', enabled: false, effective_enabled: false }),
		server({ id: 'd', name: 'own', tier: 'project' })
	];

	it('labels each tier, says where it is managed, and leaves a project’s own server unlabelled', async () => {
		listMock.mockResolvedValue(inherited());
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		const wiki = await row('wiki');
		expect(within(wiki).getByText('Org')).toBeTruthy();
		expect(await menuLabels(wiki)).toEqual(['Tools']);
		const docs = await row('docs');
		expect(within(docs).getByText('Install')).toBeTruthy();
		expect(await menuLabels(docs)).toEqual(['Tools', 'Manage in Settings']);
		const own = await row('own');
		expect(within(own).queryByText('Org')).toBeNull();
		expect(within(own).queryByText('Install')).toBeNull();
		expect(own.textContent).not.toContain('Inherited from');
		expect(within(own).queryByRole('switch', { name: /Use in this project/ })).toBeNull();
	});

	it('shows the switch on for an untouched server, off with a chip for an overridden one', async () => {
		listMock.mockResolvedValue(inherited());
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		const wiki = await row('wiki');
		expect(within(wiki).getByRole('switch', { name: /Use in this project/ }).getAttribute('aria-checked')).toBe('true');
				const docs = await row('docs');
		expect(within(docs).getByRole('switch', { name: /Use in this project/ }).getAttribute('aria-checked')).toBe('false');
		expect(docs.querySelector('.dim')).not.toBeNull();
		expect(wiki.querySelector('.dim')).toBeNull();
	});

	it('turns a server off for this project and back on, through the override route only', async () => {
		listMock.mockResolvedValue(inherited());
		overrideMock.mockResolvedValueOnce(server({ id: 'a', name: 'wiki', override_enabled: false, effective_enabled: false }));
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		let wiki = await row('wiki');
		await fireEvent.click(within(wiki).getByRole('switch', { name: /Use in this project/ }));
		await waitFor(() => expect(overrideMock).toHaveBeenCalledWith(undefined, PROJECT, 'a', false));
		wiki = await row('wiki');
		await waitFor(() => expect(within(wiki).getByRole('switch', { name: /Use in this project/ }).getAttribute('aria-checked')).toBe('false'));
		overrideMock.mockResolvedValueOnce(server({ id: 'a', name: 'wiki' }));
		await fireEvent.click(within(wiki).getByRole('switch', { name: /Use in this project/ }));
		await waitFor(() => expect(overrideMock).toHaveBeenLastCalledWith(undefined, PROJECT, 'a', true));
		await waitFor(() => expect(within(wiki).getByRole('switch', { name: /Use in this project/ }).getAttribute('aria-checked')).toBe('true'));
		expect(registryMock).toHaveBeenCalled();
	});

	it('cannot switch on a server that its own tier disabled, and says why', async () => {
		listMock.mockResolvedValue(inherited());
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		const dead = await row('dead');
		expect((within(dead).getByRole('switch', { name: /Use in this project/ }) as HTMLButtonElement).disabled).toBe(true);
		expect(within(dead).getByRole('switch', { name: /Use in this project/ }).getAttribute('title')).toBe('It is disabled at its own tier, so no project uses it.');
	});

	it('offers a member who cannot manage the project the labels and no switch', async () => {
		listMock.mockResolvedValue(inherited());
		render(ProjectMcpServers, { projectID: PROJECT, canManage: false });
		const wiki = await row('wiki');
		expect(within(wiki).getByText('Org')).toBeTruthy();
		expect(within(wiki).queryByRole('switch')).toBeNull();
		expect(controls(wiki)).toEqual([]);
		expect(await menuLabels(wiki)).toEqual(['Tools']);
	});

	it('shows a refusal, and reads the list again so the switch is not left lying', async () => {
		listMock.mockResolvedValue(inherited());
		overrideMock.mockRejectedValueOnce(new ApiError(403, 'PUT x'));
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		const wiki = await row('wiki');
		await fireEvent.click(within(wiki).getByRole('switch', { name: /Use in this project/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('do not have permission to change this project’s MCP servers');
		await waitFor(() => expect(listMock).toHaveBeenCalledTimes(2));
	});
});

// A registry that answers from memory, for the organization and install pages.
function stubRegistry(servers: McpServer[]): McpRegistry {
	const reg: McpRegistry = {
		path: '/x',
		list: vi.fn(async () => servers),
		create: vi.fn(async () => server({ name: 'notes' })),
		patch: vi.fn(async () => server()),
		remove: vi.fn(async () => undefined),
		connect: vi.fn(async () => ({ authorize_url: 'https://auth.example.com/authorize?state=abc' })),
		disconnect: vi.fn(async () => undefined),
		setClient: vi.fn(async () => undefined),
		complete: vi.fn(async () => server()),
		test: vi.fn(async () => ({ ok: true, reason: 'ok', message: 'Reached the server, 1 tool.', tool_count: 1, tools: ['a'] }))
	};
	registryMock.mockReturnValue(reg);
	return reg;
}

describe('the organization page', () => {
	const scope = { tier: 'organization', id: 'acme' } as const;

	it('reads the organization registry and shows its servers with the controls', async () => {
		const reg = stubRegistry([server({ status: 'needs_auth', oauth_connected: false })]);
		render(ProjectMcpServers, { scope, canManage: true });
		const wiki = await row('wiki');
		expect(registryMock).toHaveBeenCalledWith(scope);
		expect(reg.list).toHaveBeenCalled();
		expect(await menuLabels(wiki)).toContain('Connect');
		expect(await menuLabels(wiki)).toContain('Delete');
		// A row at its own tier has no tier chip and no "use in this project" switch.
		expect(within(wiki).queryByText('Org')).toBeNull();
		expect(wiki.textContent).not.toContain('Inherited from');
		// Which tools load is a project's choice (IMM-2870), so a tier's own page has no Tools button.
		expect(await menuLabels(wiki)).not.toContain('Tools');
		// No tools listing API at this tier, so no tool count either (IMM-3631).
		expect(within(wiki).queryByTestId('mcp-tool-count')).toBeNull();
		// Huddle Mail is the project's own opt-in, not this page's.
		expect(screen.queryByText(/Huddle Mail/)).toBeNull();
	});

	it('warns that everyone in the organization acts as the connecting account, in every project', async () => {
		const reg = stubRegistry([server({ status: 'needs_auth', oauth_connected: false })]);
		const navigate = vi.fn();
		render(ProjectMcpServers, { scope, canManage: true, navigate });
		const wiki = await row('wiki');
		await pickMenu(wiki, 'Connect');
		const dialog = await screen.findByRole('alertdialog', { name: 'Connect wiki?' });
		const note = within(dialog).getByRole('note').textContent ?? '';
		expect(note).toContain('Every member of this organization will act as you on wiki.example.com, in every project of the organization.');
		expect(note).not.toContain('in this project will');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Connect' }));
		await waitFor(() => expect(reg.connect).toHaveBeenCalledWith('11111111-1111-4111-8111-111111111111', { allow_write: false }));
		await waitFor(() => expect(navigate).toHaveBeenCalledWith('https://auth.example.com/authorize?state=abc'));
	});

	it('lists install servers read-only, with the inherited line and header names only (IMM-3630)', async () => {
		stubRegistry([
			server({ id: 'a', name: 'wiki' }),
			server({
				id: 'b',
				name: 'keyed',
				tier: 'install',
				auth_kind: 'none',
				headers: [{ name: 'X-Key', secret: true }]
			})
		]);
		render(ProjectMcpServers, { scope, canManage: true });
		const keyed = await row('keyed');
		expect(within(keyed).getByText('Install')).toBeTruthy();
		expect(within(keyed).getByText('Install').getAttribute('title')).toBe('Always on for every project of the organization.');
		// Read-only: no switch, and the menu only links to where it is managed.
		expect(controls(keyed)).toEqual([]);
		expect(within(keyed).queryByRole('switch')).toBeNull();
		expect(await menuLabels(keyed)).toEqual(['Manage in Settings']);
		// The organization's own server keeps its controls and has no tier chip.
		expect(await menuLabels(await row('wiki'))).toContain('Delete');
	});

	it('shows the organization server where it has the same name as an install one (IMM-3630)', async () => {
		// The API lists one server per name: the organization's takes the install one's place.
		stubRegistry([server({ id: 'a', name: 'wiki', tier: 'organization' })]);
		render(ProjectMcpServers, { scope, canManage: true });
		const wiki = await row('wiki');
		expect(wiki.querySelector('.chip.tier')).toBeNull();
		expect(await menuLabels(wiki)).toContain('Delete');
	});

	it('offers controls only on a row of its own tier, never on a stray row of another', async () => {
		stubRegistry([server({ id: 'a', name: 'wiki' }), server({ id: 'b', name: 'strays', tier: 'install' })]);
		render(ProjectMcpServers, { scope, canManage: true });
		expect(await menuLabels(await row('wiki'))).toContain('Reconnect');
		expect(controls(await row('strays'))).toEqual([]);
		expect(await menuLabels(await row('strays'))).toEqual(['Manage in Settings']);
		expect(within(await row('strays')).queryByRole('switch')).toBeNull();
	});

	it('adds a server with a sealed secret header: a value, not a project secret (IMM-3624)', async () => {
		const reg = stubRegistry([]);
		render(ProjectMcpServers, { scope, canManage: true });
		await fireEvent.click(await screen.findByRole('button', { name: 'Add server...' }));
		const form = await screen.findByRole('form', { name: 'Add an MCP server' });
		expect(within(form).getByRole('switch', { name: 'OAuth' })).toBeTruthy();
		expect(within(form).queryByRole('radio', { name: /header/ })).toBeNull();
		await fireEvent.input(within(form).getByLabelText('Server address'), { target: { value: 'https://notes.example.com/mcp' } });
		await fireEvent.input(within(form).getByLabelText('Name'), { target: { value: 'notes' } });
		await fireEvent.click(within(form).getByRole('switch', { name: 'OAuth' }));
		const dialog = await openHeaderDialog(form, 'add');
		await fillHeaderDialog(dialog, { name: 'X-Litellm-Api-Key', secret: true });
		const value = within(dialog).getByLabelText('Value') as HTMLInputElement;
		expect(value.type).toBe('password');
		await fireEvent.input(value, { target: { value: 'sk-org' } });
		await saveHeaderDialog(dialog);
		await fireEvent.click(within(form).getByRole('button', { name: 'Add server' }));
		await waitFor(() => expect(reg.create).toHaveBeenCalled());
		expect(vi.mocked(reg.create).mock.calls[0][0]).toMatchObject({
			name: 'notes',
			auth_kind: 'none',
			headers: [{ name: 'X-Litellm-Api-Key', value: 'sk-org', secret: true }]
		});
	});

	it('edits a server’s headers: a stored secret shows blank and is kept when left blank', async () => {
		const reg = stubRegistry([server({ auth_kind: 'none', headers: [{ name: 'X-Key', secret: true }, { name: 'X-Tenant', secret: false, value: 'acme' }] })]);
		vi.mocked(reg.patch).mockResolvedValueOnce(server({ auth_kind: 'none', headers: [{ name: 'X-Key', secret: true }] }));
		render(ProjectMcpServers, { scope, canManage: true });
		const wiki = await row('wiki');
		expect(wiki.textContent).not.toContain('acme');
		await pickMenu(wiki, 'Edit');
		const form = await screen.findByRole('form', { name: 'Edit wiki' });
		const dialog = await openHeaderDialog(form, 'X-Key');
		expect((within(dialog).getByLabelText('Value') as HTMLInputElement).value).toBe('');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		await fireEvent.click(within(form).getByRole('button', { name: 'Remove header X-Tenant' }));
		await fireEvent.submit(form);
		await waitFor(() => expect(reg.patch).toHaveBeenCalledWith('11111111-1111-4111-8111-111111111111', { headers: [{ name: 'X-Key', secret: true }] }));
		expect(await screen.findByText('wiki saved. Sessions started from now on use it.')).toBeTruthy();
	});

	it('shows a 403 as the organization’s, not the project’s', async () => {
		const reg = stubRegistry([server()]);
		vi.mocked(reg.patch).mockRejectedValueOnce(new ApiError(403, 'PATCH x'));
		render(ProjectMcpServers, { scope, canManage: true });
		const wiki = await row('wiki');
		await fireEvent.click(within(wiki).getByRole('switch', { name: /Enabled/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('do not have permission to change this organization’s MCP servers');
	});
});

describe('the Admin page', () => {
	const scope = { tier: 'install' } as const;

	it('warns that every user of the installation acts as the connecting account', async () => {
		stubRegistry([server({ tier: 'install', status: 'needs_auth', oauth_connected: false })]);
		render(ProjectMcpServers, { scope, canManage: true });
		const wiki = await row('wiki');
		await pickMenu(wiki, 'Connect');
		const dialog = await screen.findByRole('alertdialog', { name: 'Connect wiki?' });
		const note = within(dialog).getByRole('note').textContent ?? '';
		expect(note).toContain('Every user of this installation will act as the account you sign in with on wiki.example.com');
		expect(note).toContain('Connect a dedicated service account, never a personal one.');
	});

	it('uses the install registry and the installation’s own words for a refusal', async () => {
		const reg = stubRegistry([server({ tier: 'install' })]);
		vi.mocked(reg.patch).mockRejectedValueOnce(new ApiError(403, 'PATCH x'));
		render(ProjectMcpServers, { scope, canManage: true });
		expect(registryMock).toHaveBeenCalledWith(scope);
		const wiki = await row('wiki');
		await fireEvent.click(within(wiki).getByRole('switch', { name: /Enabled/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('do not have permission to change the installation’s MCP servers');
	});
});

describe('the opening paragraph (IMM-3333)', () => {
	it('is shown on the organization and install pages, which the project pages drop', async () => {
		stubRegistry([server()]);
		const { unmount } = render(ProjectMcpServers, { scope: { tier: 'organization', id: 'acme' }, canManage: true });
		await row('wiki');
		expect(screen.queryByText(/Remote MCP servers registered here/)).toBeNull();
		unmount();
		stubRegistry([server({ tier: 'install' })]);
		render(ProjectMcpServers, { scope: { tier: 'install' }, canManage: true });
		await row('wiki');
		expect(screen.queryByText(/inherited by every project of every organization/)).toBeNull();
	});

	it('has no intro on a project page either', async () => {
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		await screen.findByRole('button', { name: 'Add server...' });
		expect(screen.queryByText(/Remote MCP servers give/)).toBeNull();
	});
});

describe('Edit server on the organization page (IMM-3635)', () => {
	const scope = { tier: 'organization', id: 'acme' } as const;

	it('opens from a tap on an own row, saves through the tier’s patch, and inherited rows do not open it', async () => {
		const reg = stubRegistry([
			server({ auth_kind: 'none' }),
			server({ id: '22222222-2222-4222-8222-222222222222', name: 'docs', tier: 'install', url: 'https://docs.example.com/mcp' })
		]);
		vi.mocked(reg.patch).mockResolvedValueOnce(server({ auth_kind: 'none', transport: 'sse' }));
		render(ProjectMcpServers, { scope, canManage: true });
		const docs = await row('docs');
		expect(within(docs).queryByRole('button', { name: 'Edit docs' })).toBeNull();
		expect(await menuLabels(docs)).not.toContain('Edit');
		const wiki = await row('wiki');
		await fireEvent.click(within(wiki).getByRole('button', { name: 'Edit wiki' }));
		const form = await screen.findByRole('form', { name: 'Edit wiki' });
		await fireEvent.change(within(form).getByLabelText('Transport'), { target: { value: 'sse' } });
		await fireEvent.submit(form);
		await waitFor(() => expect(reg.patch).toHaveBeenCalledWith('11111111-1111-4111-8111-111111111111', { transport: 'sse' }));
	});

	it('turning OAuth off sends auth_kind and warns about the connection', async () => {
		const reg = stubRegistry([server()]);
		render(ProjectMcpServers, { scope, canManage: true });
		await pickMenu(await row('wiki'), 'Edit');
		const form = await screen.findByRole('form', { name: 'Edit wiki' });
		await fireEvent.click(within(form).getByRole('switch', { name: 'OAuth' }));
		expect(within(form).getByRole('note').textContent).toContain('signs the server out');
		await fireEvent.submit(form);
		await waitFor(() => expect(reg.patch).toHaveBeenCalledWith('11111111-1111-4111-8111-111111111111', { auth_kind: 'none' }));
	});

	it('a viewer without manage rights has no Edit', async () => {
		stubRegistry([server()]);
		render(ProjectMcpServers, { scope, canManage: false });
		const wiki = await row('wiki');
		expect(within(wiki).queryByRole('button', { name: 'Edit wiki' })).toBeNull();
	});
});

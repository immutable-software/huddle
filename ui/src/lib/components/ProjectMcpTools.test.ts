import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import ProjectMcpTools from './ProjectMcpTools.svelte';
import ProjectMcpServers from './ProjectMcpServers.svelte';
import { ApiError } from '$lib/api';
import { getMcpTools, listMcpServers, setMcpTools, type McpServer, type McpToolsView } from '$lib/api/mcpServers';

vi.mock('$lib/api/mcpServers', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, getMcpTools: vi.fn(), setMcpTools: vi.fn(), listMcpServers: vi.fn() };
});
vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listProjectSecrets: vi.fn(async () => []) };
});
vi.mock('$lib/api/huddleMail', () => ({ getHuddleMail: vi.fn(() => new Promise(() => {})), setHuddleMail: vi.fn() }));

const getMock = vi.mocked(getMcpTools);
const putMock = vi.mocked(setMcpTools);
const PROJECT = '33333333-3333-4333-8333-333333333333';
const SERVER = '11111111-1111-4111-8111-111111111111';

const TOOLS = [
	{ name: 'add_tasks', description: 'Add tasks' },
	{ name: 'find_tasks' },
	{ name: 'delete_object', description: 'Delete anything' }
];
const view = (over: Partial<McpToolsView> = {}): McpToolsView => ({ all: true, selected: [], tools: TOOLS, ...over });

beforeEach(() => {
	vi.clearAllMocks();
	getMock.mockResolvedValue(view());
	putMock.mockImplementation(async (_c, _p, _s, tools) => (tools === null ? { all: true, selected: [] } : { all: false, selected: tools }));
});
afterEach(cleanup);

const isOff = (el: HTMLElement) => (el as HTMLButtonElement).disabled;
const isChecked = (el: HTMLElement) => (el as HTMLInputElement).checked;

const onclose = vi.fn();
const onreach = vi.fn();
const mount = (props: Record<string, unknown> = {}) =>
	render(ProjectMcpTools, { projectID: PROJECT, serverID: SERVER, serverName: 'todoist', canManage: true, onclose, onreach, ...props });
// The dialog opens with the component and reads the tools once.
const open = async () => {
	await screen.findByRole('group', { name: 'Tools of todoist' });
	await waitFor(() => expect(screen.queryByText(/Reading the server/)).toBeNull());
};
const allRadio = () => screen.getByRole('radio', { name: /All tools/ });
const selectRadio = () => screen.getByRole('radio', { name: /Select tools/ });
const picker = () => screen.getByRole('group', { name: 'Select tools of todoist' });
const pickBoxes = () => within(within(picker()).getByRole('list', { name: 'Tools' })).getAllByRole('checkbox') as HTMLInputElement[];
const useSelection = () => fireEvent.click(screen.getByRole('button', { name: /Use selection/ }));
const saveTools = () => screen.getByRole('button', { name: /Save tools/ });

describe('the tools dialog (IMM-2870, IMM-3631, IMM-3638)', () => {
	it('is a dialog that reads the tools once, when it opens', async () => {
		mount();
		expect(screen.getByRole('alertdialog', { name: 'Tools of todoist' })).toBeTruthy();
		await open();
		expect(getMock).toHaveBeenCalledWith(undefined, PROJECT, SERVER);
		expect(getMock).toHaveBeenCalledTimes(1);
		expect(onreach).toHaveBeenCalledWith(undefined, 3);
	});

	it('Cancel closes it', async () => {
		mount();
		await open();
		await fireEvent.click(screen.getByRole('button', { name: /Cancel/ }));
		expect(onclose).toHaveBeenCalled();
	});

	it('is two radios, All tools chosen, with no explanatory lines, and Save is off until something changes', async () => {
		mount();
		await open();
		expect(isChecked(allRadio())).toBe(true);
		expect(isChecked(selectRadio())).toBe(false);
		expect(screen.queryByText(/Sessions load/)).toBeNull();
		expect(screen.queryByRole('button', { name: /Edit selection/ })).toBeNull();
		expect(isOff(saveTools())).toBe(true);
	});

	it('choosing Select tools opens the picker, with nothing ticked and Use selection off', async () => {
		mount();
		await open();
		await fireEvent.click(selectRadio());
		expect(pickBoxes().map((b) => b.checked)).toEqual([false, false, false]);
		expect(isOff(screen.getByRole('button', { name: /Use selection/ }))).toBe(true);
		expect(within(picker()).getByText(/Select at least one tool/)).toBeTruthy();
	});

	it('cancelling the first pick goes back to All tools', async () => {
		mount();
		await open();
		await fireEvent.click(selectRadio());
		await fireEvent.click(within(document.body).getAllByRole('button', { name: /Cancel/ }).at(-1)!);
		await waitFor(() => expect(screen.queryByRole('group', { name: 'Select tools of todoist' })).toBeNull());
		expect(isChecked(allRadio())).toBe(true);
	});

	it('shows the name on one line and the description on its own line below', async () => {
		mount();
		await open();
		await fireEvent.click(selectRadio());
		const items = within(within(picker()).getByRole('list', { name: 'Tools' })).getAllByRole('listitem');
		const first = items[0];
		const head = first.querySelector('label.head') as HTMLElement;
		expect(head.querySelector('input[type=checkbox]')).toBeTruthy();
		expect(head.querySelector('code')?.textContent).toBe('add_tasks');
		expect(head.textContent).not.toContain('Add tasks');
		const desc = first.querySelector('p.desc') as HTMLElement;
		expect(desc.textContent).toBe('Add tasks');
		expect(head.contains(desc)).toBe(false);
		// A tool with no description has no description line.
		expect(items[1].querySelector('p.desc')).toBeNull();
		// The clamp can be lifted.
		await fireEvent.click(within(first).getByRole('button', { name: /More/ }));
		expect(desc.classList.contains('open')).toBe(true);
	});

	it('the filter matches name and description, case-insensitively, with a count; Select all and none apply to the filtered set', async () => {
		mount();
		await open();
		await fireEvent.click(selectRadio());
		const filter = within(picker()).getByRole('searchbox', { name: 'Filter tools' });
		await fireEvent.input(filter, { target: { value: 'TASKS' } });
		expect(pickBoxes()).toHaveLength(2);
		expect(within(picker()).getByRole('status').textContent).toContain('2 of 3 tools');
		await fireEvent.input(filter, { target: { value: 'anything' } });
		expect(pickBoxes().map((b) => b.closest('li')?.querySelector('code')?.textContent)).toEqual(['delete_object']);
		await fireEvent.input(filter, { target: { value: 'tasks' } });
		await fireEvent.click(within(picker()).getByRole('button', { name: /Select all/ }));
		await fireEvent.input(filter, { target: { value: '' } });
		expect(pickBoxes().map((b) => b.checked)).toEqual([true, true, false]);
		await fireEvent.input(filter, { target: { value: 'add' } });
		await fireEvent.click(within(picker()).getByRole('button', { name: /Select none/ }));
		await fireEvent.input(filter, { target: { value: '' } });
		expect(pickBoxes().map((b) => b.checked)).toEqual([false, true, false]);
		await fireEvent.input(filter, { target: { value: 'zzz' } });
		expect(within(picker()).getByText('No tool matches the filter.')).toBeTruthy();
	});

	it('says so when the server returned no tools', async () => {
		getMock.mockResolvedValue(view({ tools: [] }));
		mount();
		await open();
		expect(screen.getByText('The server returned no tools.')).toBeTruthy();
		expect(onreach).toHaveBeenCalledWith(undefined, 0);
	});

	it('saves exactly the picked names and closes', async () => {
		mount();
		await open();
		await fireEvent.click(selectRadio());
		const boxes = pickBoxes();
		await fireEvent.click(boxes[0]);
		await fireEvent.click(boxes[1]);
		await useSelection();
		await waitFor(() => expect(screen.queryByRole('group', { name: 'Select tools of todoist' })).toBeNull());
		expect(screen.getByRole('button', { name: /Edit selection/ }).textContent).toContain('2 of 3 selected');
		await fireEvent.click(saveTools());
		await waitFor(() => expect(putMock).toHaveBeenCalledWith(undefined, PROJECT, SERVER, ['add_tasks', 'find_tasks']));
		await waitFor(() => expect(onclose).toHaveBeenCalled());
	});

	it('All tools clears the choice (null)', async () => {
		getMock.mockResolvedValue(view({ all: false, selected: ['find_tasks'] }));
		mount();
		await open();
		expect(isChecked(selectRadio())).toBe(true);
		await fireEvent.click(allRadio());
		await fireEvent.click(saveTools());
		await waitFor(() => expect(putMock).toHaveBeenCalledWith(undefined, PROJECT, SERVER, null));
		await waitFor(() => expect(onclose).toHaveBeenCalled());
	});

	it('shows a saved choice with its count, and a saved name the server no longer lists under No longer offered, which can be removed', async () => {
		getMock.mockResolvedValue(view({ all: false, selected: ['find_tasks', 'gone_tool'] }));
		mount();
		await open();
		await fireEvent.click(screen.getByRole('button', { name: /Edit selection/ }));
		expect(pickBoxes().map((b) => b.checked)).toEqual([false, true, false]);
		const gone = within(within(picker()).getByRole('list', { name: 'No longer offered' })).getByRole('checkbox') as HTMLInputElement;
		expect(within(picker()).getByText('gone_tool')).toBeTruthy();
		expect(gone.checked).toBe(true);
		await fireEvent.click(gone);
		await useSelection();
		await fireEvent.click(saveTools());
		await waitFor(() => expect(putMock).toHaveBeenCalledWith(undefined, PROJECT, SERVER, ['find_tasks']));
	});

	it('says Unreachable with the error when the tools could not be listed, and keeps the choice', async () => {
		getMock.mockResolvedValue({ all: false, selected: ['find_tasks'], tools_error: 'the server needs to be connected first' });
		mount();
		await open();
		expect(screen.getByRole('alert').textContent).toMatch(/Unreachable.*the server needs to be connected first/);
		expect(onreach).toHaveBeenCalledWith('the server needs to be connected first', 0);
		await fireEvent.click(screen.getByRole('button', { name: /Edit selection/ }));
		expect(within(picker()).getByText('find_tasks')).toBeTruthy();
	});

	it('shows a failed read and a failed save, and keeps the draft on a failed save', async () => {
		getMock.mockRejectedValueOnce(new ApiError(404, 'GET x', { status: 404, title: 'Not Found', detail: 'no such MCP server' } as never));
		mount();
		await open();
		expect((await screen.findByRole('alert')).textContent).toContain('no such MCP server');
		cleanup();
		await waitFor(() => expect(document.querySelector('.backdrop')).toBeNull());

		putMock.mockRejectedValueOnce(new ApiError(422, 'PUT x', { status: 422, title: 'x', detail: 'select at most 500 tools' } as never));
		mount();
		await open();
		await fireEvent.click(selectRadio());
		await fireEvent.click(pickBoxes()[2]);
		await useSelection();
		await fireEvent.click(saveTools());
		expect((await screen.findByRole('alert')).textContent).toContain('select at most 500 tools');
		expect(screen.getByRole('button', { name: /Edit selection/ }).textContent).toContain('1 of 3 selected');
		expect(isOff(saveTools())).toBe(false);
	});

	it('is read-only without canManage: no Save, radios disabled, the selection can be viewed but not changed', async () => {
		getMock.mockResolvedValue(view({ all: false, selected: ['find_tasks'] }));
		mount({ canManage: false });
		await open();
		expect(screen.queryByRole('button', { name: /Save tools/ })).toBeNull();
		expect(isOff(allRadio())).toBe(true);
		expect(isOff(selectRadio())).toBe(true);
		await fireEvent.click(screen.getByRole('button', { name: /View selection/ }));
		expect(pickBoxes().every((b) => b.disabled)).toBe(true);
		expect(screen.queryByRole('button', { name: /Select all/ })).toBeNull();
		expect(screen.queryByRole('button', { name: /Use selection/ })).toBeNull();
	});
});

describe('the dialog from the project\'s server list (IMM-3631)', () => {
	const server = (over: Partial<McpServer> = {}): McpServer => ({
		id: SERVER,
		name: 'todoist',
		tier: 'project',
		url: 'https://ai.todoist.net/mcp',
		transport: 'http',
		auth_kind: 'none',
		oauth_callback: 'web',
		enabled: true,
		status: 'connected',
		status_detail: '',
		oauth_connected: false,
		client_secret_set: false,
		created_by: 'u1',
		updated_by: 'u1',
		created_at: '2026-11-23T00:00:00Z',
		updated_at: '2026-11-23T00:00:00Z',
		...over
	});

	it('every row has Tools in its menu, an inherited one too, and it opens the dialog for that server', async () => {
		vi.mocked(listMcpServers).mockResolvedValue([server(), server({ id: '22222222-2222-4222-8222-222222222222', name: 'wiki', tier: 'organization' })]);
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		const list = await screen.findByRole('list', { name: 'MCP servers' });
		await fireEvent.click(within(list).getByRole('button', { name: 'Actions for wiki' }));
		await fireEvent.click(await screen.findByRole('menuitem', { name: /Tools/ }));
		await waitFor(() => expect(getMock).toHaveBeenCalledWith(undefined, PROJECT, '22222222-2222-4222-8222-222222222222'));
		expect(await screen.findByRole('alertdialog', { name: 'Tools of wiki' })).toBeTruthy();
	});

	it('a server whose tools cannot be listed turns Unreachable in the list, with no count', async () => {
		vi.mocked(listMcpServers).mockResolvedValue([server()]);
		getMock.mockResolvedValue({ all: true, selected: [], tools_error: 'connection refused' });
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		const list = await screen.findByRole('list', { name: 'MCP servers' });
		await waitFor(() => expect(within(list).getByText('Unreachable')).toBeTruthy());
		expect(within(list).queryByTestId('mcp-tool-count')).toBeNull();
	});

	it('shows each row\'s tool count from one listing per row, and 0 tools in the warning style', async () => {
		const other = '22222222-2222-4222-8222-222222222222';
		vi.mocked(listMcpServers).mockResolvedValue([server(), server({ id: other, name: 'wiki', tier: 'organization' })]);
		getMock.mockImplementation(async (_c, _p, id) => (id === other ? view({ tools: [] }) : view()));
		render(ProjectMcpServers, { projectID: PROJECT, canManage: true });
		const list = await screen.findByRole('list', { name: 'MCP servers' });
		await waitFor(() => expect(within(list).getAllByTestId('mcp-tool-count')).toHaveLength(2));
		const [a, b] = within(list).getAllByTestId('mcp-tool-count');
		expect(a.textContent?.replace(/\s+/g, ' ').trim()).toBe('3 tools');
		expect(b.textContent?.replace(/\s+/g, ' ').trim()).toBe('0 tools');
		expect(b.classList.contains('zero')).toBe(true);
		expect(a.classList.contains('zero')).toBe(false);
		expect(getMock).toHaveBeenCalledTimes(2);
	});
});

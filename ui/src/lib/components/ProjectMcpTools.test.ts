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
const allSwitch = () => screen.getByRole('switch', { name: /All tools/ });

describe('the tools dialog (IMM-2870, IMM-3631)', () => {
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

	it('starts on All tools with the tool list shown read-only and included, and Save is off until something changes', async () => {
		mount();
		await open();
		expect(isChecked(allSwitch())).toBe(true);
		const boxes = within(screen.getByRole('list', { name: 'Tools' })).getAllByRole('checkbox') as HTMLInputElement[];
		expect(boxes.map((b) => [b.checked, b.disabled])).toEqual([[true, true], [true, true], [true, true]]);
		expect(onreach).toHaveBeenCalledWith(undefined, 3);
		expect(isOff(screen.getByRole('button', { name: /Save tools/ }))).toBe(true);
	});

	it('unticking All tools lists the server\'s tools, unticked, and Save needs at least one', async () => {
		mount();
		await open();
		await fireEvent.click(allSwitch());
		const list = screen.getByRole('list', { name: 'Tools' });
		const boxes = within(list).getAllByRole('checkbox');
		expect(boxes.map((b) => (b as HTMLInputElement).checked)).toEqual([false, false, false]);
		expect(within(list).getByText('Add tasks')).toBeTruthy();
		expect(screen.getByText(/Tick at least one tool/)).toBeTruthy();
		expect(isOff(screen.getByRole('button', { name: /Save tools/ }))).toBe(true);
		await fireEvent.click(boxes[0]);
		expect(isOff(screen.getByRole('button', { name: /Save tools/ }))).toBe(false);
	});

	it('says so when the server returned no tools', async () => {
		getMock.mockResolvedValue(view({ tools: [] }));
		mount();
		await open();
		expect(screen.getByText('The server returned no tools.')).toBeTruthy();
		expect(onreach).toHaveBeenCalledWith(undefined, 0);
	});

	it('makes the list editable when All tools is turned off', async () => {
		mount();
		await open();
		await fireEvent.click(allSwitch());
		const boxes = within(screen.getByRole('list', { name: 'Tools' })).getAllByRole('checkbox') as HTMLInputElement[];
		expect(boxes.every((b) => !b.disabled && !b.checked)).toBe(true);
	});

	it('saves exactly the ticked names and closes', async () => {
		mount();
		await open();
		await fireEvent.click(allSwitch());
		const boxes = within(screen.getByRole('list', { name: 'Tools' })).getAllByRole('checkbox');
		await fireEvent.click(boxes[0]);
		await fireEvent.click(boxes[1]);
		await fireEvent.click(screen.getByRole('button', { name: /Save tools/ }));
		await waitFor(() => expect(putMock).toHaveBeenCalledWith(undefined, PROJECT, SERVER, ['add_tasks', 'find_tasks']));
		// Saved: the dialog closes.
		await waitFor(() => expect(onclose).toHaveBeenCalled());
	});

	it('All tools clears the choice (null)', async () => {
		getMock.mockResolvedValue(view({ all: false, selected: ['find_tasks'] }));
		mount();
		await open();
		await fireEvent.click(allSwitch());
		await fireEvent.click(screen.getByRole('button', { name: /Save tools/ }));
		await waitFor(() => expect(putMock).toHaveBeenCalledWith(undefined, PROJECT, SERVER, null));
		await waitFor(() => expect(onclose).toHaveBeenCalled());
	});

	it('shows a saved choice ticked, and a saved name the server no longer lists, which can be removed', async () => {
		getMock.mockResolvedValue(view({ all: false, selected: ['find_tasks', 'gone_tool'] }));
		mount();
		await open();
		const list = screen.getByRole('list', { name: 'Tools' });
		const boxes = within(list).getAllByRole('checkbox') as HTMLInputElement[];
		expect(boxes.map((b) => b.checked)).toEqual([false, true, false, true]);
		expect(within(list).getByText('gone_tool')).toBeTruthy();
		expect(within(list).getByText(/does not list this tool now/)).toBeTruthy();
		await fireEvent.click(boxes[3]);
		await fireEvent.click(screen.getByRole('button', { name: /Save tools/ }));
		await waitFor(() => expect(putMock).toHaveBeenCalledWith(undefined, PROJECT, SERVER, ['find_tasks']));
	});

	it('says Unreachable with the error when the tools could not be listed, tells the list, and keeps the choice', async () => {
		getMock.mockResolvedValue({ all: false, selected: ['find_tasks'], tools_error: 'the server needs to be connected first' });
		mount();
		await open();
		expect(screen.getByRole('alert').textContent).toMatch(/Unreachable.*the server needs to be connected first/);
		expect(onreach).toHaveBeenCalledWith('the server needs to be connected first', 0);
		// The saved name is still shown, so it can be kept or removed.
		expect(within(screen.getByRole('list', { name: 'Tools' })).getByText('find_tasks')).toBeTruthy();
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
		await fireEvent.click(allSwitch());
		await fireEvent.click(within(screen.getByRole('list', { name: 'Tools' })).getAllByRole('checkbox')[2]);
		await fireEvent.click(screen.getByRole('button', { name: /Save tools/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('select at most 500 tools');
		expect((within(screen.getByRole('list', { name: 'Tools' })).getAllByRole('checkbox')[2] as HTMLInputElement).checked).toBe(true);
		expect(isOff(screen.getByRole('button', { name: /Save tools/ }))).toBe(false);
	});

	it('is read-only without canManage: no Save, every box disabled', async () => {
		getMock.mockResolvedValue(view({ all: false, selected: ['find_tasks'] }));
		mount({ canManage: false });
		await open();
		expect(screen.queryByRole('button', { name: /Save tools/ })).toBeNull();
		const boxes = [...screen.getAllByRole('checkbox'), ...screen.getAllByRole('switch')] as HTMLInputElement[];
		expect(boxes.length).toBeGreaterThan(1);
		expect(boxes.every((b) => b.disabled)).toBe(true);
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

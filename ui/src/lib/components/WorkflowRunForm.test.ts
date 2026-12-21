import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { ApiError, getProjectPermissionMode, type PermissionDefault } from '$lib/api';
import { workflowRunsRegistry, type ProjectWorkflow, type WorkflowRunDetail, type WorkflowRunsRegistry } from '$lib/api/workflowRuns';
import WorkflowRunForm from './WorkflowRunForm.svelte';

// IMM-3236: the run form's Permission mode choice.
vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, getProjectPermissionMode: vi.fn() };
});
vi.mock('$lib/api/workflowRuns', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, workflowRunsRegistry: vi.fn() };
});

const runs = { start: vi.fn() };
const readDefault = vi.mocked(getProjectPermissionMode);
const workflow: ProjectWorkflow = { id: 'w-1', name: 'Issue flow', description: '', inputs: [] };
const started = { id: 'r-1', status: 'pending' } as WorkflowRunDetail;
const projectDefault = (mode: PermissionDefault['mode']): PermissionDefault =>
	({ mode, source: 'project', ownMode: mode, inheritedMode: 'ask', inheritedSource: 'default' }) as PermissionDefault;

function show(o: { canReadMode?: boolean; canChooseMode?: boolean } = {}) {
	const onstarted = vi.fn();
	render(WorkflowRunForm, { props: { projectID: 'p-1', workflow, onstarted, oncancel: vi.fn(), ...o } });
	return { onstarted };
}

const select = () => screen.getByLabelText('Permission mode') as HTMLSelectElement;
const options = () => [...select().options].map((o) => ({ value: o.value, text: o.textContent, disabled: o.disabled }));

describe('the run form’s Permission mode (IMM-3236)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(workflowRunsRegistry).mockReturnValue(runs as unknown as WorkflowRunsRegistry);
		runs.start.mockResolvedValue(started);
		readDefault.mockResolvedValue(projectDefault('accept_edits'));
	});

	it('offers the project default, named when it can be read, then Ask, Auto-accept edits and Auto', async () => {
		show({ canReadMode: true, canChooseMode: true });
		await waitFor(() => expect(options()[0].text).toBe('Project default (Auto-accept edits)'));
		expect(readDefault).toHaveBeenCalledWith(undefined, 'p-1');
		expect(select().value).toBe('');
		expect(options()).toEqual([
			{ value: '', text: 'Project default (Auto-accept edits)', disabled: false },
			{ value: 'ask', text: 'Ask: every tool call waits for a person', disabled: false },
			{ value: 'accept_edits', text: 'Auto-accept edits: file edits in the working directory run without a prompt', disabled: false },
			{ value: 'auto', text: 'Auto: every tool call is allowed at once', disabled: false }
		]);
	});

	it('says just "Project default" when the default may not be read, without asking for it', async () => {
		show({ canChooseMode: true });
		expect(options()[0].text).toBe('Project default');
		expect(readDefault).not.toHaveBeenCalled();
	});

	it('says just "Project default" when reading it fails', async () => {
		readDefault.mockRejectedValue(new ApiError(403, 'GET'));
		show({ canReadMode: true, canChooseMode: true });
		await waitFor(() => expect(readDefault).toHaveBeenCalled());
		expect(options()[0].text).toBe('Project default');
	});

	it('disables Auto-accept edits and Auto, with the reason, without the right to add always-allow rules', () => {
		show();
		const [, ask, edits, auto] = options();
		expect(ask.disabled).toBe(false);
		expect(edits).toEqual({ value: 'accept_edits', text: 'Auto-accept edits (Needs the right to add always-allow rules)', disabled: true });
		expect(auto).toEqual({ value: 'auto', text: 'Auto (Needs the right to add always-allow rules)', disabled: true });
		expect(screen.getByTestId('run-mode-says').textContent).toContain('needs the right to add always-allow rules in this project');
	});

	it('sends no permission_mode on the project default', async () => {
		show({ canReadMode: true, canChooseMode: true });
		await fireEvent.click(screen.getByRole('button', { name: 'Start run' }));
		await waitFor(() => expect(runs.start).toHaveBeenCalledWith('w-1', {}));
		expect(runs.start.mock.calls[0]).toHaveLength(2);
	});

	it('sends the mode picked, Ask included', async () => {
		const { onstarted } = show({ canChooseMode: true });
		await fireEvent.change(select(), { target: { value: 'auto' } });
		await waitFor(() => expect(screen.getByTestId('run-mode-says').textContent).toContain('with no prompt'));
		await fireEvent.click(screen.getByRole('button', { name: 'Start run' }));
		await waitFor(() => expect(runs.start).toHaveBeenCalledWith('w-1', {}, { permissionMode: 'auto' }));
		expect(onstarted).toHaveBeenCalledWith(started);
		runs.start.mockClear();
		await fireEvent.change(select(), { target: { value: 'ask' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Start run' }));
		await waitFor(() => expect(runs.start).toHaveBeenCalledWith('w-1', {}, { permissionMode: 'ask' }));
	});

	it('shows a 403 in the server’s words', async () => {
		const why = 'starting a workflow run in Auto or Auto-accept edits needs PermissionRules: Create in the project, as turning that mode on for a session does';
		runs.start.mockRejectedValue(new ApiError(403, 'POST', { detail: why } as ConstructorParameters<typeof ApiError>[2]));
		const { onstarted } = show({ canChooseMode: true });
		await fireEvent.change(select(), { target: { value: 'accept_edits' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Start run' }));
		expect((await screen.findByRole('alert')).textContent).toBe(`That run was not started: ${why}`);
		expect(onstarted).not.toHaveBeenCalled();
	});

	it('keeps the plain words for a 403 with no reason', async () => {
		runs.start.mockRejectedValue(new ApiError(403, 'POST'));
		show();
		await fireEvent.click(screen.getByRole('button', { name: 'Start run' }));
		expect((await screen.findByRole('alert')).textContent).toBe('You do not have permission to start workflow runs in this project.');
	});
});

// IMM-3528: a control for each input type, prefilled with the default; errors inline.
describe('the run form’s typed inputs (IMM-3528)', () => {
	const typedFlow: ProjectWorkflow = {
		id: 'w-2',
		name: 'Epic flow',
		description: '',
		inputs: [
			{ name: 'agent', label: 'Agent', required: true, description: '', type: 'choice', options: ['same', 'opus', 'sonnet'], default: 'sonnet' },
			{ name: 'passes', label: 'Max passes', required: true, description: 'How many rounds', type: 'number', min: 1, max: 5, integer: true, default: '3' },
			{ name: 'dry', label: 'Dry run', required: false, description: '', type: 'yes_no' },
			{ name: 'note', label: 'Note', required: false, description: '' }
		]
	};
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(workflowRunsRegistry).mockReturnValue(runs as unknown as WorkflowRunsRegistry);
		runs.start.mockResolvedValue(started);
	});
	const showTyped = () => {
		render(WorkflowRunForm, { props: { projectID: 'p-1', workflow: typedFlow, onstarted: vi.fn(), oncancel: vi.fn(), requireInputs: true } });
	};
	const startButton = () => screen.getByRole('button', { name: 'Start run' }) as HTMLButtonElement;

	it('draws a select, a number field and a checkbox, prefilled with the defaults', () => {
		showTyped();
		const agent = screen.getByLabelText(/Agent/) as HTMLSelectElement;
		expect(agent.tagName).toBe('SELECT');
		expect(agent.value).toBe('sonnet');
		expect([...agent.options].map((o) => o.value)).toEqual(['same', 'opus', 'sonnet']);
		const passes = screen.getByLabelText(/Max passes/) as HTMLInputElement;
		expect(passes.type).toBe('number');
		expect(passes.value).toBe('3');
		expect(passes.min).toBe('1');
		expect(passes.max).toBe('5');
		expect((screen.getByRole('checkbox', { name: 'Dry run' }) as HTMLInputElement).checked).toBe(false);
		expect((screen.getByLabelText('Note') as HTMLInputElement).type).toBe('text');
		expect(startButton().disabled).toBe(false);
	});

	it('sends the defaults and what was changed, as text', async () => {
		showTyped();
		await fireEvent.change(screen.getByLabelText(/Agent/), { target: { value: 'opus' } });
		await fireEvent.click(screen.getByRole('checkbox', { name: 'Dry run' }));
		await fireEvent.click(startButton());
		await waitFor(() => expect(runs.start).toHaveBeenCalledWith('w-2', { agent: 'opus', passes: '3', dry: 'true' }));
	});

	it('shows a number outside its range inline and will not start', async () => {
		showTyped();
		await fireEvent.input(screen.getByLabelText(/Max passes/), { target: { value: '9' } });
		expect((await screen.findByText('At most 5')).getAttribute('role')).toBe('alert');
		expect(startButton().disabled).toBe(true);
		await fireEvent.input(screen.getByLabelText(/Max passes/), { target: { value: '2.5' } });
		expect(await screen.findByText('Enter a whole number')).toBeTruthy();
		await fireEvent.input(screen.getByLabelText(/Max passes/), { target: { value: '4' } });
		await waitFor(() => expect(startButton().disabled).toBe(false));
	});

	it('shows the server’s refusal of one input beside it', async () => {
		runs.start.mockRejectedValue(new ApiError(422, 'POST', { detail: 'input "agent": "gpt" is not one of the options (same, opus, sonnet)' } as ConstructorParameters<typeof ApiError>[2]));
		showTyped();
		await fireEvent.click(startButton());
		expect((await screen.findAllByRole('alert')).map((a) => a.textContent)).toContain('"gpt" is not one of the options (same, opus, sonnet)');
	});
});

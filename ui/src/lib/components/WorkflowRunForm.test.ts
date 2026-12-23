import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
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

const openMode = async () => {
	const row = screen.getByRole('button', { name: /Permission mode/ });
	if (row.getAttribute('aria-expanded') !== 'true') await fireEvent.click(row);
};
const modeButtons = () => within(screen.getByRole('radiogroup', { name: 'Permission mode' })).getAllByRole('radio') as HTMLButtonElement[];
const modeRow = () => screen.getByRole('button', { name: /Permission mode/ }).textContent;
const pickMode = async (name: string) => {
	await openMode();
	await fireEvent.click(modeButtons().find((b) => b.textContent === name)!);
};

describe('the run form’s Permission mode (IMM-3236)', () => {
	beforeEach(() => {
		vi.clearAllMocks();
		vi.mocked(workflowRunsRegistry).mockReturnValue(runs as unknown as WorkflowRunsRegistry);
		runs.start.mockResolvedValue(started);
		readDefault.mockResolvedValue(projectDefault('accept_edits'));
	});

	it('shows the project default, named when it can be read, and offers Default, Ask, Accept edits and Auto', async () => {
		show({ canReadMode: true, canChooseMode: true });
		await waitFor(() => expect(modeRow()).toContain('Project default (Auto-accept edits)'));
		expect(readDefault).toHaveBeenCalledWith(undefined, 'p-1');
		await openMode();
		expect(modeButtons().map((b) => ({ text: b.textContent, on: b.getAttribute('aria-checked'), disabled: b.disabled }))).toEqual([
			{ text: 'Default', on: 'true', disabled: false },
			{ text: 'Ask', on: 'false', disabled: false },
			{ text: 'Accept edits', on: 'false', disabled: false },
			{ text: 'Auto', on: 'false', disabled: false }
		]);
	});

	it('says just "Project default" when the default may not be read, without asking for it', async () => {
		show({ canChooseMode: true });
		expect(modeRow()).toContain('Project default');
		expect(modeRow()).not.toContain('(');
		expect(readDefault).not.toHaveBeenCalled();
	});

	it('says just "Project default" when reading it fails', async () => {
		readDefault.mockRejectedValue(new ApiError(403, 'GET'));
		show({ canReadMode: true, canChooseMode: true });
		await waitFor(() => expect(readDefault).toHaveBeenCalled());
		expect(modeRow()).not.toContain('(');
	});

	it('disables Accept edits and Auto, with the reason, without the right to add always-allow rules', async () => {
		show();
		await openMode();
		const [, ask, edits, auto] = modeButtons();
		expect(ask.disabled).toBe(false);
		expect(edits.disabled).toBe(true);
		expect(edits.title).toBe('Needs the right to add always-allow rules');
		expect(auto.disabled).toBe(true);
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
		await pickMode('Auto');
		await waitFor(() => expect(screen.getByTestId('run-mode-says').textContent).toContain('with no prompt'));
		await fireEvent.click(screen.getByRole('button', { name: 'Start run' }));
		await waitFor(() => expect(runs.start).toHaveBeenCalledWith('w-1', {}, { permissionMode: 'auto' }));
		expect(onstarted).toHaveBeenCalledWith(started);
		runs.start.mockClear();
		await pickMode('Ask');
		await fireEvent.click(screen.getByRole('button', { name: 'Start run' }));
		await waitFor(() => expect(runs.start).toHaveBeenCalledWith('w-1', {}, { permissionMode: 'ask' }));
	});

	it('shows a 403 in the server’s words', async () => {
		const why = 'starting a workflow run in Auto or Auto-accept edits needs PermissionRules: Create in the project, as turning that mode on for a session does';
		runs.start.mockRejectedValue(new ApiError(403, 'POST', { detail: why } as ConstructorParameters<typeof ApiError>[2]));
		const { onstarted } = show({ canChooseMode: true });
		await pickMode('Accept edits');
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
			{ name: 'must', label: 'Must say', required: true, description: 'Say it' },
			{ name: 'agent', label: 'Agent', required: true, description: '', type: 'choice', options: ['same', 'opus', 'sonnet'], default: 'sonnet' },
			{ name: 'passes', label: 'Max passes', required: true, description: 'How many rounds', type: 'number', min: 1, max: 5, integer: true, default: '3' },
			{ name: 'dry', label: 'Dry run', required: false, description: '', type: 'yes_no' },
			{ name: 'note', label: 'Note', required: false, description: '' },
			{ name: 'pace', label: 'Pace', required: false, description: '', type: 'choice', options: ['a', 'b', 'c', 'd', 'e'] }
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

	const row = (name: RegExp) => screen.getByRole('button', { name });
	const open = (name: RegExp) => fireEvent.click(row(name));

	it('lists a required input without a default as a field, first and focused, and the rest as rows', () => {
		showTyped();
		const note = screen.getByLabelText(/Must say/) as HTMLInputElement;
		expect(note.type).toBe('text');
		expect(document.activeElement).toBe(note);
		expect(screen.getByText('(required)')).toBeTruthy();
		const rows = within(screen.getByRole('list', { name: 'Options' })).getAllByRole('button');
		expect(rows.map((r) => r.querySelector('.rl')?.textContent)).toEqual(['Agent', 'Max passes', 'Dry run', 'Note', 'Pace', 'Permission mode']);
		expect(startButton().disabled).toBe(true);
	});

	it('shows a default muted and a changed value bold, and Reset puts it back', async () => {
		showTyped();
		await fireEvent.input(screen.getByLabelText(/Must say/), { target: { value: 'hi' } });
		const agentValue = () => row(/^Agent/).querySelector('.rv') as HTMLElement;
		expect(agentValue().textContent).toBe('sonnet');
		expect(agentValue().classList.contains('changed')).toBe(false);
		const reset = screen.getByRole('button', { name: 'Reset to defaults' }) as HTMLButtonElement;
		expect(reset.disabled).toBe(true);
		await open(/^Agent/);
		await fireEvent.click(screen.getByRole('radio', { name: 'opus' }));
		expect(agentValue().textContent).toBe('opus');
		expect(agentValue().classList.contains('changed')).toBe(true);
		expect(reset.disabled).toBe(false);
		await fireEvent.click(reset);
		expect(agentValue().textContent).toBe('sonnet');
		expect(agentValue().classList.contains('changed')).toBe(false);
	});

	it('opens one row at a time, with its description under the control', async () => {
		showTyped();
		await open(/^Max passes/);
		expect(row(/^Max passes/).getAttribute('aria-expanded')).toBe('true');
		expect(screen.getByText('How many rounds')).toBeTruthy();
		await open(/^Dry run/);
		expect(row(/^Max passes/).getAttribute('aria-expanded')).toBe('false');
		expect(row(/^Dry run/).getAttribute('aria-expanded')).toBe('true');
		expect(screen.queryByText('How many rounds')).toBeNull();
		await open(/^Dry run/);
		expect(row(/^Dry run/).getAttribute('aria-expanded')).toBe('false');
	});

	it('opens segments for up to four options, a select for more, a stepper, a switch and a text field', async () => {
		showTyped();
		await open(/^Agent/);
		expect(within(screen.getByRole('radiogroup', { name: 'Agent' })).getAllByRole('radio').map((r) => r.textContent)).toEqual(['same', 'opus', 'sonnet']);
		await open(/^Pace/);
		const pace = screen.getByLabelText('Pace') as HTMLSelectElement;
		expect(pace.tagName).toBe('SELECT');
		expect([...pace.options].map((o) => o.value)).toEqual(['', 'a', 'b', 'c', 'd', 'e']);
		await open(/^Max passes/);
		const passes = screen.getByLabelText('Max passes') as HTMLInputElement;
		expect([passes.type, passes.value, passes.min, passes.max]).toEqual(['number', '3', '1', '5']);
		await fireEvent.click(screen.getByRole('button', { name: 'Increase Max passes' }));
		expect(passes.value).toBe('4');
		await fireEvent.click(screen.getByRole('button', { name: 'Increase Max passes' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Increase Max passes' }));
		expect(passes.value).toBe('5');
		await fireEvent.click(screen.getByRole('button', { name: 'Decrease Max passes' }));
		expect(passes.value).toBe('4');
		await open(/^Dry run/);
		const sw = screen.getByRole('switch', { name: 'Dry run' });
		expect(sw.getAttribute('aria-checked')).toBe('false');
		await fireEvent.click(sw);
		expect(sw.getAttribute('aria-checked')).toBe('true');
		expect(row(/^Dry run/).textContent).toContain('yes');
		await open(/^Note/);
		expect((screen.getByLabelText('Note') as HTMLInputElement).type).toBe('text');
	});

	it('sends the defaults and what was changed, as text', async () => {
		showTyped();
		await fireEvent.input(screen.getByLabelText(/Must say/), { target: { value: 'hi' } });
		await open(/^Agent/);
		await fireEvent.click(screen.getByRole('radio', { name: 'opus' }));
		await open(/^Dry run/);
		await fireEvent.click(screen.getByRole('switch', { name: 'Dry run' }));
		await fireEvent.click(startButton());
		await waitFor(() => expect(runs.start).toHaveBeenCalledWith('w-2', { must: 'hi', agent: 'opus', passes: '3', dry: 'true' }));
	});

	it('shows a number outside its range under its row and will not start', async () => {
		showTyped();
		await fireEvent.input(screen.getByLabelText(/Must say/), { target: { value: 'hi' } });
		await open(/^Max passes/);
		await fireEvent.input(screen.getByLabelText('Max passes'), { target: { value: '9' } });
		expect((await screen.findByText('At most 5')).getAttribute('role')).toBe('alert');
		expect(startButton().disabled).toBe(true);
		await fireEvent.input(screen.getByLabelText('Max passes'), { target: { value: '2.5' } });
		expect(await screen.findByText('Enter a whole number')).toBeTruthy();
		await fireEvent.input(screen.getByLabelText('Max passes'), { target: { value: '4' } });
		await waitFor(() => expect(startButton().disabled).toBe(false));
	});

	it('shows the server’s refusal of one input beside it', async () => {
		runs.start.mockRejectedValue(new ApiError(422, 'POST', { detail: 'input "agent": "gpt" is not one of the options (same, opus, sonnet)' } as ConstructorParameters<typeof ApiError>[2]));
		showTyped();
		await fireEvent.input(screen.getByLabelText(/Must say/), { target: { value: 'hi' } });
		await fireEvent.click(startButton());
		expect((await screen.findAllByRole('alert')).map((a) => a.textContent)).toContain('"gpt" is not one of the options (same, opus, sonnet)');
	});
});

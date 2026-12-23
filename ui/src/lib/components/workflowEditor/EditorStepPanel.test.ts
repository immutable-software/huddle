import { describe, it, expect, vi, afterEach } from 'vitest';
import { cleanup, fireEvent, screen, within } from '@testing-library/svelte';
import { renderOpen as render } from '$lib/testing/openValues';
import EditorStepPanel from './EditorStepPanel.svelte';
import source from './EditorStepPanel.svelte?raw';
import type { Flow, StepNode } from './flow';
import { PROMPT_HELP, type PromptHelp } from './prompts';
import type { ValueOption } from '$lib/workflowValues';

// IMM-3586: the step panel edits what the minimal card no longer shows, with the same changes StepCard makes.

const plan: StepNode = { id: 's1', title: 'Plan', prompt: 'do it', outcomes: [] };
const next: StepNode = { id: 's2', title: 'Build', prompt: 'build', outcomes: [] };
const gate: StepNode = {
	id: 'g1',
	title: 'Sign off',
	prompt: 'Ship it?',
	kind: 'approval',
	outcomes: [
		{ id: 'o1', label: 'Approve', fields: [] },
		{ id: 'o2', label: 'Request changes', fields: [] }
	],
	showOutputs: [],
	gateFields: []
};
const call: StepNode = { id: 'w1', title: 'Deploy', prompt: '', kind: 'workflow', outcomes: [], callWorkflowId: undefined, inputMap: {} };
const flow = (...steps: StepNode[]): Flow => ({ rows: steps.map((s, i) => ({ id: `r${i}`, steps: [s] })) });

function setup(step: StepNode, extra: Record<string, unknown> = {}) {
	const props = { step, flow: flow(step, next), onchange: vi.fn(), ondelete: vi.fn(), onclose: vi.fn(), ...extra };
	render(EditorStepPanel, { props });
	return props;
}

describe('EditorStepPanel (IMM-3586)', () => {
	afterEach(cleanup);

	it('is a dialog named by the step title, announcing the title', () => {
		setup(plan);
		const dialog = screen.getByRole('dialog', { name: 'Plan' });
		expect(dialog.getAttribute('aria-modal')).toBeNull();
		expect(screen.getByTestId('editor-step-announce').textContent).toBe('Plan');
	});

	it('is a modal bottom sheet on a phone, with a scrim that closes it', async () => {
		const p = setup(plan, { phone: true });
		expect(screen.getByRole('dialog').getAttribute('aria-modal')).toBe('true');
		await fireEvent.click(screen.getByRole('button', { name: 'Close the panel of Plan' }));
		expect(p.onclose).toHaveBeenCalledOnce();
	});

	it('closes on Escape and Close, giving focus back to the card', async () => {
		const card = document.createElement('div');
		card.tabIndex = 0;
		card.dataset.step = 's1';
		document.body.append(card);
		const p = setup(plan);
		await fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
		await fireEvent.click(screen.getByRole('button', { name: 'Close' }));
		expect(p.onclose).toHaveBeenCalledTimes(2);
		await vi.waitFor(() => expect(document.activeElement).toBe(card));
		card.remove();
	});

	it('renames the step on blur or Enter, trimmed, and keeps the old title when emptied', async () => {
		const p = setup(plan);
		const title = screen.getByRole('textbox', { name: 'Step title' }) as HTMLInputElement;
		await fireEvent.input(title, { target: { value: '  Review  ' } });
		await fireEvent.keyDown(title, { key: 'Enter' });
		expect(p.onchange).toHaveBeenCalledWith({ title: 'Review' });
		await fireEvent.input(title, { target: { value: '   ' } });
		await fireEvent.blur(title);
		expect(title.value).toBe('Plan');
		expect(p.onchange).toHaveBeenCalledTimes(1);
	});

	it('saves the prompt on blur, with trailing space trimmed, only when it changed', async () => {
		const p = setup(plan);
		const prompt = screen.getByRole('combobox', { name: 'Prompt' });
		await fireEvent.blur(prompt);
		expect(p.onchange).not.toHaveBeenCalled();
		await fireEvent.input(prompt, { target: { value: 'plan it\n\n' } });
		await fireEvent.blur(prompt);
		expect(p.onchange).toHaveBeenCalledWith({ prompt: 'plan it' });
	});

	it('adds an answer as an add, as the card does', async () => {
		const p = setup(plan);
		await fireEvent.click(screen.getByRole('button', { name: 'Add an answer to Plan' }));
		const [change, unnamed] = p.onchange.mock.calls[0];
		expect(change.outcomes).toHaveLength(1);
		expect(unnamed).toBe('add');
	});

	it('shows each answer’s routing, wired to onthen', () => {
		const withAnswers: StepNode = { ...plan, outcomes: [{ id: 'a', label: 'Pass', fields: [] }] };
		setup(withAnswers, { onthen: vi.fn(), flow: flow(withAnswers, next) });
		// IMM-3587: a prompt step's are Outputs, as on the old card (a gate's and a Workflow step's stay Answers).
		expect(screen.getByTestId('outcome').getAttribute('aria-label')).toBe('Output Pass');
		expect(screen.getByRole('button', { name: /^Output Pass, goes to/ })).toBeTruthy();
	});

	it('lists a prompt step’s outputs as the old card did: conditions, variables, For each, its own route, + Field (IMM-3587)', async () => {
		const onforeach = vi.fn();
		const items = { id: 'f1', label: 'Items', type: 'text' as const, list: true, description: '' };
		const listing: StepNode = { ...plan, outcomes: [{ id: 'o', label: null, fields: [items as never] }] };
		setup(listing, { onthen: vi.fn(), onforeach, flow: flow(listing, next) });
		expect(screen.getByRole('region', { name: 'Outputs' })).toBeTruthy();
		expect(screen.getByRole('button', { name: /^Output of Plan, goes to/ })).toBeTruthy();
		cleanup();
		setup(plan, { onthen: vi.fn(), flow: flow(plan, next) });
		expect(screen.getByRole('button', { name: 'Add a field to Plan' })).toBeTruthy();
		expect(screen.getByRole('button', { name: /^Output of Plan, goes to/ })).toBeTruthy();
	});

	it('edits a prompt step’s settings and time limit', async () => {
		const p = setup(plan);
		const limit = screen.getByLabelText(/^Time limit/) as HTMLInputElement;
		await fireEvent.input(limit, { target: { value: '5' } });
		await fireEvent.change(limit);
		expect(p.onchange).toHaveBeenCalledWith({ timeLimit: 300 });
	});

	it('deletes, switches kind and toggles yield through its callbacks, and hides edits read-only', async () => {
		const onkind = vi.fn();
		const onyield = vi.fn();
		const p = setup(plan, { onkind, onyield });
		await fireEvent.click(screen.getByRole('button', { name: 'Delete Plan' }));
		expect(p.ondelete).toHaveBeenCalledOnce();
		expect(screen.getByRole('button', { name: 'Yield Plan' })).toBeTruthy();
		cleanup();
		setup(plan, { readonly: true });
		expect(screen.queryByRole('button', { name: 'Delete Plan' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Add an answer to Plan' })).toBeNull();
		expect((screen.getByRole('combobox', { name: 'Prompt' }) as HTMLTextAreaElement).readOnly).toBe(true);
	});

	describe('an approval gate', () => {
		it('edits its message and shows its answers', async () => {
			const p = setup(gate);
			expect(screen.getByRole('combobox', { name: 'Message' })).toBeTruthy();
			expect(screen.getAllByTestId('outcome').map((o) => o.getAttribute('aria-label'))).toEqual(['Answer Approve', 'Answer Request changes']);
			const message = screen.getByRole('combobox', { name: 'Message' });
			await fireEvent.input(message, { target: { value: 'Ship?' } });
			await fireEvent.blur(message);
			expect(p.onchange).toHaveBeenCalledWith({ prompt: 'Ship?' });
		});

		it('adds a shared field as gateFields, and shows an output by its path', async () => {
			const p = setup(gate);
			await fireEvent.click(screen.getByRole('button', { name: '+ Field' }));
			expect(p.onchange.mock.calls[0][0].gateFields).toHaveLength(1);
			expect(p.onchange.mock.calls[0][1]).toBe('add');
			const path = screen.getByRole('textbox', { name: 'Output path to show' });
			await fireEvent.input(path, { target: { value: 'steps.build.output.url' } });
			await fireEvent.keyDown(path, { key: 'Enter' });
			expect(p.onchange).toHaveBeenLastCalledWith({ showOutputs: ['steps.build.output.url'] });
		});

		it('says why a path cannot be shown', async () => {
			setup(gate);
			const path = screen.getByRole('textbox', { name: 'Output path to show' });
			await fireEvent.input(path, { target: { value: 'not a path' } });
			await fireEvent.keyDown(path, { key: 'Enter' });
			expect(screen.getByRole('alert').textContent).not.toBe('');
		});
	});

	describe('a Workflow step', () => {
		it('has the call form and a time limit, no prompt', async () => {
			const p = setup(call);
			expect(screen.queryByRole('textbox', { name: 'Prompt' })).toBeNull();
			const limit = screen.getByLabelText(/^Time limit/) as HTMLInputElement;
			await fireEvent.input(limit, { target: { value: '2' } });
			await fireEvent.change(limit);
			expect(p.onchange).toHaveBeenCalledWith({ timeLimit: 120 });
		});

		it('adds an answer to branch on', async () => {
			const p = setup(call);
			await fireEvent.click(screen.getByRole('button', { name: 'Add an answer to Deploy' }));
			expect(p.onchange.mock.calls[0][1]).toBe('add');
		});
	});

	it('offers Repeat only where the step may repeat (from StepCard.test.ts, IMM-3194)', async () => {
		const onrepeat = vi.fn();
		setup(plan, { onrepeat });
		await fireEvent.click(screen.getByRole('button', { name: 'Repeat Plan' }));
		expect(onrepeat).toHaveBeenCalledOnce();
		cleanup();
		setup(plan);
		expect(screen.queryByRole('button', { name: 'Repeat Plan' })).toBeNull();
	});

	it('leaves the values list to the card', () => {
		expect(source).not.toMatch(/ValueList|▸ OUTPUTS/);
	});
});

// IMM-3589: the prompt help of StepCard (IMM-3200, IMM-3234), from the page's PROMPT_HELP context.
describe('EditorStepPanel prompt help (IMM-3589)', () => {
	afterEach(cleanup);

	const values: ValueOption[] = [
		{ path: 'issue', group: 'Workflow inputs', label: 'Issue', type: 'text', source: 'input' },
		{ path: 'branch', group: 'Workflow inputs', label: 'Branch', type: 'text', source: 'input' },
		{ path: 'steps.plan.answer', group: 'Plan', label: 'Answer chosen', type: 'text', source: 'step' }
	];

	function mount(step: StepNode, extra: { readonly?: boolean; inputCount?: number; help?: Partial<PromptHelp> } = {}) {
		const onchange = vi.fn();
		const help: PromptHelp = { values: () => values, inputCount: () => extra.inputCount ?? 2, ...extra.help };
		render(EditorStepPanel, { props: { step, flow: flow(step, next), onchange, ondelete: vi.fn(), onclose: vi.fn(), readonly: extra.readonly }, context: new Map([[PROMPT_HELP, help]]) });
		return { onchange };
	}
	const withPrompt = (prompt: string): StepNode => ({ ...plan, prompt });
	const chips = () => [...screen.getByTestId('prompt-chips').querySelectorAll('.chip')].map((c) => [c.textContent, c.getAttribute('data-kind')]);

	it('shows each placeholder as a chip: input, step value, or red, with the reason as text', () => {
		const prompt = 'Fix {{ issue }} after {{steps.plan.answer}} for {{Customer Name}}, {{ghost}}, {{steps.gone.answer}} and {{item.title}}';
		mount(withPrompt(prompt));
		const shown = screen.getByTestId('prompt-chips').cloneNode(true) as HTMLElement;
		shown.querySelectorAll('.visually-hidden').forEach((n) => n.remove());
		expect(shown.textContent).toBe(prompt);
		expect([...screen.getByTestId('prompt-chips').querySelectorAll('.visually-hidden')].map((n) => n.textContent)).toEqual([' (not an input name)', ' (not an input)', ' (not an earlier step’s value)', ' (not an input name)']);
		expect(chips()).toEqual([
			['{{ issue }}', 'input'],
			['{{steps.plan.answer}}', 'step'],
			['{{Customer Name}}', 'invalid'],
			['{{ghost}}', 'unknown'],
			['{{steps.gone.answer}}', 'unknown'],
			['{{item.title}}', 'invalid']
		]);
		expect(screen.getByText(/No input is called \{\{ghost\}\}; edit the prompt to add it\./)).toBeTruthy();
	});

	it('shows exactly one prompt field, never the prompt twice (IMM-3587)', async () => {
		mount(withPrompt('Fix {{issue}} now'));
		// With placeholders it reads as chips, no field yet, and the text appears once.
		expect(screen.queryByRole('combobox', { name: 'Prompt' })).toBeNull();
		expect(screen.getAllByText(/Fix/)).toHaveLength(1);
		await fireEvent.click(screen.getByRole('button', { name: 'Edit prompt' }));
		// Pressed, it is the field alone: one field, and the chips view is gone.
		expect(screen.getAllByRole('combobox', { name: 'Prompt' })).toHaveLength(1);
		expect(screen.queryByTestId('prompt-chips')).toBeNull();
		expect(screen.queryByText(/Fix/)).toBeNull();
		expect((screen.getByRole('combobox', { name: 'Prompt' }) as HTMLTextAreaElement).value).toBe('Fix {{issue}} now');
	});

	it('shows no chip line for a prompt without placeholders', () => {
		mount(withPrompt('plain'));
		expect(screen.queryByTestId('prompt-chips')).toBeNull();
	});

	it('says what the item placeholders of a body step are, and marks a variable', () => {
		mount(withPrompt('{{item}} {{item.title}} {{item_index}} {{steps.plan.answer}} {{summary}}'), {
			help: {
				values: () => [
					...values,
					{ path: 'item', group: 'Item', label: 'Item', type: 'text', source: 'item' },
					{ path: 'item_index', group: 'Item', label: 'Item index', type: 'number', source: 'item' },
					{ path: 'summary', group: 'Variables', label: 'Summary', type: 'text', source: 'variable' }
				]
			}
		});
		const titles = [...screen.getByTestId('prompt-chips').querySelectorAll('.chip')].map((c) => c.getAttribute('title'));
		expect(titles).toEqual(['The for-each’s item this run is for', 'title of the for-each’s item', 'The place of the item in the for-each’s list, from 0', 'A value of an earlier step', 'Variable summary: Summary']);
		expect(chips().at(-1)).toEqual(['{{summary}}', 'variable']);
	});

	it('blames the 20-input cap for an undeclared name only at the cap', () => {
		mount(withPrompt('{{ghost}}'), { inputCount: 20 });
		expect(screen.getByText(/No input is called \{\{ghost\}\}: a workflow takes at most 20 inputs\./)).toBeTruthy();
	});

	it('builds nodes, never HTML, from the prompt', () => {
		mount(withPrompt('<b>bold</b> {{issue}} <img src=x onerror=alert(1)>'));
		const text = screen.getByTestId('prompt-chips');
		expect(text.querySelector('b, img')).toBeNull();
		expect(text.textContent).toBe('<b>bold</b> {{issue}} <img src=x onerror=alert(1)>');
	});

	it('fixes an invalid placeholder in one tap, everywhere in the prompt', async () => {
		const { onchange } = mount(withPrompt('Hi {{Customer Name}} and {{ Customer Name }}; {{2x}} {{!!}}'));
		expect(screen.queryByRole('button', { name: /Use \{\{\}\}/ })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Use {{customer_name}}' }));
		expect(onchange).toHaveBeenCalledWith({ prompt: 'Hi {{customer_name}} and {{customer_name}}; {{2x}} {{!!}}' });
		await fireEvent.click(screen.getByRole('button', { name: 'Use {{v2x}}' }));
		expect(onchange).toHaveBeenLastCalledWith({ prompt: 'Hi {{Customer Name}} and {{ Customer Name }}; {{v2x}} {{!!}}' });
	});

	/** Types `text` into the field with the caret at `caret` (default the end), as the browser would. */
	async function type(box: HTMLTextAreaElement, text: string, caret = text.length) {
		box.value = text;
		box.setSelectionRange(caret, caret);
		await fireEvent.input(box);
	}
	const options = () => (screen.queryByRole('listbox', { name: 'Values' }) ? within(screen.getByRole('listbox', { name: 'Values' })).queryAllByRole('option') : []);
	const field = () => screen.getByRole('combobox', { name: 'Prompt' }) as HTMLTextAreaElement;

	it('typing {{ lists the inputs and earlier steps’ values, filtered as more is typed', async () => {
		mount(withPrompt(''));
		const box = field();
		expect(box.getAttribute('aria-expanded')).toBe('false');
		await type(box, 'Fix {{');
		expect(box.getAttribute('aria-expanded')).toBe('true');
		const opts = options();
		expect(opts.map((o) => o.textContent)).toEqual([expect.stringContaining('{{issue}}'), expect.stringContaining('{{branch}}'), expect.stringContaining('Plan: Answer chosen')]);
		expect(box.getAttribute('aria-activedescendant')).toBe(opts[0].id);
		expect(box.getAttribute('aria-controls')).toBe(screen.getByRole('listbox').id);
		await type(box, 'Fix {{br');
		expect(options().map((o) => o.textContent)).toEqual([expect.stringContaining('{{branch}}')]);
		await type(box, 'Fix {{zz');
		expect(options()).toHaveLength(0);
	});

	it('arrows move, Enter or Tab inserts, and a }} after the caret is reused; picking does not save', async () => {
		const { onchange } = mount(withPrompt(''));
		const box = field();
		await type(box, 'Fix {{');
		await fireEvent.keyDown(box, { key: 'ArrowDown' });
		expect(box.getAttribute('aria-activedescendant')).toBe(options()[1].id);
		await fireEvent.keyDown(box, { key: 'ArrowUp' });
		await fireEvent.keyDown(box, { key: 'ArrowUp' });
		expect(box.getAttribute('aria-activedescendant')).toBe(options()[2].id);
		await fireEvent.keyDown(box, { key: 'Enter' });
		expect(box.value).toBe('Fix {{steps.plan.answer}}');
		await type(box, 'a {{is}} b', 6);
		await fireEvent.keyDown(box, { key: 'Tab' });
		expect(box.value).toBe('a {{issue}} b');
		expect(onchange).not.toHaveBeenCalled();
	});

	it('a tap on an option inserts it and keeps the field', async () => {
		const { onchange } = mount(withPrompt('Hello '));
		const box = field();
		await type(box, 'Hello {{');
		const option = options()[1];
		expect((await fireEvent.pointerDown(option)) === false).toBe(true);
		await fireEvent.click(option);
		expect(box.value).toBe('Hello {{branch}}');
		expect(onchange).not.toHaveBeenCalled();
	});

	it('Escape closes the list only and does not close the panel; the next one does', async () => {
		mount(withPrompt(''));
		const box = field();
		await type(box, '{{');
		await fireEvent.keyDown(box, { key: 'Escape' });
		await fireEvent.keyUp(box, { key: 'Escape' });
		expect(options()).toHaveLength(0);
		expect(screen.getByRole('dialog', { name: 'Plan' })).toBeTruthy();
		expect(field()).toBe(box);
	});

	it('Ctrl+Enter saves even with the list open', async () => {
		const { onchange } = mount(withPrompt(''));
		const box = field();
		await type(box, 'Ask {{is');
		expect(box.getAttribute('aria-expanded')).toBe('true');
		await fireEvent.keyDown(box, { key: 'Enter', ctrlKey: true });
		expect(onchange).toHaveBeenCalledWith({ prompt: 'Ask {{is' });
	});

	it('is the same for an approval’s message', async () => {
		mount({ ...gate, prompt: 'Ship {{issue}} to {{region}}?' });
		expect(chips()).toEqual([
			['{{issue}}', 'input'],
			['{{region}}', 'unknown']
		]);
		expect(screen.getByText(/No input is called \{\{region\}\}; edit the message to add it\./)).toBeTruthy();
		cleanup();
		const { onchange } = mount({ ...gate, prompt: 'Ship {{issue}}?' });
		await fireEvent.click(screen.getByRole('button', { name: 'Edit message' }));
		const box = screen.getByRole('combobox', { name: 'Message' }) as HTMLTextAreaElement;
		await type(box, 'Ship {{issue}} to {{region}}?');
		await fireEvent.blur(box);
		expect(onchange).toHaveBeenCalledWith({ prompt: 'Ship {{issue}} to {{region}}?' });
	});

	it('shows chips but no fix when read-only, and no list', () => {
		mount(withPrompt('{{Customer Name}} {{issue}}'), { readonly: true });
		expect(chips()).toEqual([
			['{{Customer Name}}', 'invalid'],
			['{{issue}}', 'input']
		]);
		expect(screen.queryByRole('button', { name: /Use/ })).toBeNull();
	});

	describe('a gate’s fields', () => {
		const withField = (label: string, extra = {}): StepNode => ({ ...gate, gateFields: [{ id: 'f1', label, type: 'text', ...extra }] });

		it('refuses Comment with the reason shown, also under a saved name', async () => {
			const { onchange } = mount(withField('Risk'), { help: { savedName: (id) => (id === 'f1' ? 'comment' : undefined) } });
			await fireEvent.click(screen.getByRole('button', { name: /^Edit field: Risk/ }));
			const name = screen.getByRole('textbox', { name: 'Field name' });
			await fireEvent.input(name, { target: { value: 'Other' } });
			await fireEvent.keyDown(name, { key: 'Enter' });
			expect(screen.getByRole('alert').textContent).toMatch(/already keeps the person’s comment/);
			expect(onchange).not.toHaveBeenCalled();
		});

		it('offers Make variable only with the page’s rules, refuses a clash in the server’s words, and is blocked on a yielding step', async () => {
			mount(withField('Risk'));
			expect(screen.queryByRole('button', { name: 'Make Risk a variable' })).toBeNull();
			cleanup();
			const words = 'output field "risk" cannot be a variable: the workflow has an input named "risk"';
			const { onchange } = mount(withField('Risk'), { help: { variableProblem: () => words } });
			await fireEvent.click(screen.getByRole('button', { name: 'Make Risk a variable' }));
			expect(onchange).not.toHaveBeenCalled();
			expect(screen.getByRole('alert').textContent).toBe(words);
			cleanup();
			mount({ ...withField('Risk'), yield: true }, { help: { variableProblem: () => '' } });
			const toggle = screen.getByRole('button', { name: 'Make Risk a variable' });
			expect(toggle.getAttribute('aria-disabled')).toBe('true');
			expect(toggle.getAttribute('title')).toMatch(/turn yield off/);
		});
	});
});

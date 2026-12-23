import { describe, it, expect, vi, afterEach } from 'vitest';
import { cleanup, fireEvent, screen, within } from '@testing-library/svelte';
import { openValues, renderOpen as render } from '$lib/testing/openValues';
import Outcomes from './Outcomes.svelte';
import source from './Outcomes.svelte?raw';
import valueSource from './ValueList.svelte?raw';
import type { Outcome, OutputFieldDraft, SubFieldDraft } from './flow';

// IMM-3245: the Yes/no and List of objects types, a list of objects' fields, and field descriptions, in the outputs.

/** IMM-3274: a draft's type as the tests write it: `list` is a list of text and `object_list` a list of objects. */
const typed = (type: OutputFieldDraft['type'] | 'list' | 'object_list'): Pick<OutputFieldDraft, 'type' | 'list'> => (type === 'list' ? { type: 'text', list: true } : type === 'object_list' ? { type: 'object', list: true } : { type });
const field = (id: string, label: string, type: OutputFieldDraft['type'] | 'list' | 'object_list' = 'text', extra: Partial<OutputFieldDraft> = {}): OutputFieldDraft => ({ id, label, ...typed(type), ...extra });
const sub = (id: string, label: string, type: SubFieldDraft['type'] = 'text', extra: Partial<SubFieldDraft> = {}): SubFieldDraft => ({ id, label, type, ...extra });
const implicit = (...fields: OutputFieldDraft[]): Outcome[] => [{ id: 'o0', label: null, fields }];
const fieldsOf = (o: Outcome[]) => o[0].fields;

/** Renders the outcomes with a parent that keeps what they change, as the graph does. */
function live(outcomes: Outcome[], extra: { readonly?: boolean } = {}) {
	const onchange = vi.fn();
	const view = render(Outcomes, { stepTitle: 'Review', outcomes, onchange, ...extra });
	onchange.mockImplementation((next: Outcome[]) => view.rerender({ stepTitle: 'Review', outcomes: next, onchange, ...extra }));
	return onchange;
}
const last = (onchange: ReturnType<typeof vi.fn>) => onchange.mock.lastCall![0] as Outcome[];

/** IMM-3558: picks a type (or List) from the menu a field's type word opens. */
async function pick(fieldName: string, choice: string) {
	await fireEvent.click(screen.getByRole('button', { name: new RegExp(`^Type of ${fieldName}: `) }));
	const menu = screen.getByRole('menu', { name: `Type of ${fieldName}` });
	await fireEvent.click(within(menu).getByRole(choice === 'List' ? 'menuitemcheckbox' : 'menuitemradio', { name: choice }));
}
const typeOf = (row: HTMLElement) => row.querySelector('.type')!.textContent;

describe('Yes/no and List of objects (IMM-3245)', () => {
	afterEach(cleanup);

	it('offers every type in the type menu, each shown in words', async () => {
		const onchange = live(implicit(field('a', 'Done')));
		await fireEvent.click(screen.getByRole('button', { name: 'Type of Done: Text' }));
		const menu = screen.getByRole('menu', { name: 'Type of Done' });
		expect([...menu.querySelectorAll('[role^="menuitem"]')].map((b) => b.textContent)).toEqual(['Text', 'Number', 'Yes/no', 'Object', 'List']);
		await fireEvent.click(within(menu).getByRole('menuitemradio', { name: 'Yes/no' }));
		expect(fieldsOf(last(onchange))).toEqual([field('a', 'Done', 'yes_no')]);
		const row = () => screen.getByTestId('output-field');
		expect(row().dataset.type).toBe('yes_no');
		expect(typeOf(row())).toBe('Yes/no');
		await pick('Done', 'Object');
		expect(fieldsOf(last(onchange))).toEqual([field('a', 'Done', 'object')]);
		expect(typeOf(row())).toBe('Object (0)');
		// IMM-3274: any type is a list or not: the toggle keeps the type, read as "List of".
		await pick('Done', 'List');
		expect(fieldsOf(last(onchange))).toEqual([field('a', 'Done', 'object_list')]);
		expect(typeOf(row())).toBe('List of Object (0)');
		await fireEvent.click(screen.getByRole('button', { name: /^Type of Done: / }));
		expect(screen.getByRole('menuitemcheckbox', { name: 'List' }).getAttribute('aria-checked')).toBe('true');
		await fireEvent.click(screen.getByRole('menuitemradio', { name: 'Text' }));
		expect(typeOf(row())).toBe('List of Text');
		await pick('Done', 'Number');
		expect(typeOf(row())).toBe('List of Number');
		await pick('Done', 'Yes/no');
		expect(typeOf(row())).toBe('List of Yes/no');
		await pick('Done', 'List');
		expect(fieldsOf(last(onchange))).toEqual([field('a', 'Done', 'yes_no')]);
	});

	it('an object reads "Object (n)", expanding its fields in place as indented rows; made one, it opens with none, saying why', async () => {
		live(implicit(field('a', 'Issues', 'object_list', { fields: [sub('s1', 'Id', 'number'), sub('s2', 'Title'), sub('s3', 'Urgent', 'yes_no')] })));
		expect(typeOf(screen.getByTestId('output-field'))).toBe('List of Object (3)');
		expect(screen.queryByTestId('sub-fields')).toBeNull();
		// IMM-3558: the ▸ drills in: the list swaps to the objects' fields.
		await fireEvent.click(screen.getByRole('button', { name: 'Open the fields of each Issues item: 3 fields' }));
		expect(screen.queryByTestId('output-field')).toBeNull();
		const subs = within(screen.getByRole('list', { name: 'Fields of each Issues item' }));
		expect(subs.getAllByTestId('sub-field').map((n) => n.dataset.type)).toEqual(['number', 'text', 'yes_no']);
		expect(subs.getAllByTestId('sub-field').map(typeOf)).toEqual(['Number', 'Text', 'Yes/no']);
		// The same compact rows: no select, no checkbox, no description.
		expect(screen.getByTestId('sub-fields').querySelector('select, input, textarea')).toBeNull();
		// Only text, number and yes/no (each may be a list): no object inside one.
		await fireEvent.click(subs.getByRole('button', { name: 'Type of Id: Number' }));
		expect(within(screen.getByRole('menu', { name: 'Type of Id' })).getAllByRole('menuitemradio').map((b) => b.textContent)).toEqual(['Text', 'Number', 'Yes/no']);
		await fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
		await fireEvent.click(screen.getByRole('button', { name: 'Back to outputs' }));
		expect(screen.queryByTestId('sub-fields')).toBeNull();
		expect(screen.getByTestId('output-field')).toBeTruthy();
		cleanup();

		live(implicit(field('a', 'Issues')));
		await pick('Issues', 'Object');
		await pick('Issues', 'List');
		const open = screen.getByRole('button', { name: /fields of each Issues item/ });
		expect(open.getAttribute('aria-label')).toBe('Open the fields of each Issues item: no fields');
		await fireEvent.click(open);
		expect(screen.getByTestId('sub-fields').textContent).toContain('An object needs at least one field.');
	});

	it('adds, renames, retypes and removes a field of the objects, each one change; a new one left unnamed is dropped', async () => {
		const onchange = live(implicit(field('a', 'Issues', 'object_list', { fields: [sub('s1', 'Id', 'number')] })));
		await fireEvent.click(screen.getByRole('button', { name: /^Open the fields of each Issues item/ }));
		// Add: a blank add, then the name, as one undo entry (IMM-3201).
		await fireEvent.click(screen.getByRole('button', { name: 'Add a field to each Issues item' }));
		expect(onchange.mock.lastCall![1]).toBe('add');
		let input = await screen.findByRole('textbox', { name: 'Name of a field of each Issues item' });
		expect(document.activeElement).toBe(input);
		await fireEvent.input(input, { target: { value: ' Title ' } });
		await fireEvent.keyDown(input, { key: 'Enter' });
		// IMM-3558: Enter adds it and opens another add row; Escape drops that one.
		await fireEvent.keyDown(await screen.findByRole('textbox', { name: 'Name of a field of each Issues item' }), { key: 'Escape' });
		const added = fieldsOf(last(onchange))[0].fields!;
		expect(added.map((x) => [x.label, x.type])).toEqual([
			['Id', 'number'],
			['Title', 'text']
		]);
		expect(onchange.mock.lastCall![1]).toBe('drop');
		// A name another field of the object has is refused in place.
		await fireEvent.click(screen.getByRole('button', { name: 'Edit field of each Issues item: Title' }));
		input = screen.getByRole('textbox', { name: 'Name of a field of each Issues item' });
		await fireEvent.input(input, { target: { value: 'id' } });
		const calls = onchange.mock.calls.length;
		await fireEvent.keyDown(input, { key: 'Enter' });
		expect(input.getAttribute('aria-invalid')).toBe('true');
		expect(onchange.mock.calls.length).toBe(calls);
		// Rename.
		await fireEvent.input(input, { target: { value: 'Summary' } });
		await fireEvent.keyDown(input, { key: 'Enter' });
		expect(fieldsOf(last(onchange))[0].fields!.map((x) => x.label)).toEqual(['Id', 'Summary']);
		// Retype.
		await pick('Summary', 'Yes/no');
		expect(fieldsOf(last(onchange))[0].fields!.map((x) => x.type)).toEqual(['number', 'yes_no']);
		// IMM-3274: and a field of the objects may be a list of its type.
		await pick('Summary', 'List');
		expect(fieldsOf(last(onchange))[0].fields!.map((x) => [x.type, x.list])).toEqual([['number', undefined], ['yes_no', true]]);
		expect(screen.getAllByTestId('sub-field').map((n) => n.dataset.list)).toEqual(['false', 'true']);
		expect(screen.getAllByTestId('sub-field').map(typeOf)).toEqual(['Number', 'List of Yes/no']);
		// Remove.
		await fireEvent.click(screen.getByRole('button', { name: 'Remove Id from each Issues item' }));
		expect(fieldsOf(last(onchange))[0].fields!.map((x) => x.label)).toEqual(['Summary']);
		// A new one left unnamed is dropped, and that is no change.
		await fireEvent.click(screen.getByRole('button', { name: 'Add a field to each Issues item' }));
		input = await screen.findByRole('textbox', { name: 'Name of a field of each Issues item' });
		await fireEvent.keyDown(input, { key: 'Escape' });
		expect(onchange.mock.lastCall![1]).toBe('drop');
		expect(fieldsOf(last(onchange))[0].fields!.map((x) => x.label)).toEqual(['Summary']);
	});

	it('refuses a 21st field of the objects, in the server’s words', async () => {
		const twenty = Array.from({ length: 20 }, (_, i) => sub(`s${i}`, `F${i}`));
		const onchange = live(implicit(field('a', 'Issues', 'object_list', { fields: twenty })));
		await fireEvent.click(screen.getByRole('button', { name: 'Open the fields of each Issues item: 20 fields' }));
		const add = screen.getByRole('button', { name: 'Add a field to each Issues item' });
		expect(add.getAttribute('aria-disabled')).toBe('true');
		await fireEvent.click(add);
		expect(onchange).not.toHaveBeenCalled();
		expect(screen.getByRole('alert').textContent).toBe('An object has at most 20 fields.');
	});

	it('keeps the objects’ fields through a change of type and back', async () => {
		const onchange = live(implicit(field('a', 'Issues', 'object_list', { fields: [sub('s1', 'Id')] })));
		await pick('Issues', 'Text');
		expect(fieldsOf(last(onchange))[0]).toMatchObject({ type: 'text', list: true, fields: [sub('s1', 'Id')] });
		expect(screen.queryByRole('button', { name: /fields of each Issues item/ })).toBeNull();
		await pick('Issues', 'Object');
		expect(fieldsOf(last(onchange))[0]).toMatchObject({ type: 'object', list: true, fields: [sub('s1', 'Id')] });
	});

	it('offers For each on a list of objects of the implicit outcome', () => {
		render(Outcomes, { stepTitle: 'Find', outcomes: implicit(field('a', 'Issues', 'object_list', { fields: [sub('s1', 'Id')] })), onchange: vi.fn(), onforeach: vi.fn() });
		expect(screen.getByRole('button', { name: 'For each item of Issues' })).toBeTruthy();
	});

	it('shows the objects’ fields read-only, with no controls, descriptions as tooltips', async () => {
		live(implicit(field('a', 'Issues', 'object_list', { description: 'Every open one', fields: [sub('s1', 'Id', 'number', { description: 'Its number' })] })), { readonly: true });
		expect(screen.getByTestId('output-field').querySelector('.name')!.getAttribute('title')).toBe('Every open one');
		await fireEvent.click(screen.getByRole('button', { name: 'Open the fields of each Issues item: 1 field' }));
		const subs = screen.getByTestId('sub-fields');
		expect(subs.textContent).toContain('Id');
		expect(subs.textContent).not.toContain('Its number');
		expect(subs.querySelector('.name')!.getAttribute('title')).toBe('Its number');
		expect(typeOf(within(subs).getByTestId('sub-field'))).toBe('Number');
		expect(within(subs).queryByRole('button')).toBeNull();
	});

	it('gives every control a 44px touch target and uses no literal colours', () => {
		for (const sel of ['.name.editable', '.type', '.drill', '.x', '.add', '.cap-toggle', '.crumb-back', '.description.shown', '.item', '.tool'])
			expect(valueSource).toMatch(new RegExp(`@media \\(pointer: coarse\\) \\{[^@]*${sel.replace(/\./g, '\\.')}[^@]*min-height: var\\(--touch, 44px\\)`));
		// IMM-3244: and an output's name and condition, pressed to edit them.
		for (const sel of ['.tool', '.label.editable', '.condition.editable'])
			expect(source).toMatch(new RegExp(`@media \\(pointer: coarse\\) \\{[^@]*${sel.replace(/\./g, '\\.')}[^@]*min-height: var\\(--touch, 44px\\)`));
		for (const src of [source, valueSource]) {
			const style = src.slice(src.indexOf('<style>'));
			expect(style).not.toMatch(/#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(/);
			expect(style).not.toMatch(/:\s*[^;]*\b(Canvas|gray|grey)\b/);
		}
	});
});

describe('field descriptions (IMM-3245, IMM-3558)', () => {
	afterEach(cleanup);

	it('edits a description only while its name is edited, and clears it; Escape cancels', async () => {
		const onchange = live(implicit(field('a', 'Risk')));
		expect(screen.queryByRole('textbox')).toBeNull();
		expect(screen.queryByRole('button', { name: /Describe/ })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Edit field: Risk, Text' }));
		// IMM-3558: "Add description..." under the name, a field once pressed.
		await fireEvent.click(screen.getByRole('button', { name: 'Add a description of Risk' }));
		let box = screen.getByRole('textbox', { name: 'Description of Risk' });
		await fireEvent.input(box, { target: { value: 'How risky it is\nfrom 1 to 5  ' } });
		// IMM-3275: Shift+Enter adds a line; Enter saves.
		await fireEvent.keyDown(box, { key: 'Enter', shiftKey: true });
		expect(onchange).not.toHaveBeenCalled();
		await fireEvent.keyDown(box, { key: 'Enter' });
		expect(fieldsOf(last(onchange))).toEqual([field('a', 'Risk', 'text', { description: 'How risky it is\nfrom 1 to 5' })]);
		expect(screen.queryByRole('textbox')).toBeNull();
		// Escape keeps it.
		await fireEvent.click(screen.getByRole('button', { name: 'Edit field: Risk, Text' }));
		await fireEvent.click(screen.getByRole('button', { name: /^Edit the description of Risk/ }));
		box = screen.getByRole('textbox', { name: 'Description of Risk' });
		expect((box as HTMLTextAreaElement).value).toBe('How risky it is\nfrom 1 to 5');
		await fireEvent.input(box, { target: { value: 'Something else' } });
		await fireEvent.keyDown(box, { key: 'Escape' });
		expect(fieldsOf(last(onchange))[0].description).toBe('How risky it is\nfrom 1 to 5');
		// Emptied and left, it is cleared ('' so the saved one is not kept).
		await fireEvent.click(screen.getByRole('button', { name: 'Edit field: Risk, Text' }));
		await fireEvent.click(screen.getByRole('button', { name: /^Edit the description of Risk/ }));
		box = screen.getByRole('textbox', { name: 'Description of Risk' });
		expect((box as HTMLTextAreaElement).maxLength).toBe(500);
		await fireEvent.input(box, { target: { value: '' } });
		await fireEvent.blur(box);
		expect(fieldsOf(last(onchange))[0].description).toBe('');
	});

	it('describes a field of the objects in place', async () => {
		const onchange = live(implicit(field('a', 'Issues', 'object_list', { fields: [sub('s1', 'Id', 'number')] })));
		await fireEvent.click(screen.getByRole('button', { name: /^Open the fields of each Issues item/ }));
		await fireEvent.click(screen.getByRole('button', { name: 'Edit field of each Issues item: Id' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Add a description of Id' }));
		const box = screen.getByRole('textbox', { name: 'Description of Id' });
		await fireEvent.input(box, { target: { value: 'The issue number' } });
		await fireEvent.blur(box);
		expect(fieldsOf(last(onchange))[0].fields).toEqual([sub('s1', 'Id', 'number', { description: 'The issue number' })]);
		expect(screen.getByRole('button', { name: 'Edit field of each Issues item: Id' }).getAttribute('title')).toBe('The issue number');
	});
});

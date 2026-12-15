import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render } from '@testing-library/svelte';
import Harness from './MessageEditorHarness.svelte';
import { editorOf, markdownOf, messageField, typeKeys as typeFromEnd } from './editorTestKit';

afterEach(cleanup);
// Types at the caret (no jump to the end of the document), the way a person continues after Shift+Enter.
async function typeKeys(field: HTMLElement, text: string, first = false) {
	if (first) return typeFromEnd(field, text);
	const ed = editorOf(field);
	for (const ch of text) {
		const { from, to } = ed.state.selection;
		const handled = ed.view.someProp('handleTextInput', (f) => f(ed.view, from, to, ch, () => ed.state.tr.insertText(ch, from, to)));
		if (!handled) ed.view.dispatch(ed.state.tr.insertText(ch, from, to));
	}
}
function mount() {
	render(Harness, { props: {} });
	return { field: messageField('Msg') };
}

describe('MessageEditor lists (IMM-3412)', () => {
	const shiftEnter = (f: HTMLElement) => fireEvent.keyDown(f, { key: 'Enter', shiftKey: true });
	const listsOf = (f: HTMLElement) => editorOf(f).getJSON().content!.filter((n) => n.type === 'orderedList' || n.type === 'bulletList');

	it('typed "1. " then Shift+Enter starts the next item: one list, every line an item', async () => {
		const { field } = mount();
		await typeKeys(field, '1. Yes', true);
		await shiftEnter(field);
		await typeKeys(field, 'Anyone');
		await shiftEnter(field);
		await typeKeys(field, 'Yes');
		const lists = listsOf(field);
		expect(lists).toHaveLength(1);
		expect(lists[0].type).toBe('orderedList');
		expect((lists[0].content as { content: { content?: { text?: string }[] }[] }[]).map((i) => i.content[0].content?.[0]?.text)).toEqual(['Yes', 'Anyone', 'Yes']);
		expect(field.querySelectorAll('ol > li')).toHaveLength(3);
		expect(field.querySelectorAll('li').length).toBe(3);
		expect(markdownOf(field).trim()).toBe('1. Yes\n2. Anyone\n3. Yes');
	});

	it('bullets typed with "- " behave the same', async () => {
		const { field } = mount();
		await typeKeys(field, '- a', true);
		await shiftEnter(field);
		await typeKeys(field, 'b');
		expect(listsOf(field)).toHaveLength(1);
		expect(field.querySelectorAll('ul > li')).toHaveLength(2);
		expect(markdownOf(field).trim()).toBe('- a\n- b');
	});

	const itemTexts = (f: HTMLElement) =>
		(listsOf(f)[0].content as { content: { content?: { text?: string }[] }[] }[]).map((i) => i.content[0].content?.[0]?.text);

	it('typing the numbers yourself: "1. Yes", Shift+Enter, "2. Anyone", Shift+Enter, "3. Yes" is one clean list', async () => {
		const { field } = mount();
		await typeKeys(field, '1. Yes', true);
		await shiftEnter(field);
		await typeKeys(field, '2. Anyone');
		await shiftEnter(field);
		await typeKeys(field, '3. Yes');
		expect(listsOf(field)).toHaveLength(1);
		expect(listsOf(field)[0].type).toBe('orderedList');
		expect(itemTexts(field)).toEqual(['Yes', 'Anyone', 'Yes']);
		expect(markdownOf(field).trim()).toBe('1. Yes\n2. Anyone\n3. Yes');
	});

	it('typing "- " bullets yourself is one clean bullet list', async () => {
		const { field } = mount();
		await typeKeys(field, '- Yes', true);
		await shiftEnter(field);
		await typeKeys(field, '- Anyone');
		await shiftEnter(field);
		await typeKeys(field, '- Yes');
		expect(listsOf(field)).toHaveLength(1);
		expect(listsOf(field)[0].type).toBe('bulletList');
		expect(itemTexts(field)).toEqual(['Yes', 'Anyone', 'Yes']);
		expect(markdownOf(field).trim()).toBe('- Yes\n- Anyone\n- Yes');
	});

	it('a typed "5. " in item 2 still gives the list its own numbering', async () => {
		const { field } = mount();
		await typeKeys(field, '1. a', true);
		await shiftEnter(field);
		await typeKeys(field, '5. b');
		expect(markdownOf(field).trim()).toBe('1. a\n2. b');
	});

	it('a marker of the other kind is absorbed: "- " in an ordered list keeps the item ordered', async () => {
		const { field } = mount();
		await typeKeys(field, '1. a', true);
		await shiftEnter(field);
		await typeKeys(field, '- b');
		expect(listsOf(field)).toHaveLength(1);
		expect(listsOf(field)[0].type).toBe('orderedList');
		expect(markdownOf(field).trim()).toBe('1. a\n2. b');
	});

	it('"2. " typed mid-item or in a non-empty item stays literal text', async () => {
		const { field } = mount();
		await typeKeys(field, '1. a', true);
		await shiftEnter(field);
		await typeKeys(field, 'b 2. c');
		expect(itemTexts(field)).toEqual(['a', 'b 2. c']);
		expect(field.querySelectorAll('li')).toHaveLength(2);
	});

	it('Shift+Enter outside a list is still a newline character', async () => {
		const { field } = mount();
		await typeKeys(field, 'a', true);
		await shiftEnter(field);
		await typeKeys(field, 'b');
		expect(editorOf(field).getJSON().content).toHaveLength(1);
		expect(markdownOf(field)).toBe('a\nb');
	});

	it('a pasted markdown list is one list and reads back as it was', async () => {
		const { field } = mount();
		const ed = editorOf(field);
		const slice = ed.view.someProp('clipboardTextParser', (f) => f('1. Yes\n2. No\n3. Maybe', ed.state.selection.$from, false, ed.view));
		ed.view.dispatch(ed.state.tr.replaceSelection(slice!));
		expect(field.querySelectorAll('ol > li')).toHaveLength(3);
		expect(markdownOf(field).trim()).toBe('1. Yes\n2. No\n3. Maybe');
	});

	it('the stylesheet gives every li, and so the first, the same indent', async () => {
		const css = ((await import('./MessageEditor.svelte?raw')) as { default: string }).default;
		expect(css).toMatch(/:global\(ol\) \{[^}]*padding-left: 1\.5rem/);
		const li = css.match(/:global\(li\) \{([^}]*)\}/)![1];
		expect(li).toMatch(/margin: 0/);
		expect(li).toMatch(/padding: 0/);
		expect(css).not.toMatch(/:first-child\)?\s*\{[^}]*(margin-left|padding-left|text-indent)/);
		expect(css).not.toMatch(/li:(first|not)[^{]*\{/);
	});
});

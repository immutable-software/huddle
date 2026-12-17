import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render } from '@testing-library/svelte';
import Harness from './MessageEditorHarness.svelte';
import { editorOf, messageField, typeKeys as typeFromEnd } from './editorTestKit';
import { screen } from '@testing-library/svelte';

afterEach(cleanup);
function mount() {
	render(Harness, { props: {} });
	return messageField('Msg');
}
// Types at the caret, as a person continues after a key.
async function typeKeys(field: HTMLElement, text: string, first = true) {
	if (first && editorOf(field).state.doc.textContent === '') return typeFromEnd(field, text);
	const ed = editorOf(field);
	for (const ch of text) {
		const { from, to } = ed.state.selection;
		const handled = ed.view.someProp('handleTextInput', (f) => f(ed.view, from, to, ch, () => ed.state.tr.insertText(ch, from, to)));
		if (!handled) ed.view.dispatch(ed.state.tr.insertText(ch, from, to));
	}
}
// What the page would send.
const markdownOf = (_f: HTMLElement) => screen.getByTestId('out').getAttribute('data-value');
const key = (f: HTMLElement, init: KeyboardEventInit) => fireEvent.keyDown(f, init);
// The editor keeps an empty paragraph after a last block; the first block is what matters.
const blocks = (f: HTMLElement) => editorOf(f).getJSON().content!.map((n) => n.type).filter((t, i) => i === 0 || t !== 'paragraph');

describe('MessageEditor typed code fence (IMM-3482)', () => {
	it('``` then Enter opens a code block and sends a fence', async () => {
		const f = mount();
		await typeKeys(f, '```');
		await key(f, { key: 'Enter' });
		await typeKeys(f, 'x = 1', false);
		expect(blocks(f)).toEqual(['codeBlock']);
		expect(markdownOf(f)).toBe('```\nx = 1\n```');
	});
	it('``` then Shift+Enter opens a code block', async () => {
		const f = mount();
		await typeKeys(f, '```');
		await key(f, { key: 'Enter', shiftKey: true });
		await typeKeys(f, 'x = 1', false);
		expect(blocks(f)).toEqual(['codeBlock']);
		expect(markdownOf(f)).toBe('```\nx = 1\n```');
	});
	it('```ts then Enter opens a code block with the language', async () => {
		const f = mount();
		await typeKeys(f, '```ts');
		await key(f, { key: 'Enter' });
		await typeKeys(f, 'let a', false);
		expect(markdownOf(f)).toBe('```ts\nlet a\n```');
	});
	it('``` then a space opens a code block', async () => {
		const f = mount();
		await typeKeys(f, '``` ');
		expect(blocks(f)).toEqual(['codeBlock']);
	});
	it('inline `code` still works and a lone backtick stays escaped', async () => {
		const f = mount();
		await typeKeys(f, 'a `b` c');
		expect(markdownOf(f)).toBe('a `b` c');
		// Two lone backticks around prose would read as a code span: they stay escaped.
		await typeKeys(f, ' it`s and x`');
		expect(markdownOf(f)).toBe('a `b` c it\\`s and x\\`');
	});
});

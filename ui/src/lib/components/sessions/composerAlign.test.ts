import { describe, expect, it } from 'vitest';
import src from './Composer.svelte?raw';

// IMM-3343: on a phone with the row controls (IMM-3314), Send sits outside the field, so the cog and the paperclip take
// its slot at the field's right edge; focused, the cog folds away and the paperclip takes the cog's place. jsdom has no
// layout, so the rules are read from the stylesheet (measured in headless Chromium when the fix was made).
const rule = (selector: string) => {
	const at = src.indexOf(`${selector} {`);
	expect(at, selector).toBeGreaterThan(-1);
	return src.slice(at, src.indexOf('}', at));
};

describe('composer icons sit inside the field border (IMM-3343)', () => {
	it('puts the cog at the field edge and the paperclip beside it when Send is outside the field', () => {
		expect(rule('.row.inline.tooled .box .cog')).toMatch(/right: 0\.15rem;/);
		expect(rule('.row.inline.tooled .box .clip')).toMatch(/right: calc\(var\(--touch, 44px\) \+ 0\.15rem\);/);
		// The editor's right padding is the two icons' room, so the text stops where the paperclip starts.
		expect(rule('.row.inline.tooled .box.withclip')).toMatch(/--editor-pr: calc\(var\(--touch, 44px\) \* 2 \+ 0\.45rem\);/);
	});

	it('moves the paperclip to the edge, and gives the text the cog\'s room, while focused', () => {
		expect(rule('.composer.focused .row.inline.tooled .box .clip')).toMatch(/right: 0\.15rem;/);
		expect(rule('.composer.focused .row.inline.tooled .box.withclip')).toMatch(/--editor-pr: calc\(var\(--touch, 44px\) \+ 0\.3rem\);/);
	});
});

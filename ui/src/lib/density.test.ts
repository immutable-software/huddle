import { describe, expect, it } from 'vitest';
import css from '../app.css?raw';
import files from './components/ProjectFiles.svelte?raw';
import paneHeader from './components/SessionsPaneHeader.svelte?raw';

// The compact density tokens (IMM-3352, docs/design-guidelines.md). A ?raw CSS import reads as '' unless vitest
// processes CSS, so the source is checked through the .svelte files and, where it loads, app.css.
function rule(src: string, selector: string): string {
	const at = src.indexOf(`${selector} {`);
	expect(at, selector).toBeGreaterThan(-1);
	return src.slice(at, src.indexOf('}', at));
}

describe('compact density (IMM-3352)', () => {
	it.runIf(css.length > 0)('declares the tokens once in their own block and applies them to buttons and fields', () => {
		const html = rule(css, '\nhtml');
		for (const t of ['--text-ui: var(--text-s)', '--font-ui: var(--font-body)', '--control-h: 1.75rem', '--control-pad-y', '--control-pad-x', '--row-h: 2rem', '--row-pad-y', '--row-pad-x']) expect(html).toContain(t);
		expect(rule(css, '\nbody')).toContain('font-size: var(--text-ui)');
		expect(rule(css, '\n.button')).toContain('min-height: var(--control-h)');
		expect(rule(css, '\n.button')).toContain('padding: var(--control-pad-y) var(--control-pad-x)');
	});

	it('the Files page uses the tokens, not 44px or hand-picked font sizes', () => {
		const style = files.slice(files.indexOf('<style>'));
		expect(style).not.toMatch(/44px/);
		expect(style).not.toMatch(/font-size:\s*0\.\d+rem/);
		expect(rule(style, '.entries li')).toContain('min-height: var(--row-h)');
		expect(rule(style, '.toolbar .button')).toContain('min-height: var(--control-h)');
	});

	it('the side menu search field is one control high', () => {
		const style = paneHeader.slice(paneHeader.indexOf('<style>'));
		expect(rule(style, '.search')).toContain('min-height: var(--control-h)');
		expect(rule(style, '.search')).toContain('padding: 0 var(--control-pad-x)');
		expect(rule(style, '.search input')).toMatch(/min-height: calc\(var\(--control-h\)/);
	});
});

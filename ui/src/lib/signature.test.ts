// The signature tokens (IMM-3486): the person's bubble, the glass title bar and composer, the glow on send and on the
// active row, the active row's fill and the stream wallpaper. They are optional: only Blush sets them, and each app.css
// default is what its rule painted before. This proves the other 21 palettes compute the same values as before: a
// custom property is substituted as text, so a rule that reads `var(--glass)` with the default `--glass: var(--page)`
// computes exactly what `var(--page)` did. Each rule's value from before IMM-3486 is pinned below; the test substitutes
// the defaults into today's rule and requires the pinned value, finds every use of a signature token in ui/src and
// requires it to be one of the pinned rules, and requires that no palette block but Blush sets one.
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

const app = readFileSync('src/app.css', 'utf8');
const palettes = readFileSync('src/lib/palettes.css', 'utf8');

const SIGNATURE = [
	'--bubble-self',
	'--bubble-self-ink',
	'--bubble-self-link',
	'--bubble-self-visited',
	'--bubble-self-mention',
	'--bubble-self-code',
	'--bubble-self-edge',
	'--bubble-self-shadow',
	'--bubble-self-pad',
	'--bubble-self-radius',
	'--bubble-self-width',
	'--glass',
	'--glass-solid',
	'--glass-blur',
	'--glass-edge',
	'--glow-send',
	'--row-active',
	'--row-active-shadow',
	'--wallpaper'
];

// The value each property had before IMM-3486. A property the rule did not declare had its initial value (or, for
// color, the inherited one); the substituted value below is the same thing written out: `none` for a background or a
// shadow or a filter, `transparent` for a background colour (with no image), `0` for padding and corners, `auto` for
// width, `currentColor` for color (the inherited colour), and LinkText/VisitedText for a link (the browser's own).
const BEFORE: Array<{ file: string; selector: string; prop: string; before: string }> = [
	{ file: 'src/routes/+page.svelte', selector: '.topbar', prop: 'background', before: 'var(--page)' },
	{ file: 'src/routes/+page.svelte', selector: '.topbar', prop: 'box-shadow', before: '0 1px 0 var(--divider)' },
	{ file: 'src/routes/+page.svelte', selector: '.topbar', prop: 'backdrop-filter', before: 'none' },
	{ file: 'src/routes/+page.svelte', selector: '.topbar', prop: '-webkit-backdrop-filter', before: 'none' },
	{ file: 'src/lib/components/AppShell.svelte', selector: '.shell.phone .phone-bar', prop: 'background', before: 'var(--page)' },
	{ file: 'src/lib/components/AppShell.svelte', selector: '.shell.phone .phone-bar', prop: 'border-bottom', before: '1px solid var(--divider)' },
	{ file: 'src/lib/components/AppShell.svelte', selector: '.shell.phone .phone-bar', prop: 'backdrop-filter', before: 'none' },
	{ file: 'src/lib/components/AppShell.svelte', selector: '.shell.phone .phone-bar', prop: '-webkit-backdrop-filter', before: 'none' },
	{ file: 'src/lib/components/AppShell.svelte', selector: '.shell.home .main', prop: 'background', before: 'none' },
	{ file: 'src/lib/components/sessions/FollowUpBox.svelte', selector: '.follow', prop: 'background', before: 'var(--page)' },
	{ file: 'src/lib/components/sessions/FollowUpBox.svelte', selector: '.follow', prop: 'border-top', before: '1px solid var(--divider)' },
	{ file: 'src/lib/components/sessions/FollowUpBox.svelte', selector: '.follow', prop: 'backdrop-filter', before: 'none' },
	{ file: 'src/lib/components/sessions/FollowUpBox.svelte', selector: '.follow', prop: '-webkit-backdrop-filter', before: 'none' },
	// .button.primary (app.css) gave the send button --shadow-card.
	{ file: 'src/lib/components/sessions/Composer.svelte', selector: '.button.primary.send', prop: 'box-shadow', before: 'var(--shadow-card)' },
	{ file: 'src/lib/components/SessionRow.svelte', selector: ".row[aria-current='true']", prop: 'background', before: 'var(--selected)' },
	{ file: 'src/lib/components/SessionRow.svelte', selector: ".row[aria-current='true']", prop: 'box-shadow', before: 'inset 3px 0 0 var(--accent)' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail", prop: 'width', before: 'auto' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail", prop: 'padding', before: '0' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail", prop: 'border-radius', before: '0' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail", prop: 'background', before: 'transparent' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail", prop: 'color', before: 'currentColor' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail", prop: 'box-shadow', before: 'none' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail :global(a:link)", prop: 'color', before: 'LinkText' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail :global(a:visited)", prop: 'color', before: 'VisitedText' },
	// .prose :global(.mention) and .prose :global(pre) paint these everywhere else.
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail :global(.mention)", prop: 'color', before: 'var(--ink)' },
	{ file: 'src/lib/components/SessionStream.svelte', selector: ".entry[data-type='user'] > .prose.detail :global(pre)", prop: 'background', before: 'var(--surface)' }
];

/** The declarations of app.css's :root block. */
function rootDefaults(): Record<string, string> {
	const start = app.indexOf(':root {');
	const body = app.slice(start, app.indexOf('\n}', start));
	const out: Record<string, string> = {};
	for (const m of body.matchAll(/^\t(--[\w-]+):\s*([^;]+);/gm)) out[m[1]] = m[2].trim();
	return out;
}
const DEFAULTS = rootDefaults();

/** Every block whose selector is exactly `selector`, inside a media or supports rule or not. */
function blocks(src: string, selector: string): string[] {
	const out: string[] = [];
	const style = src.includes('<style') ? src.slice(src.indexOf('<style')) : src;
	const esc = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
	for (const m of style.matchAll(new RegExp(`^\\t+${esc} \\{\\n([\\s\\S]*?)\\n\\t+\\}`, 'gm'))) out.push(m[1]);
	return out;
}

/** Substitute the signature defaults until none is left. */
function expand(value: string): string {
	let v = value;
	for (let i = 0; i < 5; i++) v = v.replace(/var\((--[\w-]+)\)/g, (all, t: string) => (SIGNATURE.includes(t) ? DEFAULTS[t] : all));
	return v;
}

function files(dir: string): string[] {
	return readdirSync(dir).flatMap((f) => {
		const p = join(dir, f);
		return statSync(p).isDirectory() ? files(p) : /\.(svelte|css)$/.test(f) ? [p] : [];
	});
}

describe('signature tokens (IMM-3486)', () => {
	it('app.css declares a default for every one', () => {
		for (const t of SIGNATURE) expect(DEFAULTS[t], t).toBeDefined();
	});

	it('only Blush sets any of them, so the other 21 palettes (Baseline is app.css) take the defaults', () => {
		for (const b of palettes.split('\n/* ').slice(1)) {
			const name = b.split(' */')[0];
			const set = SIGNATURE.filter((t) => new RegExp(`^\\t${t}:`, 'm').test(b));
			expect(set, name).toEqual(name === 'Blush' ? SIGNATURE : []);
		}
	});

	it('every rule that reads one computes, with the defaults, exactly what it did before', () => {
		const bad: string[] = [];
		for (const { file, selector, prop, before } of BEFORE) {
			const found = blocks(readFileSync(file, 'utf8'), selector);
			expect(found.length, `${file} ${selector}`).toBeGreaterThan(0);
			let seen = 0;
			for (const body of found)
				for (const m of body.matchAll(new RegExp(`^\\t+${prop.replace(/[-]/g, '\\-')}:\\s*([^;]+);`, 'gm'))) {
					seen++;
					const now = expand(m[1].trim());
					// The reduced-transparency and no-backdrop-filter fallbacks read --glass-solid, which defaults to --page too.
					if (now !== before) bad.push(`${file} ${selector} ${prop}: ${m[1].trim()} -> ${now}, before ${before}`);
				}
			if (seen === 0) bad.push(`${file} ${selector} ${prop}: not declared`);
		}
		expect(bad).toEqual([]);
	});

	it('no rule outside the pinned list reads a signature token', () => {
		const pinned = new Set(BEFORE.map((b) => `${b.file}|${b.prop}`));
		const strays: string[] = [];
		for (const f of files('src')) {
			if (f === 'src/app.css' || f.endsWith('palettes.css')) continue;
			const src = readFileSync(f, 'utf8');
			for (const m of src.matchAll(/^\t+([-\w]+):\s*([^;]*var\((--[\w-]+)\)[^;]*);/gm)) {
				if (!SIGNATURE.includes(m[3])) continue;
				if (!pinned.has(`${f}|${m[1]}`)) strays.push(`${f} ${m[1]}: ${m[2]}`);
			}
		}
		expect(strays).toEqual([]);
	});

	it('can fail: a default that is not what the rule painted is caught', () => {
		expect(expand('var(--glass)')).toBe('var(--page)');
		expect(expand('var(--row-active-shadow)')).not.toBe('inset 3px 0 0 var(--accent-text)');
	});
});

// WCAG contrast of every palette (IMM-2802), recomputed from the generated palettes.css so it cannot drift from what
// ships: text on accent and on accent-hover, and ink, ink-dim, accent-text, border, focus-ring, red and the tones on
// the page, surface and raised surface, in both modes. docs/design/theme-mockups/gen.js checks the same set when it
// makes them. Baseline has no block: app.css's own palette is checked by theme.test.ts.
import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

const css = readFileSync('src/lib/palettes.css', 'utf8');

function lum(hex: string): number {
	const h = hex.replace('#', '');
	const [r, g, b] = [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
	return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
export function ratio(a: string, b: string): number {
	const [x, y] = [lum(a), lum(b)];
	return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}

type Mode = 'light' | 'dark';
interface Block {
	name: string;
	tok: Record<Mode, Record<string, string>>;
}

function parse(): Block[] {
	return css
		.split('\n/* ')
		.slice(1)
		.map((b) => {
			const name = b.split(' */')[0];
			const tok: Block['tok'] = { light: {}, dark: {} };
			for (const m of b.matchAll(/(--[\w-]+):\s*([^;]+);/g)) {
				const ld = /^light-dark\((#[0-9a-f]{6}), (#[0-9a-f]{6})\)$/i.exec(m[2].trim());
				if (ld) {
					tok.light[m[1]] = ld[1];
					tok.dark[m[1]] = ld[2];
				} else if (/^#[0-9a-f]{6}$/i.test(m[2].trim())) {
					tok.light[m[1]] = tok.dark[m[1]] = m[2].trim();
				}
			}
			return { name, tok };
		});
}

const blocks = parse();

// IMM-3486: the signature tokens hold gradients, shadows and translucent colours, so they are read raw and resolved per
// mode here: pick() takes one half of every light-dark(), colours() lists the colours left in a value.
interface Colour {
	rgb: [number, number, number];
	a: number;
}
function pick(value: string, mode: Mode): string {
	let out = value;
	for (let i = out.indexOf('light-dark('); i >= 0; i = out.indexOf('light-dark(')) {
		let depth = 0;
		let comma = -1;
		let end = -1;
		for (let j = i + 'light-dark('.length; j < out.length; j++) {
			const c = out[j];
			if (c === '(') depth++;
			else if (c === ')' && depth > 0) depth--;
			else if (c === ')') {
				end = j;
				break;
			} else if (c === ',' && depth === 0) comma = j;
		}
		const args = [out.slice(i + 'light-dark('.length, comma), out.slice(comma + 1, end)].map((x) => x.trim());
		out = out.slice(0, i) + (mode === 'light' ? args[0] : args[1]) + out.slice(end + 1);
	}
	return out;
}
function colours(value: string): Colour[] {
	const found: Colour[] = [];
	for (const m of value.matchAll(/#([0-9a-f]{6})\b|rgba?\(([^)]*)\)/gi)) {
		if (m[1]) found.push({ rgb: [0, 2, 4].map((i) => parseInt(m[1].slice(i, i + 2), 16)) as Colour['rgb'], a: 1 });
		else {
			const n = m[2].split(/[\s,/]+/).filter(Boolean).map(Number);
			found.push({ rgb: [n[0], n[1], n[2]], a: n[3] ?? 1 });
		}
	}
	return found;
}
const hex = (rgb: number[]) => '#' + rgb.map((v) => Math.round(v).toString(16).padStart(2, '0')).join('');
function opaque(c: Colour): string {
	if (c.a !== 1) throw new Error(`expected an opaque colour, got alpha ${c.a}`);
	return hex(c.rgb);
}
/** A translucent colour composited over an opaque one. */
function over(c: Colour, bg: string): string {
	const b = [0, 2, 4].map((i) => parseInt(bg.slice(1 + i, 3 + i), 16));
	return hex(c.rgb.map((v, i) => v * c.a + b[i] * (1 - c.a)));
}
/** Every stop, and 8 points between each two. */
function gradientPoints(stops: string[]): string[] {
	const pts = [...stops];
	for (let i = 1; i < stops.length; i++)
		for (let k = 1; k < 9; k++) {
			const [a, b] = [stops[i - 1], stops[i]].map((s) => [0, 2, 4].map((j) => parseInt(s.slice(1 + j, 3 + j), 16)));
			pts.push(hex(a.map((v, j) => v + ((b[j] - v) * k) / 9)));
		}
	return pts;
}
interface SigBlock extends Block {
	raw: Record<string, string>;
}
function signatureBlocks(): SigBlock[] {
	return css
		.split('\n/* ')
		.slice(1)
		.map((b) => {
			const raw: Record<string, string> = {};
			for (const m of b.matchAll(/^\t(--[\w-]+):\s*(.+);$/gm)) raw[m[1]] = m[2];
			return { ...blocks.find((x) => x.name === b.split(' */')[0])!, raw };
		})
		.filter((b) => b.raw['--bubble-self'] !== undefined);
}
function hexOf(b: SigBlock, mode: Mode, t: string): string {
	return opaque(colours(pick(b.raw[t], mode))[0]);
}
/** The wallpaper's opaque stops and 8 points between them, each also under every translucent wash it paints. */
function wallpaperPoints(b: SigBlock, mode: Mode): string[] {
	const cs = colours(pick(b.raw['--wallpaper'], mode));
	const solid = gradientPoints(cs.filter((c) => c.a === 1).map(opaque));
	return [...solid, ...cs.filter((c) => c.a < 1).flatMap((w) => solid.map((s) => over(w, s)))];
}
const SURFACES = ['--page', '--surface', '--surface-raised'];
const TEXT_ON_SURFACE: Array<[string, number]> = [
	['--ink', 4.5],
	['--ink-dim', 4.5],
	['--accent-text', 4.5],
	['--red', 4.5],
	['--border', 3],
	['--focus-ring', 3],
	['--tone-blue', 4.5],
	['--tone-green', 4.5],
	['--tone-amber', 4.5],
	['--tone-purple', 4.5],
	['--tone-teal', 4.5],
	['--tone-pink', 4.5],
	['--tone-gray', 4.5],
	['--tone-red', 4.5],
	['--tone-orange', 4.5]
];

describe('palette contrast (WCAG AA, both modes)', () => {
	it('reads the 21 generated blocks, each with every token it is checked on', () => {
		expect(blocks).toHaveLength(21);
		for (const b of blocks) for (const mode of ['light', 'dark'] as Mode[]) for (const t of [...SURFACES, '--accent', '--accent-hover', '--text-on-accent', ...TEXT_ON_SURFACE.map((p) => p[0])]) expect(b.tok[mode][t], `${b.name} ${mode} ${t}`).toMatch(/^#[0-9a-f]{6}$/i);
	});

	it('text on the accent fill and on its hover fill is 4.5:1', () => {
		const bad: string[] = [];
		for (const b of blocks)
			for (const mode of ['light', 'dark'] as Mode[])
				for (const fill of ['--accent', '--accent-hover']) {
					const r = ratio(b.tok[mode]['--text-on-accent'], b.tok[mode][fill]);
					if (r < 4.5) bad.push(`${b.name} ${mode} text-on-accent on ${fill}: ${r.toFixed(2)}`);
				}
		expect(bad).toEqual([]);
	});

	it('ink, dim ink, accent text, border, focus ring, red and the tones meet their minimum on the page, surface and raised surface', () => {
		const bad: string[] = [];
		for (const b of blocks)
			for (const mode of ['light', 'dark'] as Mode[])
				for (const s of SURFACES)
					for (const [t, min] of TEXT_ON_SURFACE) {
						const r = ratio(b.tok[mode][t], b.tok[mode][s]);
						if (r < min) bad.push(`${b.name} ${mode} ${t} on ${s}: ${r.toFixed(2)} < ${min}`);
					}
		expect(bad).toEqual([]);
	});

	it('Blush (IMM-3484) keeps body text at 4.5:1 or better on the page, surface and raised surface in both modes', () => {
		const blush = blocks.find((b) => b.name === 'Blush');
		expect(blush).toBeDefined();
		for (const mode of ['light', 'dark'] as Mode[])
			for (const s of SURFACES)
				for (const t of ['--ink', '--ink-dim']) expect(ratio(blush!.tok[mode][t], blush!.tok[mode][s]), `${mode} ${t} on ${s}`).toBeGreaterThanOrEqual(4.5);
	});

	// IMM-3486: Blush's signature look. Each text that sits on the person's bubble, the glass title bar and composer, the
	// wallpaper and the active row is checked at the worst point: every stop of a gradient and 8 points between each two,
	// and a translucent fill composited over every opaque fill that can be under it (the page, the surfaces, the wallpaper
	// and the bubble's stops; an image under the glass is not counted).
	describe('the signature tokens (IMM-3486), wherever a palette sets them', () => {
		const sig = signatureBlocks();
		const ALL_TEXT = TEXT_ON_SURFACE.filter(([, min]) => min === 4.5).map(([t]) => t);

		it('Blush sets every one of them, in both modes', () => {
			expect(sig.map((b) => b.name)).toEqual(['Blush']);
			for (const mode of ['light', 'dark'] as Mode[]) for (const t of ['--bubble-self', '--bubble-self-ink', '--glass', '--glass-solid', '--wallpaper', '--row-active']) expect(sig[0].raw[t], `${mode} ${t}`).toBeTruthy();
		});

		it('the bubble text, links and mentions are 4.5:1 on every point of the bubble, a mention and a code block in it', () => {
			const bad: string[] = [];
			for (const b of sig)
				for (const mode of ['light', 'dark'] as Mode[]) {
					const stops = gradientPoints(colours(pick(b.raw['--bubble-self'], mode)).map(opaque));
					const code = colours(pick(b.raw['--bubble-self-code'], mode))[0];
					const wash = colours(pick(b.raw['--selected'] ?? 'rgba(127, 127, 127, 0.2)', mode))[0];
					const check = (fg: string, bgs: string[], what: string) => {
						for (const bg of bgs) if (ratio(fg, bg) < 4.5) bad.push(`${b.name} ${mode} ${what} on ${bg}: ${ratio(fg, bg).toFixed(2)}`);
					};
					for (const t of ['--bubble-self-ink', '--bubble-self-link', '--bubble-self-visited']) check(hexOf(b, mode, t), stops, t);
					check(hexOf(b, mode, '--bubble-self-ink'), stops.map((s) => over(code, s)), 'ink in a code block');
					check(hexOf(b, mode, '--bubble-self-mention'), stops.map((s) => over(wash, s)), 'a mention');
				}
			expect(bad).toEqual([]);
		});

		it('ink, dim ink, accent text, red and the tones are 4.5:1 and the border 3:1 on the glass title bar and composer', () => {
			const bad: string[] = [];
			for (const b of sig)
				for (const mode of ['light', 'dark'] as Mode[]) {
					const glass = colours(pick(b.raw['--glass'], mode))[0];
					const under = [...SURFACES.map((s) => b.tok[mode][s]), ...wallpaperPoints(b, mode), ...colours(pick(b.raw['--bubble-self'], mode)).map(opaque)];
					const fills = [...under.map((u) => over(glass, u)), hexOf(b, mode, '--glass-solid')];
					for (const fill of fills)
						for (const [t, min] of [...ALL_TEXT.map((t) => [t, 4.5] as [string, number]), ['--border', 3] as [string, number]]) {
							const r = ratio(b.tok[mode][t], fill);
							if (r < min) bad.push(`${b.name} ${mode} ${t} on glass ${fill}: ${r.toFixed(2)} < ${min}`);
						}
				}
			expect(bad).toEqual([]);
		});

		it('every text the stream draws is 4.5:1 at the worst point of the wallpaper', () => {
			const bad: string[] = [];
			for (const b of sig)
				for (const mode of ['light', 'dark'] as Mode[])
					for (const p of wallpaperPoints(b, mode))
						for (const [t, min] of TEXT_ON_SURFACE) {
							const r = ratio(b.tok[mode][t], p);
							if (r < min) bad.push(`${b.name} ${mode} ${t} on wallpaper ${p}: ${r.toFixed(2)} < ${min}`);
						}
			expect(bad).toEqual([]);
		});

		it('ink, dim ink, accent text and the tones are 4.5:1 on the active session row', () => {
			const bad: string[] = [];
			for (const b of sig)
				for (const mode of ['light', 'dark'] as Mode[]) {
					const row = over(colours(pick(b.raw['--row-active'], mode))[0], b.tok[mode]['--page']);
					for (const t of ALL_TEXT) if (ratio(b.tok[mode][t], row) < 4.5) bad.push(`${b.name} ${mode} ${t} on the active row: ${ratio(b.tok[mode][t], row).toFixed(2)}`);
				}
			expect(bad).toEqual([]);
		});

		it('can fail: the mockup\'s 85% glass over the bubble takes amber under 4.5, and 93% does not', () => {
			const amber = '#916005';
			expect(ratio(amber, over({ rgb: [251, 247, 247], a: 0.85 }, '#8f3d68'))).toBeLessThan(4.5);
			expect(ratio(amber, over({ rgb: [251, 247, 247], a: 0.93 }, '#8f3d68'))).toBeGreaterThanOrEqual(4.5);
		});
	});

	it('can fail: a hover fill darker than a dark label allows is caught', () => {
		// Soft light before the fix: #111111 on #5362d3 is 3.65.
		expect(ratio('#111111', '#5362d3')).toBeLessThan(4.5);
		expect(ratio('#111111', '#6a79ee')).toBeGreaterThan(4.5);
	});
});

// IMM-3491: every modal, popover and menu paints one of these tokens, and none may let the stream show through. Read raw
// from the CSS (parse() above keeps only plain hex, so a translucent value would silently drop out of it).
describe('opaque dialog surfaces (IMM-3491)', () => {
	const SURFACES = ['--page', '--surface', '--surface-raised'];
	const raw = css
		.split('\n/* ')
		.slice(1)
		.map((b) => ({ name: b.split(' */')[0], b }));

	// 21 blocks in palettes.css plus the baseline, which is app.css's own :root (checked below), make the 22.
	const OPAQUE = /^(#[0-9a-f]{6}|light-dark\(#[0-9a-f]{6}, #[0-9a-f]{6}\))$/i;
	it('covers 21 palette blocks and the baseline', () => {
		expect(raw.length).toBe(21);
	});

	it('baseline (app.css): page, surface and raised surface are opaque', () => {
		const app = readFileSync('src/app.css', 'utf8');
		for (const t of SURFACES) expect(new RegExp(`\\n\\t${t}:\\s*([^;]+);`).exec(app)![1].trim(), t).toMatch(OPAQUE);
	});

	for (const { name, b } of raw) {
		it(`${name}: page, surface and raised surface are opaque hex in light and dark`, () => {
			for (const t of SURFACES) {
				const m = new RegExp(`${t}:\\s*([^;]+);`).exec(b);
				expect(m, `${name} ${t}`).not.toBeNull();
				expect(m![1].trim(), `${name} ${t}`).toMatch(OPAQUE);
			}
		});
	}

	it('can fail: a translucent value is rejected by the same pattern', () => {
		expect('light-dark(rgba(251,247,247,.93), #171215)').not.toMatch(OPAQUE);
	});

	it('the dialogs paint opaque tokens, never --glass', () => {
		for (const f of ['sessions/ModalDialog', 'ConfirmDialog', 'FileDialog', 'CommandPalette', 'NotificationsPanel', 'RowMenu', 'sessions/ChangeMenu']) {
			const src = readFileSync(`src/lib/components/${f}.svelte`, 'utf8');
			expect(src, f).not.toMatch(/background:\s*var\(--glass/);
		}
	});

	it('ModalDialog is moved to body, out from under the glass bars that would trap and clip it', () => {
		expect(readFileSync('src/lib/components/sessions/ModalDialog.svelte', 'utf8')).toMatch(/use:portal/);
	});
});

// IMM-3578: the minimal graph's text width helper. Layout uses it to size cards, ports and terminals.
// In a browser it measures with a canvas 2D context in the body's font. Without one (jsdom, SSR) it
// estimates each character as 0.58em. Results are cached per font and text.

export const GRAPH_FONTS = {
	title: '600 11px',
	port: '500 9px',
	terminal: '500 9.5px'
} as const;

export type GraphFont = keyof typeof GRAPH_FONTS;

const FALLBACK_FAMILY = 'system-ui, sans-serif';
const CHAR_WIDTH_EM = 0.58;

let ctx: CanvasRenderingContext2D | null | undefined;
let family: string | undefined;
const cache = new Map<string, number>();

function sizeOf(font: GraphFont): number {
	return parseFloat(GRAPH_FONTS[font].split(' ').pop() ?? '');
}

function canvasContext(): CanvasRenderingContext2D | null {
	if (ctx !== undefined) return ctx;
	ctx = null;
	if (typeof document === 'undefined') return ctx;
	try {
		ctx = document.createElement('canvas').getContext('2d');
	} catch {
		ctx = null;
	}
	return ctx;
}

function fontFamily(): string {
	if (family === undefined) {
		const computed = typeof document !== 'undefined' && document.body ? getComputedStyle(document.body).fontFamily : '';
		family = computed || FALLBACK_FAMILY;
	}
	return family;
}

// The width of text in px, in the given graph font.
export function textWidth(text: string, font: GraphFont): number {
	const key = font + '\u0000' + text;
	const hit = cache.get(key);
	if (hit !== undefined) return hit;

	let width: number;
	const c = canvasContext();
	if (c) {
		c.font = GRAPH_FONTS[font] + ' ' + fontFamily();
		width = c.measureText(text).width;
	} else {
		width = text.length * sizeOf(font) * CHAR_WIDTH_EM;
	}
	width = Math.round(width * 100) / 100;
	cache.set(key, width);
	return width;
}

// Clears the cache and the lazily read canvas state. For tests.
export function resetTextWidthCache(): void {
	cache.clear();
	ctx = undefined;
	family = undefined;
}

import { describe, it, expect, afterEach, vi } from 'vitest';
import { GRAPH_FONTS, resetTextWidthCache, textWidth } from './textWidth';

// IMM-3578: the text width helper. The tests run in happy-dom with no canvas context, so they cover the fallback path.

describe('textWidth (IMM-3578)', () => {
	afterEach(() => {
		vi.restoreAllMocks();
		resetTextWidthCache();
	});

	it('names the three graph fonts with their weight and size', () => {
		expect(GRAPH_FONTS).toEqual({ title: '600 11px', port: '500 9px', terminal: '500 9.5px' });
	});

	it('is 0 for the empty string', () => {
		expect(textWidth('', 'title')).toBe(0);
	});

	it('estimates 0.58em per character without a canvas, rounded to 2 decimals', () => {
		expect(textWidth('Observe', 'title')).toBe(Math.round(7 * 11 * 0.58 * 100) / 100);
		expect(textWidth('Observe', 'title')).toBe(44.66);
		expect(textWidth('abcd', 'terminal')).toBe(22.04);
	});

	it('uses the size of the font given', () => {
		expect(textWidth('Plan', 'port')).toBe(20.88);
		expect(textWidth('Plan', 'terminal')).toBe(22.04);
	});

	it('makes longer text wider', () => {
		expect(textWidth('Observe and more', 'title')).toBeGreaterThan(textWidth('Observe', 'title'));
	});

	it('caches per font and text: a repeat call does not store again', () => {
		resetTextWidthCache();
		const set = vi.spyOn(Map.prototype, 'set');
		const first = textWidth('Plan', 'port');
		const second = textWidth('Plan', 'port');
		expect(second).toBe(first);
		expect(set).toHaveBeenCalledTimes(1);
		// The same text in another font is a separate entry.
		expect(textWidth('Plan', 'terminal')).not.toBe(first);
		expect(set).toHaveBeenCalledTimes(2);
	});

	it('recomputes after resetTextWidthCache', () => {
		const set = vi.spyOn(Map.prototype, 'set');
		textWidth('Plan', 'port');
		resetTextWidthCache();
		textWidth('Plan', 'port');
		expect(set).toHaveBeenCalledTimes(2);
	});
});

import { describe, expect, it, vi } from 'vitest';
import { StickyKeys, applyCtrl, copyTo, encodeKey, pasteFrom } from './keys';
import { fittedHeight, watchViewport } from './viewport';

describe('encodeKey', () => {
	it('sends plain keys', () => {
		expect(encodeKey('esc')).toBe('\x1b');
		expect(encodeKey('tab')).toBe('\t');
		expect(encodeKey('pipe')).toBe('|');
		expect(encodeKey('tilde')).toBe('~');
		expect(encodeKey('slash')).toBe('/');
	});
	it('sends arrows as ESC [ A-D', () => {
		expect(encodeKey('up')).toBe('\x1b[A');
		expect(encodeKey('down')).toBe('\x1b[B');
		expect(encodeKey('right')).toBe('\x1b[C');
		expect(encodeKey('left')).toBe('\x1b[D');
	});
	it('encodes modified arrows and Alt prefix', () => {
		expect(encodeKey('left', true)).toBe('\x1b[1;5D');
		expect(encodeKey('up', false, true)).toBe('\x1b[1;3A');
		expect(encodeKey('slash', false, true)).toBe('\x1b/');
	});
});

describe('applyCtrl', () => {
	it('maps letters to control bytes', () => {
		expect(applyCtrl('c')).toBe('\x03');
		expect(applyCtrl('D')).toBe('\x04');
		expect(applyCtrl('[')).toBe('\x1b');
	});
});

describe('StickyKeys', () => {
	it('Ctrl then c is 0x03, and applies once', () => {
		const s = new StickyKeys();
		s.toggle('ctrl');
		expect(s.data('c')).toBe('\x03');
		expect(s.ctrl).toBe(false);
		expect(s.data('c')).toBe('c');
	});
	it('applies to a key-bar key once', () => {
		const s = new StickyKeys();
		s.toggle('ctrl');
		expect(s.key('left')).toBe('\x1b[1;5D');
		expect(s.key('left')).toBe('\x1b[D');
	});
	it('Alt prefixes ESC and a second tap disarms', () => {
		const s = new StickyKeys();
		s.toggle('alt');
		expect(s.data('b')).toBe('\x1bb');
		s.toggle('alt');
		s.toggle('alt');
		expect(s.data('b')).toBe('b');
	});
	it('notifies on change', () => {
		const f = vi.fn();
		const s = new StickyKeys(f);
		s.toggle('ctrl');
		s.data('x');
		expect(f).toHaveBeenCalledTimes(2);
	});
});

describe('clipboard', () => {
	it('paste sends the clipboard text', async () => {
		const paste = vi.fn();
		expect(await pasteFrom(async () => 'ls -l\n', paste)).toBe(true);
		expect(paste).toHaveBeenCalledWith('ls -l\n');
	});
	it('paste survives a denied clipboard', async () => {
		const paste = vi.fn();
		expect(await pasteFrom(() => Promise.reject(new Error('denied')), paste)).toBe(false);
		expect(paste).not.toHaveBeenCalled();
	});
	it('copy writes the selection and skips an empty one', async () => {
		const w = vi.fn(async () => {});
		expect(await copyTo('abc', w)).toBe(true);
		expect(w).toHaveBeenCalledWith('abc');
		expect(await copyTo('', w)).toBe(false);
	});
});

describe('viewport', () => {
	it('fits above the keyboard only when one is up', () => {
		expect(fittedHeight({ height: 800, offsetTop: 0 }, 100, 800)).toBeNull();
		expect(fittedHeight({ height: 400, offsetTop: 0 }, 100, 800)).toBe(296);
	});
	it('a viewport resize applies the height then fits', () => {
		const vv = Object.assign(new EventTarget(), { height: 800, offsetTop: 0 });
		const apply = vi.fn();
		const fit = vi.fn();
		const stop = watchViewport(vv, () => ({ top: 100, layoutHeight: 800 }), apply, fit);
		vv.height = 400;
		vv.dispatchEvent(new Event('resize'));
		expect(apply).toHaveBeenLastCalledWith(296);
		expect(fit).toHaveBeenCalledTimes(1);
		stop();
		vv.dispatchEvent(new Event('resize'));
		expect(fit).toHaveBeenCalledTimes(1);
	});
});

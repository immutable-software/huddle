// Phone key bar logic (IMM-3409): the byte sequences of the keys a soft keyboard lacks, and sticky Ctrl and Alt.
// Pure and DOM-free so the unit tests drive it directly; ShellKeyBar.svelte only draws it.

export type KeyName = 'esc' | 'tab' | 'up' | 'down' | 'right' | 'left' | 'home' | 'end' | 'pgup' | 'pgdn' | 'pipe' | 'tilde' | 'slash' | 'dash';
export type Modifier = 'ctrl' | 'alt';

const ESC = '\x1b';
const ARROWS: Record<string, string> = { up: 'A', down: 'B', right: 'C', left: 'D', home: 'H', end: 'F' };
const TILDES: Record<string, number> = { pgup: 5, pgdn: 6 };
const CHARS: Record<string, string> = { esc: ESC, tab: '\t', pipe: '|', tilde: '~', slash: '/', dash: '-' };

/** xterm's modifier parameter: 1 + shift(1) + alt(2) + ctrl(4). */
function param(ctrl: boolean, alt: boolean): number {
	return 1 + (alt ? 2 : 0) + (ctrl ? 4 : 0);
}

/** The bytes of a named key with the given modifiers held. Cursor keys use CSI (ESC [ A), with `1;m` when modified. */
export function encodeKey(key: KeyName, ctrl = false, alt = false): string {
	const m = param(ctrl, alt);
	if (key in ARROWS) return m > 1 ? `${ESC}[1;${m}${ARROWS[key]}` : `${ESC}[${ARROWS[key]}`;
	if (key in TILDES) return m > 1 ? `${ESC}[${TILDES[key]};${m}~` : `${ESC}[${TILDES[key]}~`;
	if (key === 'tab' && ctrl) return ''; // Ctrl-Tab is a browser shortcut, not a terminal byte
	const ch = CHARS[key] ?? '';
	return alt ? ESC + ch : ch;
}

/** Ctrl applied to one typed character: letters and `@[\]^_` map to 0x00-0x1f, `?` to DEL; others pass through. */
export function applyCtrl(ch: string): string {
	if (ch.length !== 1) return ch;
	const c = ch.toUpperCase().charCodeAt(0);
	if (c >= 0x40 && c <= 0x5f) return String.fromCharCode(c & 0x1f);
	if (ch === ' ') return '\x00';
	if (ch === '?') return '\x7f';
	return ch;
}

/**
 * Sticky Ctrl and Alt: a tap arms one, the next key (from the bar or the soft keyboard) takes it and clears it.
 * Tapping an armed modifier again disarms it.
 */
export class StickyKeys {
	ctrl = false;
	alt = false;

	constructor(private onChange: () => void = () => {}) {}

	toggle(m: Modifier): void {
		this[m] = !this[m];
		this.onChange();
	}

	private take(): { ctrl: boolean; alt: boolean } {
		const r = { ctrl: this.ctrl, alt: this.alt };
		if (r.ctrl || r.alt) {
			this.ctrl = false;
			this.alt = false;
			this.onChange();
		}
		return r;
	}

	/** A key-bar key, with whichever modifiers are armed (consumed). */
	key(k: KeyName): string {
		const { ctrl, alt } = this.take();
		return encodeKey(k, ctrl, alt);
	}

	/** Text typed on the soft keyboard (xterm's onData): armed modifiers apply to a single character, then clear. */
	data(d: string): string {
		if (!this.ctrl && !this.alt) return d;
		const { ctrl, alt } = this.take();
		if ([...d].length !== 1) return d;
		const out = ctrl ? applyCtrl(d) : d;
		return alt ? ESC + out : out;
	}
}

/** Paste: reads the clipboard and hands the text to the terminal's paste (bracketed when the app asked). */
export async function pasteFrom(read: () => Promise<string>, paste: (text: string) => void): Promise<boolean> {
	try {
		const text = await read();
		if (!text) return false;
		paste(text);
		return true;
	} catch {
		return false;
	}
}

/** Copy: the terminal's selection to the clipboard. */
export async function copyTo(selection: string, write: (text: string) => Promise<void>): Promise<boolean> {
	if (!selection) return false;
	try {
		await write(selection);
		return true;
	} catch {
		return false;
	}
}

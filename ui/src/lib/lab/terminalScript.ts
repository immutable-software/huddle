// The scripted input every terminal prototype on /lab/terminals renders (IMM-3398), and the local echo line
// editor that stands in for a shell. Pure text in, text out: no library, no network, no session.

const ESC = '\x1b';
const CSI = `${ESC}[`;
const RESET = `${CSI}0m`;

/** Sixteen ANSI colours, 256-colour cube and grey ramp, and two 24-bit gradients. */
export function colourTest(cols = 80): string {
	const out: string[] = [];
	out.push(`${CSI}1mANSI 16${RESET}`);
	let row = '';
	for (let i = 0; i < 8; i++) row += `${CSI}${40 + i}m  ${i}  `;
	out.push(row + RESET);
	row = '';
	for (let i = 0; i < 8; i++) row += `${CSI}${100 + i}m  ${i + 8} `;
	out.push(row + RESET);
	out.push(`${CSI}1mbold${RESET} ${CSI}2mdim${RESET} ${CSI}3mitalic${RESET} ${CSI}4munderline${RESET} ${CSI}4:3mcurly${RESET} ${CSI}7minverse${RESET} ${CSI}9mstrike${RESET}`);
	out.push(`${CSI}1m256 colours${RESET}`);
	for (let r = 0; r < 6; r++) {
		row = '';
		for (let i = 0; i < 36; i++) row += `${CSI}48;5;${16 + r * 36 + i}m `;
		out.push(row + RESET);
	}
	row = '';
	for (let i = 232; i < 256; i++) row += `${CSI}48;5;${i}m  `;
	out.push(row + RESET);
	out.push(`${CSI}1mTrue colour (24-bit): a smooth ramp means it works, bands mean it was rounded to 256${RESET}`);
	const w = Math.max(20, Math.min(cols, 120));
	for (const channel of [0, 1, 2]) {
		row = '';
		for (let x = 0; x < w; x++) {
			const v = Math.round((x / (w - 1)) * 255);
			const rgb = [0, 0, 0];
			rgb[channel] = v;
			row += `${CSI}48;2;${rgb[0]};${rgb[1]};${rgb[2]}m `;
		}
		out.push(row + RESET);
	}
	row = '';
	for (let x = 0; x < w; x++) {
		const h = (x / w) * 6;
		const f = h - Math.floor(h);
		const k = [255, Math.round(255 * (1 - f)), Math.round(255 * f), 0];
		const rgb = [
			[k[0], k[2], 0],
			[k[1], k[0], 0],
			[0, k[0], k[2]],
			[0, k[1], k[0]],
			[k[2], 0, k[0]],
			[k[0], 0, k[1]]
		][Math.floor(h) % 6];
		row += `${CSI}48;2;${rgb[0]};${rgb[1]};${rgb[2]}m `;
	}
	out.push(row + RESET);
	return out.join('\r\n') + '\r\n';
}

/** Wide characters, emoji (with ZWJ and skin tones), combining marks and right-to-left text. */
export function unicodeTest(): string {
	return (
		[
			`${CSI}1mUnicode${RESET} (each line ends in a | that should line up)`,
			'ASCII     abcdefghij |',
			'Latin     àéîõüçñßøå |',
			'CJK       漢字かなカナ |',
			'Hangul    한국어조선 |',
			'Emoji     😀🎉🚀👍🏽🐛 |',
			'ZWJ       👩‍💻👨‍👩‍👧🏳️‍🌈 |',
			'Combining éàôüñ |',
			'Arabic    مرحبا بالعالم |',
			'Symbols   ✓✗→←↑↓★☆♠♥ |',
			'Powerline  (needs a patched font) |'
		].join('\r\n') + '\r\n'
	);
}

/** Single, heavy, double and rounded box drawing, and block elements. */
export function boxTest(): string {
	return (
		[
			`${CSI}1mBox drawing${RESET}`,
			'┌──┬──┐ ┏━━┳━━┓ ╔══╦══╗ ╭──┬──╮ ░▒▓█▀▄▌▐',
			'│  │  │ ┃  ┃  ┃ ║  ║  ║ │  │  │ ▁▂▃▄▅▆▇█',
			'├──┼──┤ ┣━━╋━━┫ ╠══╬══╣ ├──┼──┤ ⣿⡇⠿⢸ braille',
			'└──┴──┘ ┗━━┻━━┛ ╚══╩══╝ ╰──┴──╯'
		].join('\r\n') + '\r\n'
	);
}

/** One frame of a full-screen, TUI-like redraw on the alternate screen. */
export function tuiFrame(frame: number, cols: number, rows: number): string {
	const w = Math.max(20, cols);
	const h = Math.max(6, rows);
	const out: string[] = [`${CSI}H`];
	const title = ` frame ${frame} `;
	const top = '┌' + title + '─'.repeat(Math.max(0, w - 2 - title.length)) + '┐';
	out.push(`${CSI}1;1H${CSI}36m${top}${RESET}`);
	for (let y = 2; y < h; y++) {
		const bar = Math.round(((Math.sin((frame + y * 3) / 6) + 1) / 2) * (w - 14));
		const label = String(y).padStart(3, ' ');
		const fill = `${CSI}48;5;${16 + ((frame + y) % 216)}m${' '.repeat(bar)}${RESET}`;
		out.push(`${CSI}${y};1H${CSI}36m│${RESET}${label} ${fill}${CSI}K${CSI}${y};${w}H${CSI}36m│${RESET}`);
	}
	out.push(`${CSI}${h};1H${CSI}36m└${'─'.repeat(w - 2)}┘${RESET}`);
	return out.join('');
}

export const ALT_SCREEN_ON = `${CSI}?1049h${CSI}?25l`;
export const ALT_SCREEN_OFF = `${CSI}?25h${CSI}?1049l`;

/** The scrolling burst: `lines` numbered lines with some colour, about 60 bytes each, cut into PTY-sized chunks. */
export function burstChunks(lines = 50_000, chunkBytes = 64 * 1024): string[] {
	const chunks: string[] = [];
	let cur = '';
	for (let i = 1; i <= lines; i++) {
		cur += `${CSI}33m${String(i).padStart(6, ' ')}${RESET} the quick brown fox jumps over the lazy dog ${CSI}32m✓${RESET}\r\n`;
		if (cur.length >= chunkBytes) {
			chunks.push(cur);
			cur = '';
		}
	}
	if (cur) chunks.push(cur);
	return chunks;
}

/** How a control byte or escape sequence reads in the key log: `^C`, `<Esc>[A`, `<Tab>`. */
export function describeInput(data: string): string {
	let out = '';
	for (const ch of data) {
		const c = ch.codePointAt(0) ?? 0;
		if (c === 0x1b) out += '<Esc>';
		else if (c === 0x09) out += '<Tab>';
		else if (c === 0x0d) out += '<CR>';
		else if (c === 0x7f) out += '<Del>';
		else if (c < 0x20) out += '^' + String.fromCharCode(c + 64);
		else out += ch;
	}
	return out;
}

const PASTE_START = `${CSI}200~`;
const PASTE_END = `${CSI}201~`;
export const BRACKETED_PASTE_ON = `${CSI}?2004h`;
export const PROMPT = `${CSI}32mlab${RESET}$ `;

/**
 * A local echo line editor: what a shell's readline would do, enough to try typing, paste and phone keyboards.
 * `input` takes what the terminal's onData gave and returns what to write back to the terminal.
 */
export class EchoLine {
	private line = '';

	input(data: string): string {
		// Bracketed paste (the terminal wraps pasted text when the app asked for it with ?2004h).
		if (data.startsWith(PASTE_START)) {
			const body = data.slice(PASTE_START.length).replace(PASTE_END, '');
			const flat = body.replace(/\r\n?|\n/g, ' ');
			this.line += flat;
			return `${CSI}2m[bracketed paste, ${[...body].length} chars]${RESET} ${flat}`;
		}
		if (data.startsWith(ESC)) {
			// Arrow keys and other sequences: show them, do not edit.
			return `${CSI}2m${describeInput(data)}${RESET}`;
		}
		let out = '';
		for (const ch of data) {
			if (ch === '\r' || ch === '\n') {
				const said = this.line;
				this.line = '';
				out += '\r\n' + (said ? `you typed: ${said} (${[...said].length} chars)\r\n` : '') + PROMPT;
			} else if (ch === '\x7f' || ch === '\b') {
				if (this.line) {
					this.line = [...this.line].slice(0, -1).join('');
					out += '\b \b';
				}
			} else if (ch === '\x03') {
				this.line = '';
				out += '^C\r\n' + PROMPT;
			} else if (ch === '\x15') {
				out += '\b \b'.repeat([...this.line].length);
				this.line = '';
			} else if (ch < ' ') {
				out += `${CSI}2m${describeInput(ch)}${RESET}`;
			} else {
				this.line += ch;
				out += ch;
			}
		}
		return out;
	}
}

// The terminal libraries the /lab/terminals prototype compares (IMM-3398), behind one small interface. Each
// library is imported dynamically inside its mount function, so Vite puts it (and its WASM) in a chunk of its own
// that only this page loads. docs/design/web-terminals.md has the comparison.

export interface LabTerminal {
	cols(): number;
	rows(): number;
	/** Writes and resolves once the library has parsed the data (painting may follow on the next frame). */
	write(data: string): Promise<void>;
	fit(): void;
	focus(): void;
	dispose(): void;
	/** Which renderer is in use, as the library reports it. */
	renderer: string;
}

export interface MountOptions {
	onData: (data: string) => void;
	renderer?: string;
}

export interface Library {
	key: 'ghostty' | 'xterm' | 'wterm';
	label: string;
	/** The npm package and its pinned version (ui/package.json). */
	pkg: string;
	version: string;
	/** Whether it compiles WebAssembly, so needs script-src 'wasm-unsafe-eval'. */
	wasm: boolean;
	renderers: string[];
	mount(el: HTMLElement, opts: MountOptions): Promise<LabTerminal>;
}

function fontFamily(el: HTMLElement): string {
	return getComputedStyle(el).getPropertyValue('--font-mono').trim() || 'monospace';
}

function nextFrame(): Promise<void> {
	return new Promise((r) => requestAnimationFrame(() => r()));
}

async function mountGhostty(el: HTMLElement, opts: MountOptions): Promise<LabTerminal> {
	const [g, wasm] = await Promise.all([import('ghostty-web'), import('ghostty-web/ghostty-vt.wasm?url')]);
	// The package's own init() fetches a data: URL, which connect-src 'self' refuses; load the WASM as a
	// same-origin build asset instead.
	const ghostty = await g.Ghostty.load(wasm.default);
	const term = new g.Terminal({ ghostty, fontFamily: fontFamily(el), fontSize: 14, scrollback: 10_000, cursorBlink: true });
	const fit = new g.FitAddon();
	term.loadAddon(fit);
	term.open(el);
	fit.fit();
	const sub = term.onData(opts.onData);
	return {
		renderer: 'canvas2d', // named canvas2d, not canvas: the theme test reads a bare canvas as the CSS system colour
		cols: () => term.cols,
		rows: () => term.rows,
		write: (data) => new Promise((resolve) => term.write(data, () => resolve())),
		fit: () => fit.fit(),
		focus: () => term.focus(),
		dispose: () => {
			sub.dispose();
			term.dispose();
		}
	};
}

async function mountXterm(el: HTMLElement, opts: MountOptions): Promise<LabTerminal> {
	const [{ Terminal }, { FitAddon }, { Unicode11Addon }, { WebLinksAddon }] = await Promise.all([
		import('@xterm/xterm'),
		import('@xterm/addon-fit'),
		import('@xterm/addon-unicode11'),
		import('@xterm/addon-web-links'),
		import('@xterm/xterm/css/xterm.css')
	]);
	const term = new Terminal({ allowProposedApi: true, fontFamily: fontFamily(el), fontSize: 14, scrollback: 10_000, cursorBlink: true });
	const fit = new FitAddon();
	term.loadAddon(fit);
	term.loadAddon(new Unicode11Addon());
	term.unicode.activeVersion = '11';
	term.loadAddon(new WebLinksAddon());
	term.open(el);
	let renderer = 'dom';
	if (opts.renderer !== 'dom') {
		try {
			const { WebglAddon } = await import('@xterm/addon-webgl');
			const gl = new WebglAddon();
			gl.onContextLoss(() => gl.dispose());
			term.loadAddon(gl);
			renderer = 'webgl';
		} catch {
			renderer = 'dom (WebGL unavailable)';
		}
	}
	fit.fit();
	const sub = term.onData(opts.onData);
	return {
		renderer,
		cols: () => term.cols,
		rows: () => term.rows,
		write: (data) => new Promise((resolve) => term.write(data, () => resolve())),
		fit: () => fit.fit(),
		focus: () => term.focus(),
		dispose: () => {
			sub.dispose();
			term.dispose();
		}
	};
}

async function mountWterm(el: HTMLElement, opts: MountOptions): Promise<LabTerminal> {
	const [{ WTerm }, wasm] = await Promise.all([
		import('@wterm/dom'),
		import('@wterm/core/wasm?url'),
		import('@wterm/dom/src/terminal.css')
	]);
	const renderer = opts.renderer === 'webgl' ? 'webgl' : 'dom';
	// wasmUrl keeps the base64 copy of the WASM (wasm-inline.js) out of the loaded code.
	const term = new WTerm(el, { wasmUrl: wasm.default, autoResize: true, scrollbackLines: 10_000, cursorBlink: true, renderer, onData: opts.onData });
	await term.init();
	return {
		renderer,
		cols: () => term.cols,
		rows: () => term.rows,
		write: async (data) => {
			term.write(data);
			await nextFrame();
		},
		fit: () => term.fit(),
		focus: () => term.focus(),
		dispose: () => term.destroy()
	};
}

export const LIBRARIES: Library[] = [
	{ key: 'ghostty', label: 'ghostty-web', pkg: 'ghostty-web', version: '0.4.0', wasm: true, renderers: ['canvas2d'], mount: mountGhostty },
	{ key: 'xterm', label: 'xterm.js', pkg: '@xterm/xterm', version: '6.0.0', wasm: false, renderers: ['webgl', 'dom'], mount: mountXterm },
	{ key: 'wterm', label: 'wterm', pkg: '@wterm/dom', version: '0.6.1', wasm: true, renderers: ['dom', 'webgl'], mount: mountWterm }
];

/**
 * Whether this document may compile WebAssembly. The app's CSP refuses it; only a full load of /lab/terminals gets
 * the policy with 'wasm-unsafe-eval' (deploy/ui-lab-headers.conf), so arriving by an in-app link does not.
 */
export async function wasmAllowed(): Promise<boolean> {
	try {
		await WebAssembly.compile(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0]));
		return true;
	} catch {
		return false;
	}
}

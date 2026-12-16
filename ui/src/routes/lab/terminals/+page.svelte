<script lang="ts">
	// Web terminal prototypes (IMM-3398): one tab per shortlisted library, each fed the same scripted stream and a
	// local echo line editor. Hidden (in no menu) and for a global Admin only. Nothing here reads a session, a pod
	// or any API beyond /me for the gate: the "shell" is EchoLine, in this tab. docs/design/web-terminals.md.
	import { onDestroy, onMount, tick } from 'svelte';
	import { beforeNavigate } from '$app/navigation';
	import { getMe, isGlobalAdmin } from '$lib/api';
	import { LIBRARIES, wasmAllowed, type LabTerminal, type Library } from '$lib/lab/terminals';
	import {
		ALT_SCREEN_OFF,
		ALT_SCREEN_ON,
		BRACKETED_PASTE_ON,
		EchoLine,
		PROMPT,
		boxTest,
		burstChunks,
		colourTest,
		describeInput,
		tuiFrame,
		unicodeTest
	} from '$lib/lab/terminalScript';

	type Gate = 'loading' | 'allowed' | 'denied' | 'error';
	let gate = $state<Gate>('loading');
	let active = $state<Library['key']>(LIBRARIES[0].key);
	let renderer = $state<Record<string, string>>(Object.fromEntries(LIBRARIES.map((l) => [l.key, l.renderers[0]])));
	let wasmOk = $state<boolean | null>(null);
	let host = $state<HTMLDivElement>();
	let term: LabTerminal | null = null;
	let mounted = $state<{ key: string; renderer: string } | null>(null);
	let mountError = $state('');
	let busy = $state('');
	let result = $state('');
	let lastInput = $state('');
	let mountSeq = 0;
	const editor = new EchoLine();

	const lib = $derived(LIBRARIES.find((l) => l.key === active) ?? LIBRARIES[0]);

	onMount(async () => {
		try {
			const me = await getMe();
			gate = isGlobalAdmin(me) ? 'allowed' : 'denied';
		} catch {
			gate = 'error';
			return;
		}
		if (gate === 'allowed') wasmOk = await wasmAllowed();
	});

	// Only a full load of this path carries the CSP that allows WASM, and that looser policy must not follow the
	// Admin into the rest of the app: leaving the page is a full navigation, never an in-app one.
	beforeNavigate(({ to, cancel, willUnload }) => {
		if (willUnload || !to?.url || to.url.pathname === location.pathname) return;
		cancel();
		location.assign(to.url.href);
	});

	function onData(data: string) {
		lastInput = describeInput(data);
		const echo = editor.input(data);
		if (echo && term) void term.write(echo);
	}

	async function mount(l: Library, r: string) {
		const seq = ++mountSeq;
		term?.dispose();
		term = null;
		mounted = null;
		mountError = '';
		result = '';
		await tick();
		if (!host) return;
		host.replaceChildren();
		try {
			const t = await l.mount(host, { onData, renderer: r });
			if (seq !== mountSeq) {
				t.dispose();
				return;
			}
			term = t;
			mounted = { key: l.key, renderer: t.renderer };
			await t.write(`${l.label} ${l.version}, renderer ${t.renderer}, ${t.cols()}x${t.rows()}\r\n` + colourTest(t.cols()) + unicodeTest() + boxTest());
			await t.write(`Local echo: type, paste or use the keys above. Nothing leaves this tab.\r\n${BRACKETED_PASTE_ON}${PROMPT}`);
			t.focus();
		} catch (e) {
			if (seq === mountSeq) mountError = `${l.label} did not start: ${e instanceof Error ? e.message : String(e)}`;
		}
	}

	$effect(() => {
		if (gate !== 'allowed' || wasmOk === null || !host) return;
		if (lib.wasm && !wasmOk) {
			term?.dispose();
			term = null;
			mounted = null;
			host.replaceChildren();
			return;
		}
		void mount(lib, renderer[lib.key]);
	});

	onDestroy(() => {
		mountSeq++;
		term?.dispose();
		term = null;
	});

	async function run(name: string, fn: (t: LabTerminal) => Promise<string>) {
		if (!term || busy) return;
		busy = name;
		result = '';
		try {
			result = await fn(term);
		} finally {
			busy = '';
			term?.focus();
		}
	}

	const frame = () => new Promise<void>((r) => requestAnimationFrame(() => r()));

	const scripts: { name: string; glyph: string; fn: (t: LabTerminal) => Promise<string> }[] = [
		{ name: 'Colours', glyph: '▦', fn: async (t) => (await t.write('\r\n' + colourTest(t.cols()) + PROMPT), '') },
		{ name: 'Unicode', glyph: '字', fn: async (t) => (await t.write('\r\n' + unicodeTest() + PROMPT), '') },
		{ name: 'Boxes', glyph: '┼', fn: async (t) => (await t.write('\r\n' + boxTest() + PROMPT), '') },
		{
			name: 'TUI redraw',
			glyph: '▣',
			fn: async (t) => {
				const frames = 120;
				await t.write(ALT_SCREEN_ON);
				const t0 = performance.now();
				for (let i = 0; i < frames; i++) {
					await t.write(tuiFrame(i, t.cols(), t.rows()));
					await frame();
				}
				const ms = performance.now() - t0;
				await t.write(ALT_SCREEN_OFF + PROMPT);
				return `TUI redraw: ${frames} full-screen frames in ${Math.round(ms)} ms, ${((frames * 1000) / ms).toFixed(0)} fps`;
			}
		},
		{
			name: '50k-line burst',
			glyph: '⏱',
			fn: async (t) => {
				const chunks = burstChunks(50_000);
				const bytes = chunks.reduce((n, c) => n + new TextEncoder().encode(c).length, 0);
				const t0 = performance.now();
				for (const c of chunks) await t.write(c);
				await frame();
				await frame();
				const ms = performance.now() - t0;
				await t.write(PROMPT);
				return `Burst: 50,000 lines, ${(bytes / 1e6).toFixed(1)} MB in ${Math.round(ms)} ms, ${(bytes / 1e6 / (ms / 1000)).toFixed(1)} MB/s`;
			}
		}
	];

	// The keys a phone keyboard lacks, sent through the same path as typed input.
	const keys: { label: string; glyph: string; data: string }[] = [
		{ label: 'Esc', glyph: '⎋', data: '\x1b' },
		{ label: 'Tab', glyph: '⇥', data: '\t' },
		{ label: 'Ctrl-C', glyph: '⌃', data: '\x03' },
		{ label: 'Up', glyph: '↑', data: '\x1b[A' },
		{ label: 'Down', glyph: '↓', data: '\x1b[B' },
		{ label: 'Left', glyph: '←', data: '\x1b[D' },
		{ label: 'Right', glyph: '→', data: '\x1b[C' }
	];

	function sendKey(data: string) {
		onData(data);
		term?.focus();
	}
</script>

<svelte:window onresize={() => term?.fit()} />

<div class="stack">
	<header>
		<h1>Terminal lab</h1>
		<p class="lede">Web terminal libraries side by side (IMM-3398). Everything runs in this tab: a scripted stream and a local echo line, no shell, no session.</p>
	</header>

	{#if gate === 'loading'}
		<p role="status">Loading…</p>
	{:else if gate === 'denied'}
		<p class="error" role="alert">You do not have access to this page.</p>
		<p><a href="/">Back to Home</a></p>
	{:else if gate === 'error'}
		<p class="error" role="alert">Could not check your access. Try again.</p>
	{:else}
		<div class="tabs" role="tablist" aria-label="Terminal libraries">
			{#each LIBRARIES as l (l.key)}
				<button
					type="button"
					role="tab"
					id="tab-{l.key}"
					aria-controls="panel-terminal"
					aria-selected={active === l.key}
					class="tab"
					onclick={() => (active = l.key)}
				>
					{l.label} <span class="meta">{l.version}</span>
				</button>
			{/each}
		</div>

		<div id="panel-terminal" role="tabpanel" aria-labelledby="tab-{active}" class="panel">
			{#if lib.wasm && wasmOk === false}
				<p class="error" role="alert">
					This page's Content-Security-Policy refuses WebAssembly, so {lib.label} cannot start. Open
					<a href="/lab/terminals" data-sveltekit-reload>/lab/terminals</a> by its address (a full load), which carries the policy with 'wasm-unsafe-eval'.
				</p>
			{/if}

			<div class="toolbar" role="toolbar" aria-label="Scripts">
				{#each scripts as s (s.name)}
					<button type="button" class="button" disabled={!mounted || !!busy} onclick={() => run(s.name, s.fn)}>
						<span aria-hidden="true">{s.glyph}</span>
						{s.name}
					</button>
				{/each}
				{#if lib.renderers.length > 1}
					<label class="renderer">
						Renderer
						<select bind:value={renderer[lib.key]}>
							{#each lib.renderers as r (r)}<option value={r}>{r}</option>{/each}
						</select>
					</label>
				{/if}
			</div>

			<div class="toolbar keys" role="toolbar" aria-label="Keys a phone keyboard lacks">
				{#each keys as k (k.label)}
					<button type="button" class="button" disabled={!mounted} aria-label={k.label} onclick={() => sendKey(k.data)}>
						<span aria-hidden="true">{k.glyph}</span>
						<span class="key-label">{k.label}</span>
					</button>
				{/each}
			</div>

			<p class="status" role="status">
				{#if busy}Running {busy}…{:else if result}{result}{:else if mounted}{lib.label}, renderer {mounted.renderer}{:else if !mountError}Loading {lib.label}…{/if}
				{#if lastInput}<span class="meta">Last input: <code>{lastInput}</code></span>{/if}
			</p>
			{#if mountError}<p class="error" role="alert">{mountError}</p>{/if}

			<div class="term" bind:this={host} data-testid="terminal-host"></div>
		</div>
	{/if}
</div>

<style>
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-m);
	}
	.lede,
	.meta {
		color: var(--ink-dim);
	}
	.meta {
		font-size: var(--text-s);
	}
	.tabs {
		display: flex;
		gap: var(--space-xs);
		border-bottom: 1px solid var(--divider);
		flex-wrap: wrap;
	}
	.tab {
		min-height: var(--control-h);
		padding: var(--control-pad-y) var(--control-pad-x);
		border: none;
		border-bottom: 2px solid transparent;
		background: none;
		color: var(--ink);
		font: inherit;
		cursor: pointer;
	}
	.tab[aria-selected='true'] {
		border-bottom-color: var(--accent);
	}
	.panel {
		display: flex;
		flex-direction: column;
		gap: var(--space-s);
	}
	.toolbar {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
		align-items: center;
	}
	.button {
		gap: var(--space-xs);
	}
	.renderer {
		display: inline-flex;
		gap: var(--space-xs);
		align-items: center;
	}
	.status {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-s);
		margin: 0;
		min-height: 1.5em;
	}
	.error {
		color: var(--red);
	}
	.term {
		height: 60vh;
		min-height: 18rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-s);
		overflow: hidden;
	}
	@media (max-width: 640px) {
		.key-label {
			position: absolute;
			width: 1px;
			height: 1px;
			overflow: hidden;
			clip-path: inset(50%);
			white-space: nowrap;
		}
		.term {
			height: 50vh;
		}
	}
</style>

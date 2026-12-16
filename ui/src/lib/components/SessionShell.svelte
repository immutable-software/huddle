<script lang="ts">
	// The session shell panel (IMM-3408, docs/design/session-shell.md section 6): an xterm.js 6.0.0 terminal with the
	// WebGL renderer, joined to the API's relay by ShellClient. Home's no-chrome rule: no heading or intro, only the
	// terminal and a one-line status. The libraries load on this tab only.
	import { onDestroy, onMount } from 'svelte';
	import { ShellClient, shellPath, shellSocketURL, type ShellStatus } from '$lib/shell/client';
	import { StickyKeys, copyTo, pasteFrom } from '$lib/shell/keys';
	import { watchViewport } from '$lib/shell/viewport';
	import ShellKeyBar from './ShellKeyBar.svelte';

	let { projectID, sessionID }: { projectID: string; sessionID: string } = $props();

	let host: HTMLDivElement | undefined = $state();
	let status: ShellStatus = $state({ state: 'connecting' });
	let renderer = $state('');
	let client: ShellClient | null = null;
	let dispose: (() => void) | null = null;
	let root: HTMLDivElement | undefined = $state();
	let panelHeight: number | null = $state(null);
	let ctrl = $state(false);
	let alt = $state(false);
	const sticky = new StickyKeys(() => {
		ctrl = sticky.ctrl;
		alt = sticky.alt;
	});
	let doCopy = () => {};
	let doPaste = () => {};
	let gone = false;

	const reasons: Record<string, string> = {
		exited: 'the shell exited',
		displaced: 'opened in another window',
		idle: 'closed after 10 minutes idle',
		max_age: 'closed after 8 hours',
		terminated: 'the shell was stopped',
		keepalive: 'the connection dropped',
		write_timeout: 'the connection was too slow',
		start_failed: 'the shell could not start',
		revoked: 'access was revoked',
		client: 'closed',
		unreachable: 'the shell is unreachable',
		forbidden: 'you may not open a shell here'
	};
	const label = $derived.by(() => {
		switch (status.state) {
			case 'connecting':
				return 'Connecting…';
			case 'starting':
				return 'Starting the shell…';
			case 'ready':
				return 'Connected';
			case 'reconnecting':
				return 'Reconnecting…';
			default: {
				const why = status.reason ? (reasons[status.reason] ?? status.reason) : '';
				const code = status.code !== undefined ? ` (exit ${status.code})` : '';
				return `Closed${why ? `: ${why}` : ''}${code}`;
			}
		}
	});

	function cssVar(el: HTMLElement, name: string, fallback: string): string {
		return getComputedStyle(el).getPropertyValue(name).trim() || fallback;
	}

	// A token such as --page is light-dark(a, b); resolve it to the colour in force by reading the computed `color` of
	// a probe that uses it. Empty when the token is unset, so xterm keeps its own default.
	function tokenColour(el: HTMLElement, name: string): string | undefined {
		const probe = document.createElement('span');
		probe.style.color = `var(${name})`;
		probe.style.display = 'none';
		el.appendChild(probe);
		const c = getComputedStyle(probe).color;
		probe.remove();
		return c || undefined;
	}

	function termTheme(el: HTMLElement) {
		return { background: tokenColour(el, '--page'), foreground: tokenColour(el, '--ink'), cursor: tokenColour(el, '--ink') };
	}

	onMount(async () => {
		const el = host;
		if (!el) return;
		const [{ Terminal }, { FitAddon }, { Unicode11Addon }, { WebLinksAddon }] = await Promise.all([
			import('@xterm/xterm'),
			import('@xterm/addon-fit'),
			import('@xterm/addon-unicode11'),
			import('@xterm/addon-web-links'),
			import('@xterm/xterm/css/xterm.css')
		]);
		if (gone) return;
		const term = new Terminal({
			allowProposedApi: true,
			fontFamily: cssVar(el, '--font-mono', 'monospace'),
			fontSize: 13,
			scrollback: 10_000,
			cursorBlink: true,
			theme: termTheme(el)
		});
		// Follow the system setting and a forced data-theme on <html>.
		const retheme = () => (term.options.theme = termTheme(el));
		const mq = window.matchMedia('(prefers-color-scheme: dark)');
		mq.addEventListener('change', retheme);
		const mo = new MutationObserver(retheme);
		mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
		const fit = new FitAddon();
		term.loadAddon(fit);
		term.loadAddon(new Unicode11Addon());
		term.unicode.activeVersion = '11';
		term.loadAddon(new WebLinksAddon((_e, uri) => window.open(uri, '_blank', 'noopener,noreferrer')));
		term.open(el);
		renderer = 'dom';
		try {
			const { WebglAddon } = await import('@xterm/addon-webgl');
			const gl = new WebglAddon();
			// On context loss the addon is disposed and xterm falls back to its DOM renderer.
			gl.onContextLoss(() => {
				gl.dispose();
				renderer = 'dom';
			});
			term.loadAddon(gl);
			renderer = 'webgl';
		} catch {
			renderer = 'dom';
		}
		const c = new ShellClient({
			url: shellSocketURL(shellPath(projectID, sessionID)),
			term,
			onStatus: (s) => (status = s)
		});
		client = c;
		const sub = term.onData((d) => c.input(sticky.data(d)));
		doCopy = () => void copyTo(term.getSelection(), (t) => navigator.clipboard.writeText(t));
		doPaste = () => void pasteFrom(() => navigator.clipboard.readText(), (t) => term.paste(t));
		term.attachCustomKeyEventHandler((e) => {
			if (e.type === 'keydown' && e.ctrlKey && e.shiftKey && (e.code === 'KeyC' || e.code === 'KeyV')) {
				if (e.code === 'KeyC') doCopy();
				else doPaste();
				return false;
			}
			return true;
		});
		const sizeSub = term.onResize(({ cols, rows }) => c.resize(cols, rows));
		const refit = () => {
			try {
				fit.fit();
			} catch {
				// Hidden or zero-sized: the next resize fits it.
			}
		};
		const ro = new ResizeObserver(refit);
		ro.observe(el);
		refit();
		const vv = window.visualViewport;
		const stopViewport = vv
			? watchViewport(
					vv,
					() => ({ top: root?.getBoundingClientRect().top ?? 0, layoutHeight: window.innerHeight }),
					(h) => (panelHeight = h),
					() => requestAnimationFrame(refit)
				)
			: () => {};
		c.resize(term.cols, term.rows);
		c.connect();
		term.focus();
		dispose = () => {
			ro.disconnect();
			stopViewport();
			mq.removeEventListener('change', retheme);
			mo.disconnect();
			sub.dispose();
			sizeSub.dispose();
			c.close();
			term.dispose();
		};
	});

	onDestroy(() => {
		gone = true;
		dispose?.();
		client = null;
	});
</script>

<div class="shell" data-testid="session-shell" bind:this={root} style:height={panelHeight === null ? null : `${panelHeight}px`}>
	<div class="term" bind:this={host} data-testid="shell-terminal" data-renderer={renderer}></div>
	<ShellKeyBar {sticky} {ctrl} {alt} onsend={(d) => client?.input(d)} oncopy={() => doCopy()} onpaste={() => doPaste()} />
	<div class="status" role="status" data-testid="shell-status" data-state={status.state}>
		<span class="label">{label}</span>
		{#if status.state === 'closed'}
			<button type="button" class="btn" onclick={() => client?.restart()} data-testid="shell-reopen">
				<svg viewBox="0 0 24 24" width="14" height="14" aria-hidden="true" focusable="false"><path d="M20 12a8 8 0 1 1-2.5-5.8M20 4v4h-4" /></svg>
				Reopen
			</button>
		{:else}
			<button type="button" class="btn" onclick={() => client?.close()} data-testid="shell-close">
				<svg viewBox="0 0 24 24" width="14" height="14" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" /></svg>
				Close shell
			</button>
		{/if}
	</div>
</div>

<style>
	.shell {
		display: flex;
		flex-direction: column;
		min-width: 0;
		height: calc(100dvh - 8rem);
		min-height: 14rem;
	}

	.term {
		flex: 1;
		min-height: 0;
		padding: 0.25rem;
		background: var(--page);
		border: 1px solid var(--border);
		border-radius: 0.35rem;
		overflow: hidden;
	}

	.status {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		padding-top: 0.25rem;
		font-size: var(--text-s, 0.85rem);
		color: var(--ink-dim);
	}

	.btn {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
		padding: 0.1rem 0.5rem;
		font: inherit;
		color: inherit;
		background: none;
		border: 1px solid var(--border);
		border-radius: 0.35rem;
		cursor: pointer;
	}

	.btn:hover {
		background: var(--hover);
	}

	.btn svg {
		fill: none;
		stroke: currentColor;
		stroke-width: 1.8;
		stroke-linecap: round;
		stroke-linejoin: round;
	}
</style>

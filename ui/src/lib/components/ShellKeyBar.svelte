<script lang="ts">
	// The phone key bar of the session shell (IMM-3409): keys a soft keyboard lacks, with sticky Ctrl and Alt, plus
	// Copy and Paste. It only emits bytes (`onsend`); the byte tables and stickiness live in $lib/shell/keys.
	import type { StickyKeys, KeyName } from '$lib/shell/keys';

	let {
		sticky,
		ctrl,
		alt,
		onsend,
		oncopy,
		onpaste
	}: { sticky: StickyKeys; ctrl: boolean; alt: boolean; onsend: (data: string) => void; oncopy: () => void; onpaste: () => void } = $props();

	const keys: { k: KeyName; label: string; title: string }[] = [
		{ k: 'esc', label: 'Esc', title: 'Escape' },
		{ k: 'tab', label: 'Tab', title: 'Tab' },
		{ k: 'left', label: '←', title: 'Left arrow' },
		{ k: 'down', label: '↓', title: 'Down arrow' },
		{ k: 'up', label: '↑', title: 'Up arrow' },
		{ k: 'right', label: '→', title: 'Right arrow' },
		{ k: 'home', label: 'Home', title: 'Home' },
		{ k: 'end', label: 'End', title: 'End' },
		{ k: 'pipe', label: '|', title: 'Pipe' },
		{ k: 'tilde', label: '~', title: 'Tilde' },
		{ k: 'slash', label: '/', title: 'Slash' },
		{ k: 'dash', label: '-', title: 'Dash' }
	];

	// Keep focus in the terminal: a button press must not blur it and drop the soft keyboard.
	const keep = (e: Event) => e.preventDefault();
</script>

<div class="keybar" role="toolbar" aria-label="Terminal keys" data-testid="shell-keybar">
	<button type="button" class="key mod" class:on={ctrl} aria-pressed={ctrl} title="Ctrl (sticky)" onpointerdown={keep} onclick={() => sticky.toggle('ctrl')} data-testid="key-ctrl">Ctrl</button>
	<button type="button" class="key mod" class:on={alt} aria-pressed={alt} title="Alt (sticky)" onpointerdown={keep} onclick={() => sticky.toggle('alt')} data-testid="key-alt">Alt</button>
	{#each keys as { k, label, title } (k)}
		<button type="button" class="key" {title} aria-label={title} onpointerdown={keep} onclick={() => onsend(sticky.key(k))} data-testid={`key-${k}`}>{label}</button>
	{/each}
	<button type="button" class="key" title="Copy selection" aria-label="Copy selection" onpointerdown={keep} onclick={oncopy} data-testid="key-copy">⧉ Copy</button>
	<button type="button" class="key" title="Paste" aria-label="Paste" onpointerdown={keep} onclick={onpaste} data-testid="key-paste">⎘ Paste</button>
</div>

<style>
	.keybar {
		display: flex;
		gap: 0.25rem;
		padding: 0.25rem 0;
		overflow-x: auto;
		scrollbar-width: none;
	}

	.key {
		flex: none;
		min-width: 2rem;
		padding: 0.15rem 0.5rem;
		font: inherit;
		font-size: var(--text-s, 0.85rem);
		color: inherit;
		background: none;
		border: 1px solid var(--border);
		border-radius: 0.35rem;
		cursor: pointer;
		touch-action: manipulation;
	}

	.key:hover {
		background: var(--hover);
	}

	.mod.on {
		color: var(--page);
		background: var(--ink);
	}
</style>

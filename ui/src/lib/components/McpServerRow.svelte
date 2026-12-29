<script lang="ts" module>
	/** One entry of a row's ⋯ menu. A `href` makes it a link (Manage in Settings). */
	export type McpRowItem = {
		id: string;
		label: string;
		glyph: string;
		danger?: boolean;
		href?: string;
		disabled?: boolean;
		run?: () => void;
	};
</script>

<script lang="ts">
	import { MenuButton } from '$lib/menuButton.svelte';
	import type { McpStatus } from '$lib/mcpStatus';

	/**
	 * One MCP server as one compact row that never wraps (IMM-3631, the Headers rows' look of IMM-3625): a status dot,
	 * the name (monospace, truncated), the host (truncated), a status badge where the status means something, a tier chip
	 * for an inherited server, an Enabled switch, and a ⋯ menu that holds every other action. Shared by the personal,
	 * project, organization and install lists. The row holds no sign-in kind text: that lives in the menu and the form.
	 */
	let {
		name,
		host,
		status,
		tier = '',
		tierTitle = undefined,
		enabled,
		switchLabel = 'Enabled',
		showSwitch = true,
		switchDisabled = false,
		switchTitle = undefined,
		dim = false,
		items = [],
		busy = false,
		toolCount = undefined,
		onswitch,
		onopen = undefined
	}: {
		name: string;
		host: string;
		status: McpStatus;
		/** A chip for an inherited server ("Install", "Org"). */
		tier?: string;
		/** What the chip means (an install server is always on for an organization's projects). */
		tierTitle?: string;
		enabled: boolean;
		/** "Enabled", or "Use in this project" for an inherited server. */
		switchLabel?: string;
		showSwitch?: boolean;
		switchDisabled?: boolean;
		/** Why the switch is off and cannot be turned on. */
		switchTitle?: string;
		dim?: boolean;
		items?: McpRowItem[];
		busy?: boolean;
		/** The server's tool count from its last listing; undefined where the tier has no tools listing (nothing shows). */
		toolCount?: number;
		onswitch?: (on: boolean) => void;
		/** Tapping the name and host opens the server's Edit form (IMM-3635); omitted for an inherited server. */
		onopen?: () => void;
	} = $props();

	const MARGIN = 8;
	const MENU_W = 208;
	const mb = new MenuButton({
		popover: true,
		closeOnScroll: true,
		closeOnResize: true,
		// Placed through the CSSOM, not a style attribute (the app's style-src is self).
		place: (menu, r) => {
			const left = Math.max(MARGIN, Math.min(r.right - MENU_W, window.innerWidth - menu.offsetWidth - MARGIN));
			const below = r.bottom + 2;
			const top = below + menu.offsetHeight + MARGIN > window.innerHeight ? Math.max(MARGIN, r.top - menu.offsetHeight - 2) : below;
			menu.style.setProperty('left', `${Math.round(left)}px`);
			menu.style.setProperty('top', `${Math.round(top)}px`);
		}
	});
	const uid = $props.id();

	function pick(it: McpRowItem) {
		mb.close(!it.href);
		it.run?.();
	}
</script>

<div class="row" class:dim data-testid="mcp-row">
	<span class="dot {status.kind}" title={status.title} role="img" aria-label={status.title}></span>
	{#if onopen}
		<button type="button" class="open" aria-label="Edit {name}" title="Edit" disabled={busy} onclick={onopen}>
			<code class="name" title={name}>{name}</code>
			<span class="host" title={host}>{host}</span>
		</button>
	{:else}
		<code class="name" title={name}>{name}</code>
		<span class="host" title={host}>{host}</span>
	{/if}
	{#if tier}<span class="chip tier" title={tierTitle}>{tier}</span>{/if}
	{#if status.label}<span class="chip {status.kind}" title={status.title}>{status.label}</span>{/if}
	{#if toolCount !== undefined && status.kind !== 'unreachable'}
		<span class="count" class:zero={toolCount === 0} title="{toolCount} {toolCount === 1 ? 'tool' : 'tools'}" data-testid="mcp-tool-count"
			>{toolCount}{' '}<span class="cword">{toolCount === 1 ? 'tool' : 'tools'}</span></span
		>
	{/if}
	<span class="spacer"></span>
	{#if showSwitch}
		<button
			type="button"
			role="switch"
			class="switch"
			class:on={enabled}
			aria-checked={enabled}
			aria-label="{switchLabel} {name}"
			disabled={busy || switchDisabled}
			title={switchDisabled ? switchTitle : undefined}
			onclick={() => onswitch?.(!enabled)}
		>
			<span class="track" aria-hidden="true"><span class="knob"></span></span>
			<span class="stext" aria-hidden="true">{switchLabel}</span>
		</button>
	{/if}
	{#if items.length > 0}
		<button
			type="button"
			bind:this={mb.trigger}
			class="more"
			aria-haspopup="menu"
			aria-expanded={mb.open}
			aria-controls={mb.open ? `${uid}-menu` : undefined}
			aria-label="Actions for {name}"
			title="Actions"
			onclick={() => mb.toggle('first')}
			onkeydown={mb.onTriggerKey}><span aria-hidden="true">⋯</span></button
		>
		{#if mb.open}
			<div bind:this={mb.menu} id="{uid}-menu" class="menu" popover="manual" role="menu" aria-label="Actions for {name}" tabindex="-1" onkeydown={mb.onMenuKey}>
				{#each items as it (it.id)}
					{#if it.href}
						<a role="menuitem" tabindex="-1" class="item" href={it.href} data-testid="mcp-menu-{it.id}" onclick={() => pick(it)}
							><span class="glyph" aria-hidden="true">{it.glyph}</span>{it.label}</a
						>
					{:else}
						<button
							type="button"
							role="menuitem"
							tabindex="-1"
							class="item"
							class:danger={it.danger}
							disabled={busy || it.disabled}
							data-testid="mcp-menu-{it.id}"
							onclick={() => pick(it)}><span class="glyph" aria-hidden="true">{it.glyph}</span>{it.label}</button
						>
					{/if}
				{/each}
			</div>
		{/if}
	{/if}
</div>

<style>
	.row {
		display: flex;
		align-items: center;
		gap: var(--space-s);
		flex-wrap: nowrap;
		min-width: 0;
		width: 100%;
		min-height: var(--row-h);
	}

	.row.dim .name,
	.row.dim .host {
		opacity: 0.65;
	}

	.dot {
		flex: none;
		width: 0.6rem;
		height: 0.6rem;
		border-radius: 50%;
		border: 2px solid var(--ink-dim);
		box-sizing: border-box;
	}
	.dot.connected {
		background: var(--tone-green, var(--ink));
		border-color: var(--tone-green, var(--ink));
	}
	.dot.ok {
		background: var(--tone-green, var(--ink));
		border-color: var(--tone-green, var(--ink));
	}
	.dot.disabled {
		background: var(--ink-dim);
	}
	.dot.signin {
		background: var(--tone-amber);
		border-color: var(--tone-amber);
	}
	.dot.expired,
	.dot.unreachable {
		background: var(--tone-red);
		border-color: var(--tone-red);
	}

	.name {
		flex: 0 1 auto;
		min-width: 3rem;
		font-family: var(--font-mono);
		font-weight: var(--font-semibold);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.host {
		flex: 1 1 0;
		min-width: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.open {
		flex: 1 1 0;
		display: flex;
		align-items: center;
		gap: var(--space-s);
		min-width: 0;
		min-height: var(--control-h);
		padding: 0;
		border: 0;
		background: none;
		color: inherit;
		font: inherit;
		text-align: left;
		cursor: pointer;
	}
	.open:focus-visible {
		outline: 2px solid var(--focus-ring);
		outline-offset: 2px;
	}

	.spacer {
		flex: 0 0 0;
	}

	.chip {
		flex: none;
		padding: 0 0.45rem;
		border: 1px solid currentColor;
		border-radius: 999px;
		font-size: var(--text-s);
		white-space: nowrap;
	}
	.chip.tier {
		color: var(--ink-dim);
		border-color: var(--border);
	}
	.chip.connected {
		color: var(--tone-green, inherit);
	}
	.chip.disabled {
		color: var(--ink-dim);
		border-color: var(--border);
	}
	.chip.signin {
		color: var(--tone-amber);
	}
	.chip.expired,
	.chip.unreachable {
		color: var(--tone-red);
	}
	.count {
		flex: none;
		color: var(--ink-dim);
		font-size: var(--text-s);
		white-space: nowrap;
	}
	.count.zero {
		color: var(--tone-amber);
	}

	/* On a phone the badge words go (the dot keeps the meaning, and the title and the menu say the rest). */
	@media (max-width: 520px) {
		.chip.connected,
		.chip.signin,
		.chip.disabled,
		.chip.unreachable,
		.stext,
		.cword {
			display: none;
		}
	}

	.switch,
	.more {
		flex: none;
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		min-height: var(--control-h);
		padding: 0;
		border: 0;
		background: none;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}
	.more {
		justify-content: center;
		min-width: var(--control-h);
		padding: 0 0.4rem;
		border-radius: var(--radius-s);
		font-weight: var(--font-semibold);
	}
	.more:hover {
		background: var(--selected);
	}
	.switch:focus-visible,
	.more:focus-visible {
		outline: 2px solid var(--focus-ring);
		outline-offset: 2px;
	}
	.switch:disabled {
		opacity: 0.6;
		cursor: default;
	}

	.track {
		position: relative;
		width: 2.1rem;
		height: 1.15rem;
		border: 1px solid var(--ink-dim);
		border-radius: 999px;
		/* Off must read as a switch on the row's own surface: a tinted track, not a bare knob. */
		background: color-mix(in srgb, var(--ink-dim) 22%, transparent);
		box-sizing: border-box;
		flex: none;
	}
	.switch.on .track {
		background: var(--accent);
		border-color: var(--accent);
	}
	.knob {
		position: absolute;
		top: 50%;
		left: 0.12rem;
		width: 0.75rem;
		height: 0.75rem;
		border-radius: 50%;
		background: var(--ink-dim);
		transform: translateY(-50%);
		transition: left 0.12s;
	}
	.switch.on .knob {
		left: calc(100% - 0.87rem);
		background: var(--surface);
	}

	.menu {
		position: fixed;
		inset: auto;
		margin: 0;
		min-width: 13rem;
		display: grid;
		padding: 0.25rem;
		border: var(--edge-width) solid var(--border);
		border-radius: var(--radius-s);
		background: var(--surface-raised);
		color: var(--ink);
		box-shadow: var(--shadow-card);
		z-index: 40;
	}
	.item {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		font: inherit;
		text-align: left;
		text-decoration: none;
		min-height: var(--row-h);
		padding: var(--row-pad-y) 0.6rem;
		border: 0;
		border-radius: var(--radius-s);
		background: none;
		color: inherit;
		cursor: pointer;
	}
	.item:hover,
	.item:focus-visible {
		background: var(--selected);
	}
	.item:disabled {
		opacity: 0.6;
		cursor: default;
	}
	.item.danger {
		color: var(--red);
	}
	.glyph {
		display: inline-block;
		min-width: 1em;
		text-align: center;
		line-height: 1;
	}
</style>

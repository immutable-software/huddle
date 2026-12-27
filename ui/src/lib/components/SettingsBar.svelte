<script lang="ts">
	import { goto } from '$app/navigation';
	import { escMeansBack } from '$lib/sectionMenu';
	import { narrow } from '$lib/narrow.svelte';
	import { orgSelection } from '$lib/orgSelection.svelte';
	import { readLastSession } from '$lib/lastSession';
	import { clearReturn, closeLabel, closeTarget, settingsChrome } from '$lib/settingsExit.svelte';

	/**
	 * The Settings bar (IMM-3618): the crumbs of the open settings page, every level but the last a link, and Close, which
	 * leaves Settings for where the person entered it from. Up to a phone's width the crumbs collapse to `... > Project >
	 * Page`, the `...` listing the levels above. Escape closes on a wide screen, not in a field or a dialog. The shell
	 * draws it above a settings page, in the phone bar on a phone.
	 */
	let { userID = '' }: { userID?: string } = $props();

	const crumbs = $derived(settingsChrome.crumbs ?? []);
	const phone = $derived(narrow.current);
	const shown = $derived(phone && crumbs.length > 2 ? crumbs.slice(-2) : crumbs);
	const hidden = $derived(phone && crumbs.length > 2 ? crumbs.slice(0, -2) : []);
	// The ... menu lists the hidden levels nearest first (the one just above the first shown crumb on top).
	const hiddenNearest = $derived([...hidden].reverse());
	let open = $state(false);

	const target = $derived.by(() => closeTarget(userID ? (readLastSession(userID, orgSelection.selectedID)?.session ?? null) : null));
	const label = $derived(closeLabel(target.href, target.label));

	async function close() {
		const t = closeTarget(userID ? (readLastSession(userID, orgSelection.selectedID)?.session ?? null) : null);
		clearReturn();
		await goto(t.href);
		if (t.scroll > 0) requestAnimationFrame(() => window.scrollTo(0, t.scroll));
	}

	function onKey(e: KeyboardEvent) {
		if (open && e.key === 'Escape') {
			open = false;
			e.preventDefault();
			return;
		}
		if (phone || !escMeansBack(e)) return;
		e.preventDefault();
		void close();
	}
</script>

<svelte:window onkeydown={onKey} />

{#if crumbs.length}
	<div class="bar" data-testid="settings-bar">
		<nav aria-label="Breadcrumb" class="crumbs" data-testid="settings-crumbs">
			<ol>
				{#if hidden.length}
					<li>
						<button type="button" class="more" aria-label="Show the levels above" aria-expanded={open} aria-haspopup="true" onclick={() => (open = !open)}>…</button>
						{#if open}
							<ul class="levels" data-testid="settings-levels">
								{#each hiddenNearest as c (c.label)}
									<li>{#if c.href}<a href={c.href} onclick={() => (open = false)}>{c.label}</a>{:else}<span>{c.label}</span>{/if}</li>
								{/each}
							</ul>
						{/if}
					</li>
				{/if}
				{#each shown as c, i (c.label + i)}
					{@const last = i === shown.length - 1}
					<li>
						{#if last || !c.href}<span class="item" aria-current={last ? 'page' : undefined}>{c.label}</span>{:else}<a href={c.href}>{c.label}</a>{/if}
					</li>
				{/each}
			</ol>
		</nav>
		<button type="button" class="close" data-testid="settings-close" aria-label={phone ? `Close settings, back to ${label}` : undefined} aria-keyshortcuts={phone ? undefined : 'Escape'} onclick={close}>
			<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" /></svg>
			{#if !phone}<span>Close</span><span class="dest">· back to {label}</span>{/if}
		</button>
	</div>
{/if}

<style>
	.bar {
		display: flex;
		align-items: center;
		gap: var(--space-s, 0.5rem);
		min-width: 0;
	}
	.crumbs {
		flex: 1 1 auto;
		min-width: 0;
		font-size: 0.85rem;
		color: var(--ink-dim);
	}
	ol {
		display: flex;
		align-items: center;
		margin: 0;
		padding: 0;
		list-style: none;
		min-width: 0;
	}
	li {
		position: relative;
		display: flex;
		align-items: center;
		min-width: 0;
	}
	ol > li + li::before {
		content: '›';
		padding: 0 0.4rem;
	}
	a {
		color: inherit;
		text-decoration: none;
	}
	a:hover,
	a:focus-visible {
		text-decoration: underline;
	}
	.item {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	[aria-current='page'] {
		color: var(--ink);
		font-weight: 600;
	}
	.more,
	.close {
		display: inline-flex;
		align-items: center;
		gap: 0.35rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}
	.more {
		padding: 0 0.4rem;
		min-height: 1.6rem;
	}
	.close {
		flex: none;
		min-height: var(--touch, 44px);
		padding: 0 0.6rem;
		font-size: 0.85rem;
	}
	.close:hover,
	.more:hover {
		background: var(--hover);
	}
	.dest {
		color: var(--ink-dim);
		max-width: 16rem;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.levels {
		position: absolute;
		top: 100%;
		left: 0;
		z-index: 20;
		display: grid;
		min-width: 12rem;
		margin: 0.25rem 0 0;
		padding: 0.25rem;
		list-style: none;
		border: 1px solid var(--border);
		border-radius: var(--radius-xs);
		background: var(--page);
	}
	.levels a,
	.levels span {
		display: block;
		padding: 0.5rem;
	}
</style>

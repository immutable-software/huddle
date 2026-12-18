<script lang="ts">
	import type { Snippet } from 'svelte';
	import { userDirectory } from '$lib/userDirectory.svelte';
	import { Avatar } from '@andrewmyhre/web-base-ui';
	import { SvelteSet } from 'svelte/reactivity';
	import { narrow } from '$lib/narrow.svelte';

	/**
	 * One session row of the side menu (IMM-3305, slice of IMM-3288): the avatar (stacked when several people are in the
	 * session), the name, and the last user message on a second line, one line cropped with an ellipsis. `chips` (right
	 * side; the PR, branch and issue chips of the other slices) and `actions` (the hover quick actions, IMM-3128) are
	 * slots; `state`, `meta` and `trailing` are where the list puts its state pip, details line and time. On desktop a
	 * click on the row opens the session and there is no > mark. On a phone there are no chips, and a > mark at the
	 * right, inside the row, shows that a tap opens it.
	 */
	let {
		name,
		title = name,
		href,
		participants = [],
		lastMessage = '',
		selected = false,
		mobile = narrow.current,
		onopen,
		state,
		meta,
		trailing,
		chips,
		actions
	}: {
		/** The session's name. */
		name: string;
		/** The tooltip of the name; the name itself by default. */
		title?: string;
		/** Where the row goes. */
		href: string;
		/** The subjects of the people in the session (the owner first); several make a stack of avatars. */
		participants?: readonly string[];
		/** The last user message (`last_message`, IMM-3303); the line is left out when empty. */
		lastMessage?: string;
		selected?: boolean;
		/** Phone layout: no chips, a > mark. Follows the window by default. */
		mobile?: boolean;
		/** A click on the row. */
		onopen?: (e: MouseEvent) => void;
		state?: Snippet;
		meta?: Snippet;
		trailing?: Snippet;
		chips?: Snippet;
		actions?: Snippet;
	} = $props();

	const MAX_AVATARS = 3;
	$effect(() => userDirectory.want(participants));
	const shown = $derived(participants.slice(0, MAX_AVATARS));
	const more = $derived(participants.length - shown.length);
	// Pictures that failed to load (the shared Avatar has no error fallback): those rows show initials.
	const broken = new SvelteSet<string>();
	const pictureOf = (subject: string): string => {
		const url = userDirectory.avatar(subject);
		return url && !broken.has(url) ? url : '';
	};
	function markBroken(url: string): void {
		if (url) broken.add(url);
	}
	function initials(subject: string): string {
		const who = userDirectory.user(subject)?.name.trim() || subject.replace(/^token:/, '');
		const words = who.split(/[\s@._-]+/).filter(Boolean);
		return ((words[0]?.[0] ?? '?') + (words.length > 1 ? words[words.length - 1][0] : '')).toUpperCase();
	}
</script>

<div class="srow" data-testid="session-row" class:mobile>
	<a class="row" data-acc-item {href} aria-current={selected ? 'true' : undefined} onclick={(e) => onopen?.(e)}>
		{@render state?.()}
		{#if shown.length > 0}
			<span class="avatars" data-testid="row-avatars" class:stack={shown.length > 1}>
				{#each shown as s (s)}
					<span class="avatar" data-testid="row-avatar" title={userDirectory.title(s) ?? userDirectory.author(s)} aria-hidden="true" onerrorcapture={() => markBroken(pictureOf(s))}>
						{#if pictureOf(s)}<Avatar name={userDirectory.author(s)} avatar={pictureOf(s)} size={24} />{:else}{initials(s)}{/if}
					</span>
				{/each}
				{#if more > 0}<span class="avatar more" data-testid="row-avatar-more" aria-hidden="true">+{more}</span>{/if}
			</span>
			{#if participants.length > 1}<span class="visually-hidden">{participants.length} people</span>{/if}
		{/if}
		<span class="text">
			<span class="line1" {title}><span class="name">{name}</span></span>
			{#if lastMessage}<span class="last" data-testid="row-last-message" title={lastMessage}>{lastMessage}</span>{/if}
			{@render meta?.()}
		</span>
		{@render trailing?.()}
		{#if mobile}
			<span class="open" data-testid="row-open" aria-hidden="true"><svg viewBox="0 0 24 24" width="16" height="16" focusable="false"><path d="M9 6l6 6-6 6" /></svg></span>
		{/if}
	</a>
	{#if !mobile && chips}<span class="chips" data-testid="row-chips">{@render chips()}</span>{/if}
	{#if !mobile && actions}<span class="actions" data-testid="row-actions">{@render actions()}</span>{/if}
</div>

<style>
	.srow {
		/* The width the quick actions take at the right edge; the chips move left by it (RowChips offset). */
		--actions-w: 4.5rem;
		position: relative;
		display: flex;
		align-items: center;
		min-width: 0;
	}

	.row {
		display: flex;
		flex: 1 1 auto;
		gap: 0.5rem;
		align-items: center;
		min-width: 0;
		min-height: var(--touch, 44px);
		padding: 0.4rem 0.75rem;
		color: inherit;
		text-decoration: none;
	}

	.row:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: -2px;
	}

	/* The current session (IMM-3486): the defaults are the --selected wash and the 3px accent bar; Blush tints it and adds
	   a quiet glow. */
	.row[aria-current='true'] {
		background: var(--row-active);
		box-shadow: var(--row-active-shadow);
	}

	.avatars {
		display: inline-flex;
		flex: none;
		align-items: center;
	}

	.avatar {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 1.5rem;
		height: 1.5rem;
		border-radius: 50%;
		border: var(--edge-control, 1px) solid var(--surface);
		background: var(--tone-gray);
		color: var(--ink);
		font-size: 0.6rem;
		font-weight: 600;
		overflow: hidden;
	}

	.avatar :global(img) {
		border-radius: 50%;
		object-fit: cover;
	}

	.stack .avatar + .avatar {
		margin-left: -0.5rem;
	}

	.text {
		display: grid;
		flex: 1 1 auto;
		min-width: 0;
	}

	.line1 {
		display: block;
		min-width: 0;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
	}

	.last {
		display: block;
		min-width: 0;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
		font-size: 0.75rem;
		color: var(--ink-dim);
	}

	.name {
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	.chips {
		position: relative;
		z-index: 1;
	}

	.chips,
	.actions {
		display: inline-flex;
		flex: none;
		align-items: center;
		gap: 0.25rem;
		padding-right: 0.5rem;
	}

	/* The quick actions overlay the row's right edge, so showing them never reflows the row. */
	.actions {
		position: absolute;
		top: 50%;
		right: 0;
		z-index: 2;
		transform: translateY(-50%);
	}

	.open {
		display: inline-flex;
		flex: none;
		align-items: center;
		color: var(--ink-dim);
	}

	.open svg {
		fill: none;
		stroke: currentColor;
		stroke-width: 2;
		stroke-linecap: round;
		stroke-linejoin: round;
	}
</style>

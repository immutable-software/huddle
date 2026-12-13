<script lang="ts">
	import { onMount } from 'svelte';
	import type { SessionPullRequest } from '$lib/api';
	import { narrow } from '$lib/narrow.svelte';
	import PullRequestChip from '$lib/components/PullRequestChip.svelte';

	/**
	 * The chips of a session row (IMM-3308, slice of IMM-3288): the pull request, the branch, the linked issue and the
	 * labels. At rest they overlap, each offset a few pixels and stacked, taking little width. While the row is hovered
	 * or has keyboard focus (`data-fanned`), they slide out to the left, over the row's name and message text and not
	 * into the row's layout, and each chip can be read and clicked on its own; they close again on leave. On touch the
	 * first tap on the chips fans them out and a second tap follows the chip. Reduced motion: no animation, still
	 * separate when fanned. Desktop only: a phone shows none (the > mark opens the session). The chip colours are theme
	 * tokens.
	 */
	let {
		pr,
		branch = '',
		issue,
		labels = [],
		offset = false,
		mobile = narrow.current
	}: {
		pr?: SessionPullRequest | null;
		/** The branch name, copied on a click (the row has no repository of its own). */
		branch?: string;
		/** The linked issue: its key and an https link; with no link (url empty) the chip is the key alone. */
		issue?: { key: string; url: string } | null;
		/** The labels of the session (IMM-3301) with the name of their colour token (blue, green, ...). */
		labels?: readonly { name: string; color?: string }[];
		/** The row shows the quick actions at its right edge (IMM-3128): while fanned, the stack moves left to make room. */
		offset?: boolean;
		/** Phone layout: no chips. Follows the window by default. */
		mobile?: boolean;
	} = $props();

	const TONES = ['blue', 'green', 'amber', 'purple', 'teal', 'pink', 'gray', 'red', 'orange'];
	const tone = (c?: string) => (c && TONES.includes(c) ? c : 'gray');
	const issueSafe = $derived(!!issue && /^https:\/\/[^/\s]+\/\S*$/.test(issue.url));
	const issueShown = $derived(!!issue && (issueSafe || issue.url === ''));
	const prSafe = $derived(!!pr && /^https:\/\/github\.com\/[^/\s]+\/[^/\s]+\/pull\/\d+$/.test(pr.url));
	const count = $derived((prSafe ? 1 : 0) + (branch ? 1 : 0) + (issueShown ? 1 : 0) + labels.length);

	let root = $state<HTMLElement>();
	let fanned = $state(false);
	let touch = false;
	let copied = $state(false);

	// The row (or, standing alone, the chips) is what is hovered or focused.
	onMount(() => {
		const host = (root?.closest('[data-testid="session-row"]') as HTMLElement | null) ?? root;
		if (!host) return;
		const enter = (e: PointerEvent) => {
			touch = e.pointerType === 'touch';
			if (!touch) fanned = true;
		};
		const leave = (e: PointerEvent) => {
			if (e.pointerType !== 'touch' && !host.matches(':focus-within')) fanned = false;
		};
		const focusIn = () => (fanned = true);
		const focusOut = (e: FocusEvent) => {
			if (!host.contains(e.relatedTarget as Node | null) && !host.matches(':hover')) fanned = false;
		};
		const outside = (e: PointerEvent) => {
			if (e.pointerType === 'touch' && !host.contains(e.target as Node)) fanned = false;
		};
		host.addEventListener('pointerenter', enter);
		host.addEventListener('pointerleave', leave);
		host.addEventListener('focusin', focusIn);
		host.addEventListener('focusout', focusOut);
		document.addEventListener('pointerdown', outside);
		return () => {
			host.removeEventListener('pointerenter', enter);
			host.removeEventListener('pointerleave', leave);
			host.removeEventListener('focusin', focusIn);
			host.removeEventListener('focusout', focusOut);
			document.removeEventListener('pointerdown', outside);
		};
	});

	function pointerdown(e: PointerEvent) {
		touch = e.pointerType === 'touch';
	}
	/** Touch: the first tap only fans the chips out. */
	function clickcapture(e: MouseEvent) {
		if (touch && !fanned) {
			e.preventDefault();
			e.stopPropagation();
			fanned = true;
		}
	}
	async function copy() {
		try {
			await navigator.clipboard.writeText(branch);
			copied = true;
			setTimeout(() => (copied = false), 1500);
		} catch {
			// Clipboard refused: the name is still on the chip to select.
		}
	}
</script>

{#if !mobile && count > 0}
	<span class="rowchips" bind:this={root} data-testid="row-chip-stack" data-fanned={fanned ? 'true' : 'false'} data-shifted={offset && fanned ? 'true' : 'false'} class:fanned class:shifted={offset && fanned} style:--n={count} role="group" aria-label="Pull request, branch, issue and labels" onpointerdowncapture={pointerdown} onclickcapture={clickcapture}>
		<span class="fan">
			{#if pr && prSafe}<span class="item" data-kind="pr"><PullRequestChip {pr} /></span>{/if}
			{#if branch}
				<span class="item" data-kind="branch">
					<button type="button" class="chip branch" data-testid="row-branch" title={branch} aria-label="Branch {branch}, copy the name" onclick={copy}>{copied ? 'Copied' : branch}</button>
				</span>
			{/if}
			{#if issue && issueShown}
				<span class="item" data-kind="issue">
					{#if issueSafe}
						<a class="chip issue" data-testid="issue-chip" href={issue.url} target="_blank" rel="noopener noreferrer" title="Issue {issue.key}">{issue.key}</a>
					{:else}
						<span class="chip issue" data-testid="issue-chip" role="img" aria-label="Issue {issue.key}" title="Issue {issue.key}">{issue.key}</span>
					{/if}
				</span>
			{/if}
			{#each labels as l (l.name)}
				<span class="item" data-kind="label"><span class="chip label" data-testid="label-chip" data-tone={tone(l.color)} title="Label {l.name}">{l.name}</span></span>
			{/each}
		</span>
	</span>
{/if}

<style>
	/* The slot in the row: a fixed, small width (one chip and an edge of each other), so fanning never reflows the row. */
	.rowchips {
		position: relative;
		display: inline-flex;
		flex: none;
		justify-content: flex-end;
		width: calc(3.5rem + (var(--n) - 1) * 0.8rem);
		height: 1.4rem;
		transition: transform 160ms ease-in-out;
	}

	/* Room for the row's quick actions (--actions-w is the row's): the stack slides left, and still fans out from there. */
	.shifted {
		transform: translateX(calc(-1 * var(--actions-w, 0rem)));
	}

	.fan {
		display: inline-flex;
		flex: none;
		align-items: center;
		padding: 0 0.15rem;
		border-radius: 0.8rem;
		background: transparent;
		transition: background 160ms ease-in-out;
	}

	.fanned .fan {
		background: var(--surface);
		box-shadow: 0 0 0 0.25rem var(--surface);
	}

	.item {
		display: inline-flex;
		min-width: 0;
		max-width: 3.5rem;
		margin-left: -2.7rem;
		overflow: hidden;
		border-radius: 0.6rem;
		background: var(--surface);
		transition:
			max-width 160ms ease-in-out,
			margin-left 160ms ease-in-out;
	}

	.item:first-child {
		margin-left: 0;
	}

	.fanned .item {
		max-width: 12rem;
		margin-left: 0.25rem;
		overflow: visible;
	}

	.fanned .item:first-child {
		margin-left: 0;
	}

	/* At rest the first chip is on top; each next one peeks out from under it. */
	.item:nth-child(1) { z-index: 5; }
	.item:nth-child(2) { z-index: 4; }
	.item:nth-child(3) { z-index: 3; }
	.item:nth-child(4) { z-index: 2; }
	.item:nth-child(n + 5) { z-index: 1; }

	.item :global(a),
	.chip {
		display: inline-block;
		max-width: 100%;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
		font-size: 0.7rem;
		line-height: 1.2;
		padding: 0 0.4rem;
		border: var(--edge-control, 1px) solid var(--border);
		border-radius: 0.6rem;
		background: var(--surface);
		color: var(--ink-dim);
		text-decoration: none;
	}

	button.chip {
		font-family: var(--mono, ui-monospace, monospace);
		cursor: pointer;
	}

	.issue {
		color: var(--tone-blue, var(--ink-dim));
	}

	.label {
		color: var(--ink);
	}

	.label[data-tone='blue'] { border-color: var(--tone-blue); }
	.label[data-tone='green'] { border-color: var(--tone-green); }
	.label[data-tone='amber'] { border-color: var(--tone-amber); }
	.label[data-tone='purple'] { border-color: var(--tone-purple); }
	.label[data-tone='teal'] { border-color: var(--tone-teal); }
	.label[data-tone='pink'] { border-color: var(--tone-pink); }
	.label[data-tone='gray'] { border-color: var(--tone-gray); }
	.label[data-tone='red'] { border-color: var(--tone-red); }
	.label[data-tone='orange'] { border-color: var(--tone-orange); }

	/* A focused chip must be seen whole, even at rest, so it comes to the front. */
	.item:focus-within {
		z-index: 6;
	}

	@media (prefers-reduced-motion: reduce) {
		.rowchips,
		.fan,
		.item {
			transition: none;
		}
	}
</style>

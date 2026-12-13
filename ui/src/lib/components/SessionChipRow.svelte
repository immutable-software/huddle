<script lang="ts">
	import type { SessionPullRequest } from '$lib/api';
	import PullRequestChip from '$lib/components/PullRequestChip.svelte';

	/**
	 * The chips of the open session (IMM-3313), in a row of their own under the top bar, on a phone and a desktop: the
	 * pull request, the issue, the branch and the labels, left aligned and separate (RowChips, the list row's, overlaps
	 * and fans out). Only what the session has is shown, and with none the row is not drawn. A long branch or label is
	 * cut with an ellipsis, and a row too long for the width wraps rather than scrolling sideways. Colours are theme tokens.
	 */
	let {
		pr,
		branch = '',
		issue,
		labels = []
	}: {
		pr?: SessionPullRequest | null;
		/** The branch name, copied on a click. */
		branch?: string;
		/** The linked issue: its key and an https link. */
		issue?: { key: string; url: string } | null;
		/** The labels of the session (IMM-3301) with the name of their colour token. */
		labels?: readonly { name: string; color?: string }[];
	} = $props();

	const TONES = ['blue', 'green', 'amber', 'purple', 'teal', 'pink', 'gray', 'red', 'orange'];
	const tone = (c?: string) => (c && TONES.includes(c) ? c : 'gray');
	const prSafe = $derived(!!pr && /^https:\/\/github\.com\/[^/\s]+\/[^/\s]+\/pull\/\d+$/.test(pr.url));
	const issueSafe = $derived(!!issue && /^https:\/\/[^/\s]+\/\S*$/.test(issue.url));
	const any = $derived(prSafe || issueSafe || !!branch || labels.length > 0);
	let copied = $state(false);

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

{#if any}
	<div class="chips" data-testid="session-chips" role="group" aria-label="Pull request, issue, branch and labels">
		{#if pr && prSafe}<span class="item" data-kind="pr"><PullRequestChip {pr} /></span>{/if}
		{#if issue && issueSafe}
			<span class="item" data-kind="issue"><a class="chip issue" data-testid="issue-chip" href={issue.url} target="_blank" rel="noopener noreferrer" title="Issue {issue.key}">{issue.key}</a></span>
		{/if}
		{#if branch}
			<span class="item branch-item" data-kind="branch">
				<button type="button" class="chip branch" data-testid="session-branch" title={branch} aria-label="Branch {branch}, copy the name" onclick={copy}>{copied ? 'Copied' : branch}</button>
			</span>
		{/if}
		{#each labels as l (l.name)}
			<span class="item" data-kind="label"><span class="chip label" data-testid="label-chip" data-tone={tone(l.color)} title="Label {l.name}">{l.name}</span></span>
		{/each}
	</div>
{/if}

<style>
	.chips {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: flex-start;
		gap: 0.35rem;
		min-width: 0;
		margin: 0 0 var(--space-s, 0.5rem);
		padding: var(--space-xs, 0.25rem) 0;
	}

	.item {
		display: inline-flex;
		min-width: 0;
		max-width: 100%;
	}

	.branch-item {
		max-width: min(14rem, 100%);
	}

	.item :global(a),
	.chip {
		display: inline-block;
		max-width: 100%;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
		font-size: 0.75rem;
		line-height: 1.4;
		padding: 0 0.5rem;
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
</style>

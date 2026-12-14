<script lang="ts">
	import type { SessionPullRequest } from '$lib/api';

	/**
	 * The pips of the open session (IMM-3358), row 2 of the session header, on a phone and a desktop: small outlined chips,
	 * left aligned and separate. The owner's rules:
	 *  - branch: the session has a branch and no pull request yet;
	 *  - pull request, green: the pull request is open;
	 *  - pull request, purple: the pull request was merged in the last 5 minutes (`merged_at`), then the pip goes away;
	 *  - issue: the linked issue's key, grey until the issue's stage is known (IMM-3362, see `stageOf`).
	 * The session's labels follow the pips. With nothing to show the row is not drawn. A long branch or label is cut with
	 * an ellipsis, and a row too long for the width wraps. Colours are theme tokens, so they follow light and dark.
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
		/** The linked issue: its key, a link when known, and later its stage (IMM-3362). */
		issue?: { key: string; url?: string; state?: string } | null;
		/** The labels of the session (IMM-3301) with the name of their colour token. */
		labels?: readonly { name: string; color?: string }[];
	} = $props();

	/** How long a merged pull request keeps its pip. */
	const MERGED_PIP_MS = 5 * 60 * 1000;

	const TONES = ['blue', 'green', 'amber', 'purple', 'teal', 'pink', 'gray', 'red', 'orange'];
	const tone = (c?: string) => (c && TONES.includes(c) ? c : 'gray');
	const PR_URL = /^https:\/\/github\.com\/[^/\s]+\/[^/\s]+\/pull\/\d+$/;
	const prSafe = $derived(!!pr && PR_URL.test(pr.url));
	const issueHref = $derived(issue?.url && /^https:\/\/[^/\s]+\/\S*$/.test(issue.url) ? issue.url : '');

	// The clock the merge rule reads; a timer moves it to the moment the purple pip expires.
	let now = $state(Date.now());
	const mergedAt = $derived(pr?.state === 'merged' && pr.merged_at ? Date.parse(pr.merged_at) : NaN);
	const mergedRecent = $derived(Number.isFinite(mergedAt) && now - mergedAt < MERGED_PIP_MS);
	$effect(() => {
		if (!Number.isFinite(mergedAt)) return;
		now = Date.now();
		const left = mergedAt + MERGED_PIP_MS - Date.now();
		if (left <= 0) return;
		const t = setTimeout(() => (now = Date.now()), left + 50);
		return () => clearTimeout(t);
	});
	const prKind = $derived(!pr || !prSafe ? '' : pr.state === 'open' ? 'open' : mergedRecent ? 'merged' : '');
	const showBranch = $derived(!!branch && !pr);

	/**
	 * The hook for the issue's stage (IMM-3362): the Linear state of `linked_issue`, once the API has it. Until then every
	 * issue is 'none' and grey. The colours for each stage are in the style block.
	 */
	const stageOf = (i?: { state?: string } | null): 'blocked' | 'in_progress' | 'in_review' | 'todo' | 'none' => {
		const s = i?.state;
		return s === 'blocked' || s === 'in_progress' || s === 'in_review' || s === 'todo' ? s : 'none';
	};

	const any = $derived(prKind !== '' || showBranch || !!issue || labels.length > 0);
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
		{#if pr && prKind}
			<span class="item" data-kind="pr">
				<a class="chip pr" data-testid="pr-chip" data-state={prKind} href={pr.url} target="_blank" rel="noopener noreferrer" title="{pr.repository} #{pr.number} {prKind === 'open' ? 'open' : 'merged'}"><svg class="glyph" viewBox="0 0 16 16" width="11" height="11" aria-hidden="true" focusable="false"><path d="M5 3.5a1.5 1.5 0 1 1-3 0 1.5 1.5 0 0 1 3 0zM5 12.5a1.5 1.5 0 1 1-3 0 1.5 1.5 0 0 1 3 0zM14 12.5a1.5 1.5 0 1 1-3 0 1.5 1.5 0 0 1 3 0zM3.5 5v6M12.5 11V7a2 2 0 0 0-2-2H8" /></svg>{pr.number}</a>
			</span>
		{/if}
		{#if issue}
			<span class="item" data-kind="issue">
				{#if issueHref}
					<a class="chip issue" data-testid="issue-chip" data-stage={stageOf(issue)} href={issueHref} target="_blank" rel="noopener noreferrer" title="Issue {issue.key}">{issue.key}</a>
				{:else}
					<span class="chip issue" data-testid="issue-chip" data-stage={stageOf(issue)} title="Issue {issue.key}">{issue.key}</span>
				{/if}
			</span>
		{/if}
		{#if showBranch}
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

	.glyph {
		margin-right: 0.2rem;
		fill: none;
		stroke: currentColor;
		stroke-width: 1.4;
		vertical-align: -1px;
	}

	.chip.pr[data-state='open'] {
		color: var(--tone-green);
	}

	.chip.pr[data-state='merged'] {
		color: var(--tone-purple);
	}

	/* The issue's stage (IMM-3362): grey until the API sends `linked_issue.state`. */
	.chip.issue {
		color: var(--tone-gray);
	}

	.chip.issue[data-stage='blocked'] { color: var(--tone-orange); }
	.chip.issue[data-stage='in_progress'] { color: var(--tone-amber); }
	.chip.issue[data-stage='in_review'] { color: var(--tone-green); }
	.chip.issue[data-stage='todo'] { color: var(--tone-gray); }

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

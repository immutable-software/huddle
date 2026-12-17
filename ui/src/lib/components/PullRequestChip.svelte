<script lang="ts">
	import type { SessionPullRequest } from '$lib/api';

	/**
	 * The GitHub pull request of a session (IMM-2954): its number, state and checks, linking to GitHub. A view only:
	 * the server decides which pull request a session shows. The chip reads `#<num>` only (IMM-3477); state and checks
	 * are its colour, its title and its accessible name. The url
	 * is built by the server from github.com and a validated owner/name; it is shown only when it is https on
	 * github.com, whatever else arrives.
	 */
	let { pr }: { pr: SessionPullRequest } = $props();

	const STATE: Record<string, string> = { open: 'Open', closed: 'Closed', merged: 'Merged' };
	const CHECKS: Record<string, string> = { pending: 'checks running', success: 'checks passed', failure: 'checks failed' };
	const state = $derived(pr.state ? (pr.draft && pr.state === 'open' ? 'Draft' : (STATE[pr.state] ?? '')) : '');
	const checks = $derived(pr.state ? (CHECKS[pr.checks ?? ''] ?? '') : '');
	const safe = $derived(/^https:\/\/github\.com\/[^/\s]+\/[^/\s]+\/pull\/\d+$/.test(pr.url));
	const label = $derived(['#' + pr.number, state, checks].filter(Boolean).join(' · '));
</script>

{#if safe}
	<a class="pr" data-testid="pr-chip" data-state={pr.state ?? ''} data-checks={pr.state ? (pr.checks ?? '') : ''} href={pr.url} target="_blank" rel="noopener noreferrer" title="{pr.repository} {label}" aria-label="Pull request {label}"><svg class="glyph" viewBox="0 0 16 16" width="11" height="11" aria-hidden="true" focusable="false"><path d="M5 3.5a1.5 1.5 0 1 1-3 0 1.5 1.5 0 0 1 3 0zM5 12.5a1.5 1.5 0 1 1-3 0 1.5 1.5 0 0 1 3 0zM14 12.5a1.5 1.5 0 1 1-3 0 1.5 1.5 0 0 1 3 0zM3.5 5v6M12.5 11V7a2 2 0 0 0-2-2H8" /></svg>#{pr.number}</a>
{/if}

<style>
	.pr {
		display: inline-block;
		max-width: 100%;
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
		font-size: 0.7rem;
		padding: 0 0.4rem;
		border: var(--edge-control, 1px) solid var(--border);
		border-radius: 0.6rem;
		color: var(--ink-dim);
		text-decoration: none;
	}

	.glyph {
		margin-right: 0.2rem;
		fill: none;
		stroke: currentColor;
		stroke-width: 1.4;
		vertical-align: -1px;
	}

	.pr[data-state='merged'] {
		color: var(--tone-purple, var(--ink-dim));
	}

	.pr[data-state='open'][data-checks='success'] {
		color: var(--tone-green, var(--ink-dim));
	}

	.pr[data-checks='failure'] {
		color: var(--tone-red, var(--ink-dim));
	}
</style>

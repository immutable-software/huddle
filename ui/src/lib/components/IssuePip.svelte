<script lang="ts">
	import type { PipIssue } from '$lib/issuePip.svelte';

	/**
	 * The pip of a session's linked issue (IMM-3373), in the session header and on the list row. It is coloured by the
	 * issue's stage (`linked_issue.state.stage`, IMM-3371): blocked orange, in progress yellow, in review green, todo
	 * grey; done and canceled are grey with a glyph (a check, a cross), so colour is never the only signal. With no state
	 * it is the grey key. The pip links to the issue when it has an https url. Its title and aria label name the stage
	 * and the state's own name. Whether a done pip is still shown (5 minutes) is the parent's call (`doneExpiry`).
	 * Colours are theme tokens, so they follow light and dark.
	 */
	let { issue, compact = false }: { issue: PipIssue; compact?: boolean } = $props();

	const STAGES: Record<string, string> = { todo: 'to do', in_progress: 'in progress', blocked: 'blocked', in_review: 'in review', done: 'done', canceled: 'canceled' };
	const stage = $derived(issue.state && STAGES[issue.state.stage] ? issue.state.stage : 'none');
	const href = $derived(issue.url && /^https:\/\/[^/\s]+\/\S*$/.test(issue.url) ? issue.url : '');
	const text = $derived(stage === 'none' ? `Issue ${issue.key}` : `Issue ${issue.key}, ${STAGES[stage]}, state ${issue.state!.name}`);
</script>

{#snippet inner()}{#if stage === 'done'}<svg class="glyph" data-glyph="check" viewBox="0 0 16 16" width="11" height="11" aria-hidden="true" focusable="false"><path d="M3 8.5l3.2 3L13 4.5" /></svg>{:else if stage === 'canceled'}<svg class="glyph" data-glyph="cross" viewBox="0 0 16 16" width="11" height="11" aria-hidden="true" focusable="false"><path d="M4 4l8 8M12 4l-8 8" /></svg>{/if}{issue.key}{/snippet}

{#if href}
	<a class="chip issue" class:compact data-testid="issue-chip" data-stage={stage} {href} target="_blank" rel="noopener noreferrer" title={text} aria-label={text}>{@render inner()}</a>
{:else}
	<span class="chip issue" class:compact data-testid="issue-chip" data-stage={stage} role="img" title={text} aria-label={text}>{@render inner()}</span>
{/if}

<style>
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
		color: var(--tone-gray);
		text-decoration: none;
	}

	.compact {
		font-size: 0.7rem;
		line-height: 1.2;
		padding: 0 0.4rem;
	}

	.glyph {
		margin-right: 0.2rem;
		fill: none;
		stroke: currentColor;
		stroke-width: 1.6;
		vertical-align: -1px;
	}

	.issue[data-stage='blocked'] { color: var(--tone-orange); }
	.issue[data-stage='in_progress'] { color: var(--tone-amber); }
	.issue[data-stage='in_review'] { color: var(--tone-green); }
	.issue[data-stage='todo'],
	.issue[data-stage='done'],
	.issue[data-stage='canceled'] { color: var(--tone-gray); }
</style>

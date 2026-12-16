<script lang="ts">
	import { formatSince } from '$lib/activity';
	import { isUnread, type Notification } from '$lib/notifications';
	import { resolvedText, rowVerb } from '$lib/notificationsPanel';
	import { sessionHref } from '$lib/sessions';
	import { userDirectory } from '$lib/userDirectory.svelte';

	/**
	 * One row of the notifications panel (IMM-3443): an unread dot, what happened and to which session, the
	 * organization, project, actor and age on a second line, an excerpt for a mention, and the actions. The text is one
	 * link that opens the session. An invitation that can still be answered carries Join and Dismiss (`invitation`
	 * true); any other row carries Dismiss alone. Every button has a glyph and an accessible name; the text hides on a
	 * phone.
	 */
	let {
		row,
		now,
		invitation = false,
		busy = false,
		error = '',
		onopen,
		onjoin,
		ondismiss
	}: {
		row: Notification;
		now: number;
		/** Join and Dismiss answer an open invitation through the sessions controller. */
		invitation?: boolean;
		busy?: boolean;
		error?: string;
		onopen: (row: Notification, e: MouseEvent) => void;
		onjoin: (row: Notification) => void;
		ondismiss: (row: Notification) => void;
	} = $props();

	const unread = $derived(isUnread(row));
	const actor = $derived(userDirectory.author(row.actor.user_id));
	const title = $derived(row.session.title || 'Untitled');
	const resolved = $derived(resolvedText(row));
</script>

<li class="row" class:unread class:resolved={!!row.resolved_at} data-testid="notification-row" data-kind={row.kind}>
	<span class="dot" aria-hidden="true"></span>
	<div class="body">
		<a class="main" href={sessionHref(row.session.id)} onclick={(e) => onopen(row, e)}>
			<span class="what"><span class="actor">{actor}</span> {rowVerb(row)} <span class="session">{title}</span>{#if unread}<span class="sr"> (unread)</span>{/if}</span>
			{#if row.excerpt}<span class="excerpt">{row.excerpt}</span>{/if}
		</a>
		<span class="meta">
			<span class="org" data-testid="notification-org">{row.organization.name}</span>
			<span aria-hidden="true">·</span>
			<span class="project">{row.project.name}</span>
			<span aria-hidden="true">·</span>
			<time datetime={row.created_at}>{formatSince(row.created_at, now)}</time>
			{#if resolved}<span class="resolved-text">· {resolved}</span>{/if}
		</span>
		{#if error}<span class="error" role="alert">{error}</span>{/if}
	</div>
	<div class="actions">
		{#if invitation}
			<button type="button" class="act join" disabled={busy} aria-label={`Join ${title}`} title="Join" onclick={() => onjoin(row)}>
				<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M5 12l5 5 9-10" /></svg>
				<span class="txt">Join</span>
			</button>
		{/if}
		<button type="button" class="act dismiss" disabled={busy} aria-label={`Dismiss ${title}`} title="Dismiss" onclick={() => ondismiss(row)}>
			<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" /></svg>
			<span class="txt">Dismiss</span>
		</button>
	</div>
</li>

<style>
	.row {
		display: flex;
		align-items: flex-start;
		gap: 0.5rem;
		min-height: var(--row-h);
		padding: var(--row-pad-y, 0.2rem) var(--row-pad-x, 0.5rem);
		font-size: var(--text-ui);
		border-bottom: 1px solid var(--border);
	}
	.row.resolved {
		opacity: 0.65;
	}
	.dot {
		flex: none;
		width: 0.5rem;
		height: 0.5rem;
		margin-top: 0.45rem;
		border-radius: 50%;
		background: transparent;
	}
	.row.unread .dot {
		background: var(--accent, var(--red-solid));
	}
	.body {
		display: flex;
		flex: 1;
		flex-direction: column;
		min-width: 0;
		gap: 0.1rem;
	}
	.main {
		display: flex;
		flex-direction: column;
		color: inherit;
		text-decoration: none;
		overflow-wrap: anywhere;
	}
	.main:hover .session,
	.main:focus-visible .session {
		text-decoration: underline;
	}
	.row.unread .what {
		font-weight: 600;
	}
	.actor,
	.session {
		font-weight: 600;
	}
	.excerpt {
		color: var(--text-muted, inherit);
		display: -webkit-box;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		-webkit-box-orient: vertical;
		overflow: hidden;
	}
	.meta {
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem;
		color: var(--text-muted, inherit);
		font-size: 0.85em;
	}
	.org {
		font-weight: 600;
	}
	.error {
		color: var(--red-text, var(--red-solid));
	}
	.actions {
		display: flex;
		flex: none;
		gap: 0.25rem;
	}
	.act {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 0.25rem;
		min-height: var(--control-h);
		min-width: var(--control-h);
		padding: 0 0.4rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-xs);
		background: transparent;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}
	.act:hover:not(:disabled) {
		background: var(--hover);
	}
	.act:disabled {
		opacity: 0.5;
		cursor: default;
	}
	.sr {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
	@media (max-width: 760px) {
		.txt {
			display: none;
		}
	}
</style>

<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { anchorBelow } from '$lib/anchorBelow';
	import { narrow } from '$lib/narrow.svelte';
	import { isUnread, type Notification } from '$lib/notifications';
	import { openInvitation, panelRows } from '$lib/notificationsPanel';
	import { notifications } from '$lib/notificationsStore.svelte';
	import type { NotificationsController } from '$lib/notificationsController.svelte';
	import type { SessionsController } from '$lib/sessionsController.svelte';
	import { sessionHref } from '$lib/sessions';
	import { userDirectory } from '$lib/userDirectory.svelte';
	import NotificationRow from './NotificationRow.svelte';

	/**
	 * The notifications panel (IMM-3443, docs/design/notifications.md sections 3 and 7): a popover under the bell on a
	 * desktop, a bottom sheet on a phone, open while `notifications.panelOpen` is true (the bell toggles it). It lists
	 * the rows of ALL organizations, each labelled with its own (owner decision 5). It is a view inside Home: no
	 * heading, no intro text, an accessible name on the dialog and one line when empty. Rows come from the
	 * NotificationsController; an invitation is answered through the SessionsController's join and decline, the same
	 * entries the Sessions accordion's Invitations group uses (matched by session id), so the two never disagree. It
	 * closes on Escape (focus returns to the bell), on a press outside, after opening a row or answering one, and
	 * when the route changes.
	 */
	let { notes, sessions = null }: { notes: NotificationsController; sessions?: SessionsController | null } = $props();

	const open = $derived(notifications.panelOpen);
	const phone = $derived(narrow.current);
	const rows = $derived(panelRows(notes.rows));
	const invitations = $derived(sessions?.invitations ?? []);

	let now = $state(Date.now());
	let panel: HTMLDivElement | undefined = $state();
	let bell: HTMLElement | null = null;

	onMount(() => {
		const t = setInterval(() => (now = Date.now()), 30_000);
		return () => clearInterval(t);
	});

	$effect(() => {
		if (open) userDirectory.want(rows.map((r) => r.actor.user_id));
	});

	/** The bell that is on screen: the app draws one per layout, so the visible one anchors the popover. */
	function visibleBell(): HTMLElement | null {
		const all = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="notifications-bell"]'));
		return all.find((b) => b.getClientRects().length > 0) ?? all[0] ?? null;
	}

	// Opening: remember the bell, anchor the popover, move focus into the panel.
	$effect(() => {
		if (!open) return;
		void phone;
		void tick().then(() => {
			if (!panel) return;
			bell = visibleBell();
			if (!phone && bell) anchorBelow(panel, bell.getBoundingClientRect());
			const first = panel.querySelector<HTMLElement>('a, button:not(:disabled)');
			(first ?? panel).focus();
		});
	});

	function close(restoreFocus: boolean) {
		if (!notifications.panelOpen) return;
		notifications.panelOpen = false;
		if (restoreFocus) (bell ?? visibleBell())?.focus();
	}

	// Escape in the capture phase, so it reaches this before the left pane's own Escape; a press outside closes, but the
	// bell's own press is left to it (it toggles).
	$effect(() => {
		if (!open) return;
		const onKey = (e: KeyboardEvent) => {
			if (e.key !== 'Escape') return;
			e.preventDefault();
			e.stopPropagation();
			close(true);
		};
		const onPointer = (e: PointerEvent) => {
			const t = e.target as Element | null;
			if (!t || panel?.contains(t)) return;
			if (t.closest('[data-testid="notifications-bell"]')) return;
			close(false);
		};
		window.addEventListener('keydown', onKey, true);
		window.addEventListener('pointerdown', onPointer, true);
		return () => {
			window.removeEventListener('keydown', onKey, true);
			window.removeEventListener('pointerdown', onPointer, true);
		};
	});

	// After navigating (a link, Join, Go to, back), the panel is done.
	let lastPath = `${page.url.pathname}${page.url.search}`;
	$effect(() => {
		const p = `${page.url.pathname}${page.url.search}`;
		if (p === lastPath) return;
		lastPath = p;
		close(false);
	});

	function go(row: Notification) {
		close(false);
		void goto(sessionHref(row.session.id), { noScroll: true });
	}

	/** Opening a row: it is read, the panel closes and the session opens. A modified click keeps the browser's own. */
	function openRow(row: Notification, e: MouseEvent) {
		if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
		e.preventDefault();
		if (isUnread(row)) void notes.markRead(row.id);
		go(row);
	}

	async function join(row: Notification) {
		const inv = openInvitation(row, invitations);
		if (!inv || !sessions) return;
		if (await sessions.join(inv)) {
			if (isUnread(row)) void notes.markRead(row.id);
			go(row);
		}
	}

	async function dismiss(row: Notification) {
		const inv = openInvitation(row, invitations);
		if (inv && sessions) {
			// The server resolves the row in the same statement; the list shows it greyed on the next signal.
			if (await sessions.decline(inv) && isUnread(row)) void notes.markRead(row.id);
			return;
		}
		await notes.dismiss(row.id);
	}

	const busy = (row: Notification) => !!sessions && (sessions.joiningIDs.includes(row.session.id) || sessions.declineIDs.includes(row.session.id));
</script>

{#if open}
	{#if phone}<div class="scrim" data-testid="notifications-scrim" role="presentation" onclick={() => close(true)}></div>{/if}
	<div bind:this={panel} class="panel" class:sheet={phone} class:popover={!phone} role="dialog" aria-label="Notifications" aria-modal={phone ? 'true' : undefined} tabindex="-1" data-testid="notifications-panel" data-mode={phone ? 'sheet' : 'popover'}>
		{#if rows.length === 0}
			<p class="empty" data-testid="notifications-empty">{notes.listLoaded ? 'No notifications' : 'Loading'}</p>
		{:else}
			<ul class="list" aria-label="Notifications">
				{#each rows as row (row.id)}
					<NotificationRow
						{row}
						{now}
						invitation={!!openInvitation(row, invitations)}
						busy={busy(row)}
						error={sessions?.invitationErrors[row.session.id] ?? ''}
						onopen={openRow}
						onjoin={join}
						ondismiss={dismiss}
					/>
				{/each}
			</ul>
		{/if}
		{#if notes.error}<p class="error" role="alert">{notes.error}</p>{/if}
		<div class="foot">
			<button type="button" class="act" disabled={notes.unread === 0} aria-label="Mark all read" title="Mark all read" onclick={() => void notes.readAll()}>
				<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M2 12l5 5L17 7M13 16l2 2L22 8" /></svg>
				<span class="txt">Mark all read</span>
			</button>
			{#if phone}
				<button type="button" class="act" aria-label="Close notifications" title="Close" onclick={() => close(true)}>
					<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" /></svg>
					<span class="txt">Close</span>
				</button>
			{/if}
		</div>
	</div>
{/if}

<style>
	.scrim {
		position: fixed;
		inset: 0;
		z-index: 50;
		background: var(--scrim);
	}
	.panel {
		z-index: 51;
		display: flex;
		flex-direction: column;
		box-sizing: border-box;
		background: var(--surface-raised);
		color: inherit;
		border: 1px solid var(--border);
		font-size: var(--text-ui);
	}
	.panel:focus {
		outline: none;
	}
	.popover {
		position: fixed;
		top: 3rem;
		left: 0.5rem;
		width: 24rem;
		max-width: calc(100vw - 1rem);
		max-height: min(32rem, 80dvh);
		border-radius: var(--radius-xs);
		box-shadow: 0 6px 20px var(--shadow);
	}
	.sheet {
		position: fixed;
		inset: auto 0 0 0;
		width: 100%;
		max-height: 80dvh;
		padding-bottom: env(safe-area-inset-bottom, 0px);
		border-radius: var(--radius-xs) var(--radius-xs) 0 0;
		box-shadow: 0 -6px 20px var(--shadow);
	}
	.list {
		flex: 1;
		min-height: 0;
		margin: 0;
		padding: 0;
		list-style: none;
		overflow-y: auto;
	}
	.empty,
	.error {
		margin: 0;
		padding: 0.75rem 0.5rem;
	}
	.empty {
		color: var(--text-muted, inherit);
	}
	.error {
		color: var(--red-text, var(--red-solid));
	}
	.foot {
		display: flex;
		justify-content: space-between;
		gap: 0.25rem;
		padding: 0.25rem 0.5rem;
		border-top: 1px solid var(--border);
	}
	.act {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 0.25rem;
		min-height: var(--control-h);
		min-width: var(--control-h);
		padding: 0 0.5rem;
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
	@media (max-width: 760px) {
		.txt {
			display: none;
		}
	}
</style>

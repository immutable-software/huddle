<script lang="ts">
	import { userDirectory } from '$lib/userDirectory.svelte';
	import type { SessionsController } from '$lib/sessionsController.svelte';
	import type { SessionInvitation } from '$lib/api';

	/**
	 * IMM-3432: Home's empty state when the user is in no session but has open invitations. The same controller and
	 * answers as the sessions list (Join opens the session, Dismiss removes the row); no heading, as Home has no chrome
	 * (docs/design-guidelines.md). When the last row goes the page shows its normal empty Home.
	 */
	let { controller, invites, onjoined }: { controller: SessionsController; invites: readonly SessionInvitation[]; onjoined: (id: string) => void } = $props();

	$effect(() => userDirectory.want(invites.map((i) => i.invited_by)));

	async function accept(i: SessionInvitation) {
		if (await controller.join(i)) onjoined(i.session_id);
	}
</script>

<ul class="invites" aria-label="Session invitations" data-testid="home-invitations">
	{#each invites as i (i.session_id)}
		{@const joining = controller.joiningIDs.includes(i.session_id)}
		{@const declining = controller.declineIDs.includes(i.session_id)}
		{@const name = i.title || 'Untitled'}
		<li data-invitation={i.session_id}>
			<span class="what"><span class="name">{name}</span> <span class="line">{i.project.name} · Invited by {userDirectory.author(i.invited_by)}</span></span>
			<span class="answers">
				<button type="button" class="button" disabled={joining || declining} aria-label={joining ? `Accepting ${name}…` : `Accept the invitation to ${name}`} onclick={() => accept(i)}>
					<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M5 12l5 5 9-10" /></svg>
					Accept
				</button>
				<button type="button" class="button" disabled={joining || declining} aria-label={declining ? `Declining ${name}…` : `Decline the invitation to ${name}`} onclick={() => controller.decline(i)}>
					<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6L6 18" /></svg>
					Decline
				</button>
			</span>
			{#if controller.invitationErrors[i.session_id]}<span class="error" role="alert">{controller.invitationErrors[i.session_id]}</span>{/if}
		</li>
	{/each}
</ul>

<style>
	.invites {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: 0.25rem;
		max-width: 44rem;
	}
	li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.25rem 0.5rem;
		min-height: var(--row-h);
		padding: var(--row-pad-y) var(--row-pad-x);
		border: var(--edge-control, 1px) solid var(--border);
		border-radius: 0.35rem;
	}
	.what {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.line {
		color: var(--ink-dim);
		font-size: var(--text-s);
	}
	.answers {
		display: inline-flex;
		gap: 0.25rem;
	}
	.button {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
		font: inherit;
		min-height: var(--control-h);
		padding: var(--control-pad-y) var(--control-pad-x);
		border: var(--edge-control, 1px) solid var(--border);
		border-radius: 0.35rem;
		background: transparent;
		color: inherit;
		cursor: pointer;
	}
	.button:disabled {
		opacity: 0.6;
		cursor: default;
	}
	.error {
		flex-basis: 100%;
		color: var(--red);
	}
</style>

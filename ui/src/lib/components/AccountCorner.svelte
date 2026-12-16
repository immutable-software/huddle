<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { Me } from '$lib/api';
	import { shell } from '$lib/shell.svelte';
	import AvatarPopout from './AvatarPopout.svelte';

	/**
	 * The account corner (IMM-3446): the avatar and whatever sits beside it, in one place wherever the avatar is
	 * persistent: the phone bar's right end (every page on a phone, so the session's top bar and the settings pages) and
	 * the top of the collapsed rail (IMM-3307). The invitations count rides on the avatar as its badge. The `before`
	 * snippet is the slot for the notifications bell (IMM-3442), drawn left of the avatar.
	 */
	let { me, placement = 'below', before }: { me: Me; placement?: 'above' | 'below' | 'below-start'; before?: Snippet } = $props();
</script>

<div class="corner" data-testid="account-corner">
	{@render before?.()}
	<AvatarPopout {me} {placement} invitations={shell.invitations} />
</div>

<style>
	.corner {
		flex: none;
		display: flex;
		align-items: center;
		gap: 0.25rem;
	}
</style>

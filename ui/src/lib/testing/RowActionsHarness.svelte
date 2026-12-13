<script lang="ts">
	import SessionRow from '$lib/components/SessionRow.svelte';
	import RowActions from '$lib/components/RowActions.svelte';
	import RowChips from '$lib/components/RowChips.svelte';
	import RowMenu from '$lib/components/RowMenu.svelte';
	import type { RowAction } from '$lib/components/rowActions';

	// Test harness (RowActions.test.ts, RowMenu.test.ts): a row with its context menu, hover toolbar and chip stack.
	let { list, offset = false, onopen }: { list: RowAction[]; offset?: boolean; onopen?: (e: MouseEvent) => void } = $props();
</script>

<RowMenu actions={list} label="Fix the avatar">
	<SessionRow name="Fix the avatar" href="/?session=s1" {onopen}>
		{#snippet chips()}<RowChips {offset} branch="fix/avatar" />{/snippet}
		{#snippet actions()}<RowActions actions={list} label="Fix the avatar" />{/snippet}
	</SessionRow>
</RowMenu>

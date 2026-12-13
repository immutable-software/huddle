<script lang="ts">
	import AppShell from '$lib/components/AppShell.svelte';
	import LeftPane from '$lib/components/LeftPane.svelte';

	// The shell with pages that register left-pane content, to test the registry (IMM-2938). `first` and `second`
	// mount and unmount independently, the way two routes' layouts do.
	let {
		first = false,
		second = false,
		secondLevel = 'page',
		sessions = false,
		headerHasAccount = false
	}: { first?: boolean; second?: boolean; secondLevel?: 'page' | 'section'; sessions?: boolean; headerHasAccount?: boolean } = $props();
</script>

<AppShell>
	<p>The page</p>
	{#if first}<LeftPane label="First list"><ul data-testid="first-list"><li>first row</li></ul></LeftPane>{/if}
	{#if sessions}<LeftPane label="Sessions" {headerHasAccount}><ul data-testid="sessions-list"><li>session row</li></ul></LeftPane>{/if}
	{#if second}<LeftPane label="Second list" level={secondLevel}><ul data-testid="second-list"><li>second row</li></ul></LeftPane>{/if}
</AppShell>

<script lang="ts">
	import type { Component, Snippet } from 'svelte';
	import { leftPane } from '$lib/leftPane.svelte';
	import { barTitle } from '$lib/barTitle.svelte';

	// A project layout with one of its pages below it and the left pane's outlet beside it (IMM-3310): what PaneOutlet
	// does for a layout, plus the page as the layout's `children`.
	let { layout, page }: { layout: Component<{ children: Snippet }>; page: Component } = $props();
	const Layout = $derived(layout);
	const Page = $derived(page);
	const entry = $derived(leftPane.current);
	const titleContent = $derived(barTitle.current);
</script>

<aside aria-label={entry?.label ?? 'Sidebar'} data-testid="left-pane">{#if entry}{@render entry.content()}{/if}</aside>
<div data-testid="phone-title">{#if titleContent}{@render titleContent()}{/if}</div>
<Layout>
	{#snippet children()}<Page />{/snippet}
</Layout>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import { page } from '$app/state';
	import LeftPane from '$lib/components/LeftPane.svelte';
	import SectionMenu from '$lib/components/SectionMenu.svelte';
	import SettingsCrumbs from '$lib/components/SettingsCrumbs.svelte';
	import { accountMenu } from '$lib/accountMenu';

	/**
	 * The Account section (IMM-2941): General, MCP Servers, Subscriptions, Tokens, Appearance (the old personal /settings page) and Activity,
	 * as a menu in the left pane. The open entry is the path.
	 */
	let { children }: { children: Snippet } = $props();

	const items = $derived(accountMenu(page.url.pathname));
	const crumbs = $derived([{ label: 'Settings', href: '/account/appearance' }, { label: 'Account', href: '/account' }, ...(items.find((i) => i.current && i.key !== 'general') ? [{ label: items.find((i) => i.current)!.label }] : [])]);
</script>

<SettingsCrumbs items={crumbs} />

<LeftPane level="section" label="Account"><SectionMenu title="Account" label="Account sections" {items} /></LeftPane>

{@render children()}

<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import { page } from '$app/state';
	import { getMe, type Me } from '$lib/api';
	import LeftPane from '$lib/components/LeftPane.svelte';
	import SectionMenu from '$lib/components/SectionMenu.svelte';
	import SettingsCrumbs from '$lib/components/SettingsCrumbs.svelte';
	import { SETTINGS_TABS, settingsMenu, settingsTabOf } from '$lib/settingsTabs';

	/**
	 * The Settings section (IMM-2941, was Admin): its menu in the left pane. The open entry is
	 * the path, `/settings/<segment>`. The pages gate themselves (the global Admin only); Tokens is listed only to a
	 * caller who may manage install tokens, which `/me` says.
	 */
	let { children }: { children: Snippet } = $props();

	let me = $state<Me | null>(null);
	onMount(() => {
		getMe()
			.then((m) => (me = m))
			.catch(() => (me = null));
	});

	const items = $derived(settingsMenu(me, settingsTabOf(page.params.tab)));
	const tabName = $derived(SETTINGS_TABS.find((t) => t.key === settingsTabOf(page.params.tab))?.label);
	const crumbs = $derived(tabName ? [{ label: 'Settings', href: '/settings' }, { label: tabName }] : [{ label: 'Settings' }]);
</script>

<SettingsCrumbs items={crumbs} />

<LeftPane level="section" label="Settings"><SectionMenu title="Settings" label="Settings sections" {items} /></LeftPane>

{@render children()}

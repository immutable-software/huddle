<script lang="ts">
	import { settingsChrome, type SettingsCrumb } from '$lib/settingsExit.svelte';

	/** Registers a settings page's crumbs with the shell's Settings bar while mounted (IMM-3618). Draws nothing here. */
	let { items }: { items: readonly SettingsCrumb[] } = $props();

	$effect(() => settingsChrome.register(items));
</script>

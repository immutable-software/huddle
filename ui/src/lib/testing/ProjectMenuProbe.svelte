<script lang="ts">
	import type { Snippet } from 'svelte';
	import ProjectMenuPane from '$lib/components/ProjectMenuPane.svelte';
	import { probe } from './projectMenuProbe';

	// A page's stand-in that mounts the project pages' menu (IMM-3310), as a layout for PaneOutlet (which passes `children`).
	let { children: _children }: { children?: Snippet } = $props();
</script>

{#if probe.project}<ProjectMenuPane project={probe.project} me={probe.me} current={probe.current} />{/if}

<script lang="ts">
	import AdminPods from '$lib/components/AdminPods.svelte';

	/**
	 * Settings > Activity (IMM-2946, step G of IMM-2937), the global Admin's page. It was the per-organization session
	 * counts first (the section the old /sessions page showed, IMM-2253); IMM-3735 took that section out, since the agent
	 * pods list is what matters here. The page is the Agent pods section.
	 */
</script>

<div class="stack">
	<AdminPods />
</div>

<style>
	.stack {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
	}
</style>

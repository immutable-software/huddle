<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import PersonalMcpServers from '$lib/components/PersonalMcpServers.svelte';
	import { parseMcpCallback } from '$lib/mcpCallback';

	/**
	 * Account > MCP Servers (IMM-3634, was Connections on /account, IMM-2750): the user's own MCP servers, the same list,
	 * rows, ⋯ menu and Add and Edit forms as the other tiers. A personal sign-in ends here
	 * (/account/mcp-servers?mcp_result=...; the callback's /account?mcp_result=... is passed on by the General page).
	 */
	const callback = $derived(parseMcpCallback(page.url.searchParams));
</script>

<div class="stack">
	<header>
		<h1>Account</h1>
	</header>
	<PersonalMcpServers {callback} heading={false} onCallbackHandled={() => goto('/account/mcp-servers', { replaceState: true })} />
</div>

<style>
	.stack {
		display: grid;
		gap: var(--space-l);
		min-width: 0;
	}

	.stack :global(.mcp) {
		margin-top: 0;
	}
</style>

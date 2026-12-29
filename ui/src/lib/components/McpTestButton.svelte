<script lang="ts">
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { mcpTestErrorText, type McpTestBody, type McpTestResult } from '$lib/api/mcpTest';

	/**
	 * The Test button of the Add and Edit forms (IMM-3636): lists the server's tools with the form's values, without
	 * saving, and shows the answer under the buttons: "Reached the server, N tools" with the first names, or the
	 * specific failure. `body` reads the form (a string is the problem that stops the test); `send` is the tier's
	 * route. The answer is fixed words from the server: no header value or address comes back.
	 */
	let {
		body,
		send,
		disabled = false
	}: {
		body: () => McpTestBody | string;
		send: (b: McpTestBody) => Promise<McpTestResult>;
		disabled?: boolean;
	} = $props();

	let busy = $state(false);
	let result: McpTestResult | null = $state(null);
	let problem: string | null = $state(null);

	async function run() {
		result = null;
		problem = null;
		const b = body();
		if (typeof b === 'string') {
			problem = b;
			return;
		}
		busy = true;
		try {
			result = await send(b);
		} catch (e) {
			problem = mcpTestErrorText(e);
		} finally {
			busy = false;
		}
	}

	const names = $derived.by(() => {
		const r = result as McpTestResult | null;
		return r ? r.tools.join(', ') + (r.tool_count > r.tools.length ? ', …' : '') : '';
	});
</script>

<SettingsAction glyph="run" label={busy ? 'Testing…' : 'Test'} disabled={busy || disabled} onclick={run} />
{#if result}
	<p class="test-result" class:ok={result.ok} class:fail={!result.ok} role="status" data-testid="mcp-test-result">
		<span aria-hidden="true">{result.ok ? '✓' : '✕'}</span>
		{result.message}{#if result.ok && names}<span class="names"> {names}</span>{/if}
	</p>
{:else if problem}
	<p class="test-result fail" role="alert" data-testid="mcp-test-result"><span aria-hidden="true">✕</span> {problem}</p>
{/if}

<style>
	.test-result {
		flex: 1 0 100%;
		margin: 0;
		overflow-wrap: anywhere;
	}
	.test-result.ok {
		color: var(--tone-green, inherit);
	}
	.test-result.fail {
		color: var(--red);
	}
	.names {
		color: var(--ink-dim);
		font-family: var(--font-mono);
		font-size: var(--text-s);
	}
</style>

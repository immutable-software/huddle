<script lang="ts">
	import CopyButton from '$lib/components/CopyButton.svelte';
	import { integrationErrorText, setInstallIntegration } from '$lib/api/integrations';

	/**
	 * "Set up the Linear app" (IMM-3384, epic IMM-3381): the install-level Linear OAuth app, entered inline on the
	 * organization's Linear card by the global Admin. Saves through PUT /api/v1/admin/integrations/linear; secrets are
	 * write-only. Anyone else is told whom to ask. The callback and webhook URLs are built from the page origin.
	 */
	let { isAdmin, onsaved }: { isAdmin: boolean; onsaved: () => void } = $props();

	const origin = $derived(typeof window === 'undefined' ? '' : window.location.origin);
	const callbackUrl = $derived(`${origin}/api/v1/integrations/linear/callback`);
	const webhookUrl = $derived(`${origin}/api/v1/integrations/linear/events`);

	let clientId = $state('');
	let clientSecret = $state('');
	let webhookSecret = $state('');
	let saving = $state(false);
	let error: string | null = $state(null);

	async function save(e: Event) {
		e.preventDefault();
		saving = true;
		error = null;
		try {
			const secrets: Record<string, string> = { client_secret: clientSecret };
			if (webhookSecret) secrets.webhook_secret = webhookSecret;
			await setInstallIntegration(undefined, 'linear', { config: { client_id: clientId.trim() }, secrets });
			clientSecret = '';
			webhookSecret = '';
			onsaved();
		} catch (err) {
			error = integrationErrorText(err, 'save');
		} finally {
			saving = false;
		}
	}
</script>

{#if !isAdmin}
	<p class="meta" data-testid="linear-ask-admin">Ask your Huddle administrator to set up the Linear app (Settings, Integrations, Linear).</p>
{:else}
	<form class="setup" aria-label="Set up the Linear app" onsubmit={save}>
		<p class="meta">
			Register an OAuth app in Linear, then enter its credentials here.
			<a href="https://linear.app/settings/api/applications/new" rel="noreferrer noopener" target="_blank">Create the app in Linear</a>
		</p>
		<div class="url">
			<span>Callback URL</span>
			<code data-testid="linear-callback-url">{callbackUrl}</code>
			<CopyButton text={callbackUrl} label="Copy callback URL" />
		</div>
		<div class="url">
			<span>Webhook URL</span>
			<code data-testid="linear-webhook-url">{webhookUrl}</code>
			<CopyButton text={webhookUrl} label="Copy webhook URL" />
		</div>
		<label>
			<span>Client ID</span>
			<input type="text" bind:value={clientId} required autocomplete="off" />
		</label>
		<label>
			<span>Client secret</span>
			<input type="password" bind:value={clientSecret} required autocomplete="new-password" />
		</label>
		<label>
			<span>Webhook secret (optional)</span>
			<input type="password" bind:value={webhookSecret} autocomplete="new-password" />
		</label>
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<div>
			<button type="submit" class="button primary" disabled={saving || !clientId.trim() || !clientSecret}>
				<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false"><path d="M5 12l5 5 9-10" fill="none" stroke="currentColor" stroke-width="2" /></svg>
				<span>Save Linear app</span>
			</button>
		</div>
	</form>
{/if}

<style>
	.setup {
		display: grid;
		gap: var(--space-xs, 0.25rem);
	}
	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: 0.85rem;
	}
	.url {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs, 0.25rem);
	}
	.url code {
		overflow-wrap: anywhere;
	}
	label {
		display: grid;
		gap: 0.15rem;
	}
	input {
		min-height: var(--control-h);
	}
	.error {
		margin: 0;
		color: var(--tone-red);
	}
	.setup :global(.button) {
		min-height: var(--control-h);
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
	}
</style>

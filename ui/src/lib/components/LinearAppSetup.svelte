<script lang="ts">
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsField from '$lib/components/settings/SettingsField.svelte';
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
	<SettingsForm label="Set up the Linear app" onsubmit={save} busy={saving} submitLabel="Save Linear app" busyLabel="Save Linear app" submitDisabled={!clientId.trim() || !clientSecret} error={error}>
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
		<SettingsField id="linear-client-id" label="Client ID">
			{#snippet children(described)}
				<input id="linear-client-id" type="text" bind:value={clientId} required autocomplete="off" aria-describedby={described} />
			{/snippet}
		</SettingsField>
		<SettingsField id="linear-client-secret" label="Client secret">
			{#snippet children(described)}
				<input id="linear-client-secret" type="password" bind:value={clientSecret} required autocomplete="new-password" aria-describedby={described} />
			{/snippet}
		</SettingsField>
		<SettingsField id="linear-webhook-secret" label="Webhook secret (optional)">
			{#snippet children(described)}
				<input id="linear-webhook-secret" type="password" bind:value={webhookSecret} autocomplete="new-password" aria-describedby={described} />
			{/snippet}
		</SettingsField>
	</SettingsForm>
{/if}

<style>
	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
	}
	.url {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs);
	}
	.url code {
		overflow-wrap: anywhere;
	}
	input {
		min-height: var(--control-h);
	}
</style>

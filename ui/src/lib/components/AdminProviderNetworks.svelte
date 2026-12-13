<script lang="ts">
	import { onMount } from 'svelte';
	import { ApiError, getProviderPrivateCIDRs, problemText, setProviderPrivateCIDRs } from '$lib/api';

	/**
	 * The private provider allowlist (IMM-3318): the non-public networks a provider's base URL may point into, one list
	 * for install providers and one for an organization's. It replaces the HUDDLE_PROVIDER_PRIVATE_CIDRS and
	 * HUDDLE_ORG_PROVIDER_PRIVATE_CIDRS environment variables. Mounted by the Settings page for the global Admin only,
	 * and the API is the real gate: it answers 403 to anyone else and 422 to a bad entry, shown as it comes.
	 */

	let installCidrs = $state<string[]>([]);
	let orgCidrs = $state<string[]>([]);
	let installDraft = $state('');
	let orgDraft = $state('');
	let loadError = $state<string | null>(null);
	let actionError = $state<string | null>(null);
	let notice = $state<string | null>(null);
	let busy = $state(false);

	function reason(e: unknown, what: string): string {
		if (e instanceof ApiError) {
			const text = problemText(e.problem);
			if (text) return e.status === 403 ? `${what} You do not have permission. ${text}` : `${what} ${text}`;
			if (e.status === 403) return `${what} You do not have permission.`;
		}
		return `${what} Try again.`;
	}

	async function load() {
		try {
			const l = await getProviderPrivateCIDRs();
			installCidrs = l.install_cidrs;
			orgCidrs = l.organization_cidrs;
			loadError = null;
		} catch (e) {
			loadError = reason(e, 'Could not load the private provider networks.');
		}
	}

	// Entries are checked by the server; this only keeps an empty or repeated one out of the list.
	function add(which: 'install' | 'org') {
		const draft = (which === 'install' ? installDraft : orgDraft).trim();
		if (!draft) return;
		const list = which === 'install' ? installCidrs : orgCidrs;
		if (!list.includes(draft)) {
			if (which === 'install') installCidrs = [...installCidrs, draft];
			else orgCidrs = [...orgCidrs, draft];
		}
		if (which === 'install') installDraft = '';
		else orgDraft = '';
	}

	function remove(which: 'install' | 'org', cidr: string) {
		if (which === 'install') installCidrs = installCidrs.filter((c) => c !== cidr);
		else orgCidrs = orgCidrs.filter((c) => c !== cidr);
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		// A typed entry the Admin did not add yet is saved with the list.
		add('install');
		add('org');
		busy = true;
		actionError = null;
		notice = null;
		try {
			const l = await setProviderPrivateCIDRs(undefined, { install_cidrs: installCidrs, organization_cidrs: orgCidrs });
			installCidrs = l.install_cidrs;
			orgCidrs = l.organization_cidrs;
			notice = 'Saved the private provider networks.';
		} catch (err) {
			actionError = reason(err, 'The networks were not saved.');
		} finally {
			busy = false;
		}
	}

	onMount(() => {
		void load();
	});
</script>

<section class="networks" aria-label="Private provider networks">
	<h3>Private provider networks</h3>
	{#if loadError}
		<p class="error" role="alert">{loadError}</p>
	{:else}
		<form class="form" onsubmit={save} aria-label="Private provider networks">
			<p class="meta">
				A provider whose address is private (a model server on your LAN) is refused unless its network is listed here. One list is for install providers and one for organization providers, which stay empty unless you need them. List the narrowest range that covers the provider, such as <code>192.168.77.11/32</code>. A list cannot include loopback, link-local or metadata addresses, or every address (0.0.0.0/0). The API checks a provider's address against it, and the egress proxy enforces it.
			</p>
			{#each [{ key: 'install' as const, title: 'Install providers', list: installCidrs }, { key: 'org' as const, title: 'Organization providers', list: orgCidrs }] as group (group.key)}
				<div class="field">
					<span class="label" id={`networks-${group.key}`}>{group.title}</span>
					{#if group.list.length === 0}
						<p class="meta">No private network. Every private address is refused.</p>
					{:else}
						<ul class="cidrs" aria-labelledby={`networks-${group.key}`}>
							{#each group.list as cidr (cidr)}
								<li>
									<code>{cidr}</code>
									<button type="button" class="button" onclick={() => remove(group.key, cidr)} disabled={busy} aria-label={`Remove ${cidr} from ${group.title}`}>Remove</button>
								</li>
							{/each}
						</ul>
					{/if}
					<div class="add">
						{#if group.key === 'install'}
							<input type="text" bind:value={installDraft} disabled={busy} placeholder="192.168.77.11/32" aria-label={`Add a network to ${group.title}`} autocomplete="off" autocapitalize="off" spellcheck="false" />
						{:else}
							<input type="text" bind:value={orgDraft} disabled={busy} placeholder="10.1.0.0/16" aria-label={`Add a network to ${group.title}`} autocomplete="off" autocapitalize="off" spellcheck="false" />
						{/if}
						<button type="button" class="button" onclick={() => add(group.key)} disabled={busy}>Add</button>
					</div>
				</div>
			{/each}
			{#if actionError}<p class="error" role="alert">{actionError}</p>{/if}
			{#if notice}<p class="notice" role="status">{notice}</p>{/if}
			<div class="actions">
				<button type="submit" class="button primary" disabled={busy}>{busy ? 'Saving…' : 'Save networks'}</button>
			</div>
		</form>
	{/if}
</section>

<style>
	.networks {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
		max-width: 52rem;
	}

	h3 {
		margin: var(--space-s) 0 0;
		font-size: 1rem;
	}

	.meta {
		margin: 0;
		color: var(--ink-dim);
		font-size: var(--text-s);
	}

	.error {
		margin: 0;
		color: var(--red);
	}

	.notice {
		margin: 0;
		color: var(--tone-green);
	}

	.form,
	.field {
		display: grid;
		gap: var(--space-s);
		min-width: 0;
	}

	.label {
		font-weight: 600;
	}

	.cidrs {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--space-xs);
	}

	.cidrs li,
	.add {
		display: flex;
		gap: var(--space-s);
		align-items: center;
		flex-wrap: wrap;
	}

	.add input {
		flex: 1 1 14rem;
		min-width: 0;
	}
</style>

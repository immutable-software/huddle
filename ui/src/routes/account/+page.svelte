<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { Avatar } from '@andrewmyhre/web-base-ui';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';
	import { getMe, listOrganizations, organizationDomain, type Me, type Organization } from '$lib/api';
	import { copyText } from '$lib/clipboard';

	/**
	 * Account > General (IMM-3634): a summary of the signed-in account, the landing page of the Account menu. The name,
	 * email and avatar are the Google sign-in's (Google is the only way in), then when the account was made and the
	 * organizations it belongs to with its role in each. The user id is in a small Details row with Copy: someone else
	 * needs it to add the user to an organization (Access tab) or a personal project (Participants), IMM-3063.
	 *
	 * A personal MCP sign-in used to end here (/account?mcp_result=...), before the servers had their own page: such a
	 * return is passed on to MCP Servers, which shows the outcome.
	 */
	let me = $state<Me | null>(null);
	let orgs: Organization[] = $state([]);
	let failed = $state(false);
	let copyNote = $state('');
	let idEl: HTMLElement | undefined = $state();

	$effect(() => {
		if (page.url.searchParams.has('mcp_result')) void goto('/account/mcp-servers' + page.url.search, { replaceState: true });
	});

	$effect(() => {
		let gone = false;
		getMe()
			.then((m) => {
				if (!gone) me = m;
			})
			.catch(() => {
				if (!gone) failed = true;
			});
		// The names of the organizations; without them a membership still shows, by its id.
		listOrganizations()
			.then((o) => {
				if (!gone) orgs = o;
			})
			.catch(() => {});
		return () => (gone = true);
	});

	const memberships = $derived.by(() => {
		if (!me) return [];
		const out: { id: string; name: string; roles: string[] }[] = [];
		for (const r of me.roles) {
			if (!r.domain.startsWith('org:')) continue;
			const org = orgs.find((o) => organizationDomain(o.id) === r.domain);
			const id = r.domain.slice('org:'.length);
			const entry = out.find((e) => e.id === id);
			if (entry) entry.roles.push(r.role);
			else out.push({ id, name: org?.name ?? id, roles: [r.role] });
		}
		return out.sort((a, b) => a.name.localeCompare(b.name));
	});
	const installRoles = $derived((me?.roles ?? []).filter((r) => r.domain === 'global').map((r) => r.role));

	const created = $derived(me?.created_at ? new Date(me.created_at).toLocaleDateString(undefined, { dateStyle: 'medium' }) : '');

	async function copyId() {
		if (!me) return;
		const result = await copyText(me.id);
		if (result === 'ok') {
			copyNote = 'Copied';
			return;
		}
		copyNote = 'Could not copy. The id is selected: copy it yourself.';
		if (idEl) {
			const range = document.createRange();
			range.selectNodeContents(idEl);
			const sel = window.getSelection();
			sel?.removeAllRanges();
			sel?.addRange(range);
		}
	}
</script>

<div class="stack">
	<header>
		<h1>Account</h1>
	</header>
	{#if failed}
		<p class="error" role="alert">Could not load your account. Please try again.</p>
	{:else if !me}
		<p role="status">Loading…</p>
	{:else}
		<section class="who" aria-label="Signed in as">
			<Avatar name={me.name || me.email || '?'} avatar={me.avatar} size={56} />
			<div class="who-text">
				<p class="name">{me.name || me.email}</p>
				{#if me.name && me.email}<p class="dim">{me.email}</p>{/if}
			</div>
		</section>
		<dl class="facts">
			<div>
				<dt>Sign-in</dt>
				<dd>Signed in with Google{me.email ? ` (${me.email})` : ''}</dd>
			</div>
			{#if created}
				<div>
					<dt>Created</dt>
					<dd>{created}</dd>
				</div>
			{/if}
			<div>
				<dt>Organizations</dt>
				<dd>
					{#if memberships.length === 0}
						<span class="dim">None yet.</span>
					{:else}
						<ul class="orgs" aria-label="Organizations">
							{#each memberships as m (m.id)}
								<li><span class="org">{m.name}</span> <span class="dim">{m.roles.join(', ')}</span></li>
							{/each}
						</ul>
					{/if}
					{#if installRoles.length > 0}<p class="dim">Installation: {installRoles.join(', ')}</p>{/if}
				</dd>
			</div>
		</dl>
		<section class="details" aria-label="Details">
			<h2>Details</h2>
			<p class="user-id">
				<span id="user-id-label">User id</span>
				<code bind:this={idEl} aria-labelledby="user-id-label">{me.id}</code>
				<SettingsAction glyph="copy" label="Copy" ariaLabel="Copy user id" onclick={copyId} />
				<span role="status">{copyNote}</span>
			</p>
		</section>
	{/if}
</div>

<style>
	.stack {
		display: grid;
		gap: var(--space-l);
		min-width: 0;
	}

	.who {
		display: flex;
		align-items: center;
		gap: var(--space-m);
		min-width: 0;
	}

	.who-text {
		min-width: 0;
	}

	.who p,
	.facts dd p {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.name {
		font-weight: var(--font-semibold);
	}

	.dim {
		color: var(--ink-dim);
	}

	.facts {
		display: grid;
		gap: var(--space-s);
		margin: 0;
	}

	.facts > div {
		display: grid;
		grid-template-columns: 9rem minmax(0, 1fr);
		gap: var(--space-s);
	}

	@media (max-width: 520px) {
		.facts > div {
			grid-template-columns: minmax(0, 1fr);
			gap: 0;
		}
	}

	dt {
		color: var(--ink-dim);
	}

	dd {
		margin: 0;
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.orgs {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: var(--space-xs);
	}

	.org {
		font-weight: var(--font-semibold);
	}

	.details h2 {
		margin: 0 0 var(--space-xs);
		font-size: var(--text-ui);
		color: var(--ink-dim);
	}

	.user-id {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-s);
		margin: 0;
		font-size: var(--text-s);
	}

	.user-id code {
		overflow-wrap: anywhere;
	}

	.error {
		margin: 0;
		color: var(--tone-red);
	}
</style>

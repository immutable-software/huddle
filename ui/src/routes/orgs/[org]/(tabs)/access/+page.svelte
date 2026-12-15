<script lang="ts">
	import {
		listOrganizationBindings,
		bindOrganizationRole,
		unbindOrganizationRole,
		organizationAccess,
		grantableOrganizationRoles,
		problemText,
		ApiError,
		ORGANIZATION_ROLES,
		PROJECT_ROLES,
		ROLE_DESCRIPTIONS,
		type Organization,
		type RoleBinding
	} from '$lib/api';
	import { userDirectory } from '$lib/userDirectory.svelte';
	import { getOrgContext } from '$lib/components/orgContext';
	import PersonalMembersNote from '$lib/components/PersonalMembersNote.svelte';
	import SettingsTable from '$lib/components/settings/SettingsTable.svelte';
	import SettingsForm from '$lib/components/settings/SettingsForm.svelte';
	import SettingsField from '$lib/components/settings/SettingsField.svelte';
	import SettingsAction from '$lib/components/settings/SettingsAction.svelte';

	/**
	 * The Roles and Access tab (IMM-2185, IMM-2365): for whoever holds
	 * RoleBindings: Read there (an Organization Admin, or a global Admin), the
	 * organization's role bindings, with bind and unbind. The API refuses
	 * removing the last Organization Owner with 409, whoever the caller is;
	 * that answer is shown as it comes.
	 */

	const ctx = getOrgContext();
	const org = $derived(ctx.org);
	const projects = $derived(ctx.projects);
	const allowed = $derived(organizationAccess(ctx.me).canManageBindings(ctx.org.id));

	let bindings: RoleBinding[] = $state([]);
	let bindingsError: string | null = $state(null);
	// Each bound subject by name, email in its tooltip where the API gives one (IMM-2202).
	$effect(() => userDirectory.want(bindings.map((b) => b.subject)));
	// Shown beside what failed: an unbind's above the bindings, a bind's in
	// its form by the button (on a phone the top of the page is far away).
	// SettingsTable and SettingsForm focus them, so a screen reader and a
	// scrolled view both land on it.
	let unbindError: string | null = $state(null);
	let bindError: string | null = $state(null);
	let busy = $state(false);

	// The bind form. `where` is '' for the organization itself, or a project id.
	let subject = $state('');
	let role = $state<string>(ORGANIZATION_ROLES[0]);
	let where = $state('');

	// Provider Manager and Organization Owner are offered only where the caller
	// holds them (it can grant only what it holds; the API still decides).
	// A personal organization has no members besides its owner, so a binding there names a project.
	const personal = $derived(org.personal === true);
	const place = $derived(where !== '' || !personal ? where : (projects[0]?.id ?? ''));
	const roleChoices = $derived<readonly string[]>(
		place === '' ? [...PROJECT_ROLES, ...grantableOrganizationRoles(ctx.me, org.id)] : PROJECT_ROLES
	);

	// The role shown and sent: `role`, unless the choices here do not offer it (the first one is a role of the whole
	// organization, which a personal organization never offers).
	const shownRole = $derived(roleChoices.includes(role) ? role : roleChoices[0]);

	function describe(e: unknown): string {
		if (e instanceof ApiError) {
			const text = problemText(e.problem);
			if (e.status === 409) return text ? `That binding cannot be removed: ${text}` : 'That binding cannot be removed.';
			if (e.status === 403) return text ? `You do not have permission to do that: ${text}` : 'You do not have permission to do that.';
			return text || `The server refused that (${e.status}). Please try again.`;
		}
		return 'Something went wrong. Please try again.';
	}

	function projectLabel(id: string | null): string {
		if (id === null) return 'Whole organization';
		return projects.find((p) => p.id === id)?.slug ?? id;
	}

	async function loadBindings(o: Organization) {
		bindingsError = null;
		try {
			bindings = await listOrganizationBindings(undefined, o.id);
		} catch (e) {
			bindings = [];
			bindingsError = describe(e);
		}
	}

	// Never asked for without RoleBindings: Read.
	$effect(() => {
		if (allowed) loadBindings(org);
	});

	function changeWhere(v: string) {
		where = v;
		// The choices follow `place`, which has not re-derived yet in this tick.
		const choices: readonly string[] = v === '' ? [...PROJECT_ROLES, ...grantableOrganizationRoles(ctx.me, org.id)] : PROJECT_ROLES;
		if (!choices.includes(role)) role = choices[0];
	}

	async function bind(o: Organization) {
		busy = true;
		bindError = null;
		unbindError = null;
		try {
			await bindOrganizationRole(undefined, o.id, {
				subject: subject.trim(),
				role: shownRole,
				...(place ? { project: place } : {})
			});
			subject = '';
			await loadBindings(o);
		} catch (err) {
			bindError = describe(err);
		} finally {
			busy = false;
		}
	}

	async function unbind(o: Organization, b: RoleBinding) {
		busy = true;
		unbindError = null;
		bindError = null;
		try {
			await unbindOrganizationRole(undefined, o.id, {
				subject: b.subject,
				role: b.role,
				...(b.project_id ? { project: b.project_id } : {})
			});
			await loadBindings(o);
		} catch (err) {
			unbindError = describe(err);
		} finally {
			busy = false;
		}
	}
</script>

{#if allowed}
	<section aria-label="Role bindings">
		<SettingsTable
			label="Role bindings"
			items={bindings}
			key={(b) => `${b.project_id}|${b.subject}|${b.role}`}
			empty="No bindings yet."
			error={bindingsError}
			actionError={unbindError}
		>
			{#snippet row(b)}
				{@const name = userDirectory.user(b.subject)?.name.trim()}
				{@const you = ctx.me && b.subject === ctx.me.id ? ' (you)' : ''}
				<span class="name">{b.role}</span>
				{#if name}
					<span class="person" title={userDirectory.title(b.subject)}>{name}{you}</span>
					<span class="mono">{b.subject}</span>
				{:else}
					<span class="mono">{b.subject}{you}</span>
				{/if}
				<span class="meta">{projectLabel(b.project_id)}</span>
			{/snippet}
			{#snippet actions(b)}
				<SettingsAction
					glyph="remove"
					label="Remove"
					variant="danger"
					ariaLabel="Remove {b.role} from {userDirectory.label(b.subject)} in {projectLabel(b.project_id)}"
					onclick={() => unbind(org, b)}
					disabled={busy}
				/>
			{/snippet}
		</SettingsTable>

		{#if personal}<PersonalMembersNote />{/if}
		<SettingsForm
			label="Add a role binding"
			onsubmit={() => bind(org)}
			{busy}
			submitLabel="Add binding"
			submitGlyph="add"
			submitDisabled={personal && place === ''}
			error={bindError}
		>
			<SettingsField id="bind-subject" label="User id" help="The user's Google account id: the User id on their Account page.">
				{#snippet children(describedby)}
					<input id="bind-subject" type="text" bind:value={subject} required autocomplete="off" disabled={busy} aria-describedby={describedby} />
				{/snippet}
			</SettingsField>
			<SettingsField id="bind-where" label="Where">
				{#snippet children()}
					<select id="bind-where" value={place} onchange={(e) => changeWhere(e.currentTarget.value)} disabled={busy}>
						{#if !personal}<option value="">Whole organization</option>{/if}
						{#each projects as p (p.id)}
							<option value={p.id}>{p.slug}</option>
						{/each}
					</select>
				{/snippet}
			</SettingsField>
			<SettingsField id="bind-role" label="Role" help={ROLE_DESCRIPTIONS[shownRole]}>
				{#snippet children()}
					<select id="bind-role" value={shownRole} onchange={(e) => (role = e.currentTarget.value)} disabled={busy}>
						{#each roleChoices as r (r)}
							<option value={r}>{r}</option>
						{/each}
					</select>
				{/snippet}
			</SettingsField>
		</SettingsForm>
	</section>
{:else}
	<p class="error" role="alert">You do not have permission to view role bindings in this organization.</p>
{/if}

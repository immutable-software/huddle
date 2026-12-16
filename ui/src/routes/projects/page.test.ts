import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within, cleanup } from '@testing-library/svelte';
import Page from './+page.svelte';
import { leftPane } from '$lib/leftPane.svelte';
import { orgSelection } from '$lib/orgSelection.svelte';
import { orgFilter } from '$lib/orgFilter.svelte';
import {
	listProjects,
	createOrganizationProject,
	listOrganizations,
	patchProject,
	deleteProject,
	leaveProject,
	listOrganizationProviders,
	listOrganizationProviderModels,
	listProjectTokens,
	rotateProjectToken,
	listProjectSecrets,
	listProjectSecretAudit,
	listProjectEgress,
	listDiscoveredEgress,
	listEgressFloor,
	getProjectInternetEgress,
	listProjectImages,
	listProjectImageCatalog,
	getMe,
	ApiError,
	type Organization,
	type Project,
	type Provider,
	type Me
} from '$lib/api';

import { fakeRoute } from '$lib/testing/fakePage.svelte';
import { listMcpServers } from '$lib/api/mcpServers';
import { skillsRegistry, type SkillsRegistry } from '$lib/api/skills';
import { profilesRegistry, type ProfilesRegistry } from '$lib/api/profiles';
import { getHuddleMail } from '$lib/api/huddleMail';
import { listProjectIntegrations, listIntegrationCandidates } from '$lib/api/integrations';
import { beforeNavigate } from '$app/navigation';

// The edit page lives in the URL (?edit=&tab=): a fake page whose goto moves it.
vi.mock('$lib/api/mcpServers', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listMcpServers: vi.fn(async () => []) };
});
vi.mock('$lib/api/skills', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, skillsRegistry: vi.fn() };
});
vi.mock('$lib/api/profiles', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, profilesRegistry: vi.fn() };
});
vi.mock('$lib/api/integrations', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listProjectIntegrations: vi.fn(), listIntegrationCandidates: vi.fn() };
});
vi.mock('$lib/api/huddleMail', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, getHuddleMail: vi.fn(() => new Promise(() => {})), setHuddleMail: vi.fn() };
});
vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));
vi.mock('$app/navigation', async () => ({
	goto: (to: string, o?: { replaceState?: boolean }) => fakeRoute.goto(to, o),
	beforeNavigate: vi.fn()
}));

vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return {
		...actual,
		listProjects: vi.fn(),
		createOrganizationProject: vi.fn(),
		listOrganizations: vi.fn(),
		patchProject: vi.fn(),
		deleteProject: vi.fn(),
		leaveProject: vi.fn(),
		listOrganizationProviders: vi.fn(),
		listOrganizationProviderModels: vi.fn(),
		listProjectTokens: vi.fn(),
		rotateProjectToken: vi.fn(),
		listProjectSecrets: vi.fn(),
		listProjectSecretAudit: vi.fn(),
		listProjectEgress: vi.fn(),
		listDiscoveredEgress: vi.fn(),
		listEgressFloor: vi.fn(),
		getProjectInternetEgress: vi.fn(),
		listProjectImages: vi.fn(),
		listProjectImageCatalog: vi.fn(),
		getMe: vi.fn()
	};
});

// vi.mock swaps the runtime implementations, but the imported bindings keep
// their original (non-mock) types. vi.mocked() restores the mock types.
const listProjectsMock = vi.mocked(listProjects);
const createOrgProjectMock = vi.mocked(createOrganizationProject);
const listOrganizationsMock = vi.mocked(listOrganizations);
const patchProjectMock = vi.mocked(patchProject);
const deleteProjectMock = vi.mocked(deleteProject);
const listProvidersMock = vi.mocked(listOrganizationProviders);
const listProviderModelsMock = vi.mocked(listOrganizationProviderModels);
const getMeMock = vi.mocked(getMe);
const listProjectTokensMock = vi.mocked(listProjectTokens);

const anthropic: Provider = {
	id: '11111111-1111-4111-8111-111111111111',
	name: 'Anthropic',
	kind: 'anthropic_api_key',
	base_url: 'https://api.anthropic.com',
	credential_set: true,
	inline_attachments: true,
	concurrency_limit: null,
	run_cap_seconds: null,
	allowed_models: ['claude-3-opus', 'claude-3-sonnet'],
	created_at: '2026-01-01T00:00:00Z',
	updated_at: '2026-01-01T00:00:00Z'
};

const research: Project = {
	id: '33333333-3333-4333-8333-333333333333',
	name: 'Research',
	slug: 'research',
	organization_id: '00000000-0000-4000-8000-000000000001',
	organization_slug: 'default',
	allowed_providers: null,
	created_by: '100000000000000000001',
	default: null,
	created_at: '2026-01-01T00:00:00Z',
	updated_at: '2026-01-01T00:00:00Z'
};

const ops: Project = {
	...research,
	id: '44444444-4444-4444-8444-444444444444',
	name: 'Ops',
	slug: 'ops',
	allowed_providers: [{ provider_id: anthropic.id, models: ['claude-3-opus'] }]
};

const defaultOrg: Organization = {
	id: '00000000-0000-4000-8000-000000000001',
	name: 'Default',
	slug: 'default',
	created_by: 'system',
	created_at: '2026-01-01T00:00:00Z',
	updated_at: '2026-01-01T00:00:00Z'
};

const robin: Me = {
	id: '100000000000000000001',
	name: 'Robin Vale',
	email: 'robin@example.com',
	avatar: 'https://lh3.googleusercontent.com/a/robin',
	// The operator as migration 000030 leaves it: the global Admin, and Owner
	// of the organization (IMM-2254). The Admin binding alone reads and writes
	// no project.
	roles: [
		{ role: 'Admin', domain: 'global' },
		{ role: 'Organization Owner', domain: 'org:00000000-0000-4000-8000-000000000001' }
	],
	multiple_organizations: false
};

const viewer: Me = { ...robin, roles: [{ role: 'Viewer', domain: 'global' }] };

// An Organization Manager in the default organization may create and change
// its projects and holds Providers: Read there (IMM-2243).
const manager: Me = {
	...robin,
	roles: [{ role: 'Organization Manager', domain: 'org:00000000-0000-4000-8000-000000000001' }]
};

const stockImage = {
	id: '00000000-0000-4000-8000-000000000001',
	name: 'Stock harness',
	description: '',
	reference: '192.168.77.10:30500/huddle-go-harness-claude:abc',
	builtin: true,
	default: true,
	allowed_by: 'system',
	allowed_at: '2026-11-19T00:00:00Z'
};
const codingImage = { ...stockImage, id: 'img-coding', name: 'coding', builtin: false, default: false };

beforeEach(() => {
	vi.clearAllMocks();
	leftPane.clear();
	orgSelection.clear();
	orgFilter.reset();
	try {
		localStorage.clear();
	} catch {
		// no store
	}
	fakeRoute.reset('https://huddle.test/projects');
	listProjectsMock.mockResolvedValue([]);
	createOrgProjectMock.mockResolvedValue(research);
	listOrganizationsMock.mockResolvedValue([defaultOrg]);
	patchProjectMock.mockResolvedValue(research);
	deleteProjectMock.mockResolvedValue(undefined);
	vi.mocked(leaveProject).mockResolvedValue(undefined);
	listProvidersMock.mockResolvedValue([anthropic]);
	listProviderModelsMock.mockResolvedValue([]);
	getMeMock.mockResolvedValue(robin);
	listProjectTokensMock.mockResolvedValue([]);
	vi.mocked(listProjectSecrets).mockResolvedValue([]);
	vi.mocked(listProjectSecretAudit).mockResolvedValue([]);
	vi.mocked(listProjectEgress).mockResolvedValue([]);
	vi.mocked(listDiscoveredEgress).mockResolvedValue([]);
	vi.mocked(getProjectInternetEgress).mockResolvedValue({ enabled: false });
	vi.mocked(listEgressFloor).mockResolvedValue([]);
	vi.mocked(listProjectImages).mockResolvedValue({ images: [stockImage, codingImage], default_image_id: stockImage.id });
	vi.mocked(listProjectImageCatalog).mockResolvedValue([]);
});

describe('projects page', () => {
	it('lists projects with name, slug and provider summary', async () => {
		listProjectsMock.mockResolvedValue([research, ops]);
		render(Page);

		expect(await screen.findByText('Research')).toBeTruthy();
		expect(screen.getByText('Ops')).toBeTruthy();
		expect(screen.getByText('research')).toBeTruthy();
		expect(screen.getByText('All providers')).toBeTruthy();
		expect(screen.getByText('1 provider')).toBeTruthy();
	});

	it('shows the empty state when there are no projects', async () => {
		render(Page);

		expect(await screen.findByText(/No projects yet/)).toBeTruthy();
	});

	it('shows a 403 as an inline message, not a crash', async () => {
		listProjectsMock.mockRejectedValue(new ApiError(403, 'GET /api/v1/projects'));
		render(Page);

		expect(await screen.findByText('You do not have permission to view projects.')).toBeTruthy();
	});

	it('shows a generic message for other list failures', async () => {
		listProjectsMock.mockRejectedValue(new ApiError(503, 'GET /api/v1/projects'));
		render(Page);

		expect(await screen.findByText('Could not load projects. Please try again.')).toBeTruthy();
	});

	it('creates a project from the add form and returns to the list', async () => {
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		expect(await screen.findByRole('heading', { name: 'Add a project' })).toBeTruthy();

		fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Research' } });
		fireEvent.input(screen.getByLabelText('Slug'), { target: { value: 'research' } });
		fireEvent.click(screen.getByRole('button', { name: 'Add project' }));

		await waitFor(() => expect(createOrgProjectMock).toHaveBeenCalledTimes(1));
		// In the one organization there is, through its own route. Providers
		// left at the default, so the key is omitted (it means the same thing
		// and needs no Providers: Read).
		expect(createOrgProjectMock.mock.calls[0][1]).toBe(defaultOrg.id);
		expect(createOrgProjectMock.mock.calls[0][2]).toStrictEqual({ name: 'Research', slug: 'research' });
		// Back on the list, reloaded with the new project included.
		// The "Projects" h1 is always rendered, so wait for the form to close
		// (the save is still in flight until then) before checking the list.
		await waitFor(() => expect(screen.queryByRole('heading', { name: 'Add a project' })).toBeNull());
		expect(screen.getByRole('heading', { name: 'Projects' })).toBeTruthy();
		expect(await screen.findByRole('button', { name: 'Add project' })).toBeTruthy();
	});

	it('reports a 409 from create as "already exists" and keeps the form', async () => {
		createOrgProjectMock.mockRejectedValue(new ApiError(409, 'POST /api/v1/orgs/default/projects'));
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'Research' } });
		fireEvent.input(screen.getByLabelText('Slug'), { target: { value: 'research' } });
		fireEvent.click(screen.getByRole('button', { name: 'Add project' }));

		expect(await screen.findByText('A project with that name or slug already exists.')).toBeTruthy();
		// Still in the form, with the values typed kept.
		expect((screen.getByLabelText('Name') as HTMLInputElement).value).toBe('Research');
	});

	it('never sends allowed_providers once the API refuses the list (a stale /me), and creates without them', async () => {
		listProvidersMock.mockRejectedValue(new ApiError(403, 'GET /api/v1/orgs/x/providers'));
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		expect(await screen.findByText('You need access to the organization providers to change them here.')).toBeTruthy();
		fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Research' } });
		fireEvent.input(screen.getByLabelText('Slug'), { target: { value: 'research' } });
		fireEvent.click(screen.getByRole('button', { name: 'Add project' }));

		await waitFor(() => expect(createOrgProjectMock).toHaveBeenCalledTimes(1));
		expect(createOrgProjectMock.mock.calls[0][2]).toStrictEqual({ name: 'Research', slug: 'research' });
	});

	it('asks before deleting, and deletes on confirm', async () => {
		listProjectsMock.mockResolvedValue([research]);
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
		expect(await screen.findByRole('alertdialog')).toBeTruthy();
		expect(deleteProjectMock).not.toHaveBeenCalled();

		fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
		expect(screen.queryByRole('alertdialog')).toBeNull();

		fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
		await screen.findByRole('alertdialog');
		// The list refetch after the delete comes back empty.
		listProjectsMock.mockResolvedValue([]);
		fireEvent.click(screen.getByRole('button', { name: 'Remove' }));
		await waitFor(() => {
			expect(deleteProjectMock).toHaveBeenCalledWith(undefined, research.id);
		});
		expect(await screen.findByText(/No projects yet/)).toBeTruthy();
	});

	it('Escape closes the Remove dialog and deletes nothing (IMM-2803)', async () => {
		listProjectsMock.mockResolvedValue([research]);
		render(Page);
		const opener = await screen.findByRole('button', { name: 'Delete' });
		opener.focus();
		fireEvent.click(opener);
		fireEvent.keyDown(await screen.findByRole('alertdialog', { name: 'Remove “Research”?' }), { key: 'Escape' });
		expect(screen.queryByRole('alertdialog')).toBeNull();
		expect(deleteProjectMock).not.toHaveBeenCalled();
		expect(document.activeElement).toBe(opener);
	});

	it('shows a refused delete on the list', async () => {
		listProjectsMock.mockResolvedValue([research]);
		deleteProjectMock.mockRejectedValue(new ApiError(403, `DELETE /api/v1/projects/${research.id}`));
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Delete' }));
		await screen.findByRole('alertdialog');
		fireEvent.click(screen.getByRole('button', { name: 'Remove' }));

		// The dialog closes once the refusal is in; then the message must be on
		// the list view (a plain assertion, so a missing render fails fast).
		await waitFor(() => expect(deleteProjectMock).toHaveBeenCalledTimes(1));
		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
		expect(screen.queryByRole('alert')?.textContent).toBe('You do not have permission to do that.');
		// Still on the list, with the project kept.
		expect(screen.getByText('Research')).toBeTruthy();
	});

	describe('Leave project (IMM-2764)', () => {
		const member: Me = { ...robin, roles: [{ role: 'Contributor', domain: research.id }] };

		it('shows only to someone with a binding in that project', async () => {
			getMeMock.mockResolvedValue(member);
			listProjectsMock.mockResolvedValue([research, ops]);
			render(Page);
			await screen.findByText('Ops');
			// One button: for Research, where the binding is, not for Ops.
			expect(screen.getAllByRole('button', { name: /^Leave / })).toHaveLength(1);
			const row = screen.getByText('Research').closest('li') as HTMLElement;
			expect(within(row).getByRole('button', { name: 'Leave Research' })).toBeTruthy();
		});

		it('is not offered for an organization-level role', async () => {
			listProjectsMock.mockResolvedValue([research]);
			render(Page);
			await screen.findByText('Research');
			expect(screen.queryByRole('button', { name: /^Leave / })).toBeNull();
		});

		it('Escape closes the Leave dialog and leaves nothing', async () => {
			getMeMock.mockResolvedValue(member);
			listProjectsMock.mockResolvedValue([research]);
			render(Page);
			fireEvent.click(await screen.findByRole('button', { name: 'Leave Research' }));
			fireEvent.keyDown(await screen.findByRole('alertdialog', { name: 'Leave “Research”?' }), { key: 'Escape' });
			expect(screen.queryByRole('alertdialog')).toBeNull();
			expect(vi.mocked(leaveProject)).not.toHaveBeenCalled();
		});

		it('asks first, then leaves and refreshes', async () => {
			getMeMock.mockResolvedValue(member);
			listProjectsMock.mockResolvedValue([research]);
			render(Page);
			fireEvent.click(await screen.findByRole('button', { name: 'Leave Research' }));
			await screen.findByRole('alertdialog', { name: 'Leave “Research”?' });
			expect(vi.mocked(leaveProject)).not.toHaveBeenCalled();
			fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
			expect(screen.queryByRole('alertdialog')).toBeNull();

			fireEvent.click(screen.getByRole('button', { name: 'Leave Research' }));
			await screen.findByRole('alertdialog');
			listProjectsMock.mockResolvedValue([]);
			getMeMock.mockResolvedValue({ ...member, roles: [] });
			fireEvent.click(screen.getByRole('button', { name: 'Leave' }));
			await waitFor(() => expect(vi.mocked(leaveProject)).toHaveBeenCalledWith(undefined, research.id));
			expect(await screen.findByText(/No projects yet/)).toBeTruthy();
		});
	});

	it('hides add, edit and delete from a user without project write access', async () => {
		getMeMock.mockResolvedValue(viewer);
		listProjectsMock.mockResolvedValue([research]);
		render(Page);

		expect(await screen.findByText('Research')).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Add project' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();
	});

	it('makes the providers read-only in the add form when they fail to load', async () => {
		listProvidersMock.mockRejectedValue(new ApiError(503, 'GET /api/v1/orgs/x/providers'));
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		expect(await screen.findByText('Could not load providers, so they cannot be changed here.')).toBeTruthy();
		expect(screen.queryByLabelText('Choose providers')).toBeNull();
	});

	it("offers an all-models provider's upstream models in the picker", async () => {
		const local: Provider = { ...anthropic, id: '55555555-5555-4555-8555-555555555555', name: 'Local', allowed_models: [] };
		listProvidersMock.mockResolvedValue([local]);
		listProviderModelsMock.mockResolvedValue(['llama3']);
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		await waitFor(() => expect((screen.getByLabelText('Choose providers') as HTMLInputElement).disabled).toBe(false));
		fireEvent.click(screen.getByLabelText('Choose providers'));

		await waitFor(() => expect(screen.getByLabelText('Model for Local').tagName).toBe('SELECT'));
		expect(listProviderModelsMock).toHaveBeenCalledWith(undefined, defaultOrg.id, local.id);
		expect(screen.getByRole('option', { name: 'llama3' })).toBeTruthy();
	});
});
describe('projects page with organizations (IMM-2185)', () => {
	const acme: Organization = { ...defaultOrg, id: '00000000-0000-4000-8000-000000000002', name: 'Acme', slug: 'acme', created_by: 'u' };
	const acmeOps: Project = { ...ops, organization_id: acme.id, organization_slug: 'acme' };
	const acmeManager: Me = {
		...robin,
		roles: [{ role: 'Organization Manager', domain: `org:${acme.id}` }],
		multiple_organizations: true
	};
	// The operator owns both organizations (000030), so it may choose between them.
	const multi: Me = { ...robin, roles: [...robin.roles, { role: 'Organization Owner', domain: `org:${acme.id}` }], multiple_organizations: true };

	it('uses the long form for a caller in one organization of several', async () => {
		getMeMock.mockResolvedValue(multi);
		listOrganizationsMock.mockResolvedValue([acme]);
		listProjectsMock.mockResolvedValue([acmeOps]);
		render(Page);

		// Found by its name alone, so a short-form link fails on its href, not on the lookup.
		const link = await screen.findByRole('link', { name: 'Ops' });
		// Add project appears once /me has answered, in the same update as the form.
		await screen.findByRole('button', { name: 'Add project' });
		expect(link.getAttribute('href')).toBe(`/projects/${acmeOps.slug}/sessions?org=${acmeOps.organization_slug}`);
		expect(screen.getByRole('list', { name: 'Projects in Acme' })).toBeTruthy();
	});

	it('links a project in the short form with one organization, ungrouped', async () => {
		listProjectsMock.mockResolvedValue([research]);
		render(Page);

		expect((await screen.findByRole('link', { name: 'Research' })).getAttribute('href')).toBe(`/projects/${research.slug}/sessions?org=${research.organization_slug}`);
		expect(screen.queryByLabelText('Organization')).toBeNull();
		expect(screen.queryByRole('link', { name: 'Default' })).toBeNull();
	});

	it('groups by organization with several, links in the long form, and filters', async () => {
		getMeMock.mockResolvedValue(multi);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		listProjectsMock.mockResolvedValue([research, acmeOps]);
		render(Page);

		const acmeList = await screen.findByRole('list', { name: 'Projects in Acme' });
		expect(within(acmeList).getByRole('link', { name: 'Ops' }).getAttribute('href')).toBe(`/projects/${acmeOps.slug}/sessions?org=${acmeOps.organization_slug}`);
		const defaultList = screen.getByRole('list', { name: 'Projects in Default' });
		expect(within(defaultList).getByRole('link', { name: 'Research' }).getAttribute('href')).toBe(
			`/projects/${research.slug}/sessions?org=${research.organization_slug}`
		);
		expect(screen.getByRole('link', { name: 'Acme' }).getAttribute('href')).toBe('/orgs/acme');

		// Not loaded into the menu yet: every organization shows, and the filter is the shared combobox, not a native select.
		expect(screen.queryByRole('combobox', { name: 'Organization' })).toBeNull();
		expect(screen.getByRole('button', { name: 'Showing: All Organizations' })).toBeTruthy();
	});

	describe('one org picker (IMM-2793)', () => {
		beforeEach(() => {
			getMeMock.mockResolvedValue(multi);
			listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
			listProjectsMock.mockResolvedValue([research, acmeOps]);
			orgSelection.load('u', [acme, defaultOrg]);
			orgSelection.select(acme.id);
		});

		it('defaults to the working organization, and says so', async () => {
			render(Page);
			await screen.findByRole('list', { name: 'Projects in Acme' });
			expect(screen.queryByRole('list', { name: 'Projects in Default' })).toBeNull();
			expect(screen.getByText('Working in:').textContent).toBe('Working in: Acme');
			expect(screen.getByText('Showing:')).toBeTruthy();
			expect(screen.getByRole('button', { name: 'Showing: Acme' })).toBeTruthy();
			expect(document.querySelector('select#org-filter')).toBeNull();
		});

		it('widens to All organizations as a view filter, persisted, without changing the working organization', async () => {
			render(Page);
			await screen.findByRole('list', { name: 'Projects in Acme' });
			await fireEvent.click(screen.getByRole('button', { name: 'Showing: Acme' }));
			await fireEvent.click(screen.getByRole('option', { name: 'All Organizations' }));
			await screen.findByRole('list', { name: 'Projects in Default' });
			expect(screen.getByRole('list', { name: 'Projects in Acme' })).toBeTruthy();
			expect(screen.getByRole('button', { name: 'Showing: All Organizations' })).toBeTruthy();
			expect(orgSelection.selected?.id).toBe(acme.id);
			expect(screen.getByText('Working in:').textContent).toBe('Working in: Acme');
			// The same persistence as the Sessions popout: the shared filter holds it.
			expect(orgFilter.scope('u', acme.id, [acme.id, defaultOrg.id])).toBe('all');
		});

		it('reads the filter the Sessions popout set, and is voided by switching the working organization', async () => {
			orgFilter.choose('u', acme.id, 'all');
			render(Page);
			await screen.findByRole('list', { name: 'Projects in Default' });
			orgSelection.select(defaultOrg.id);
			await waitFor(() => expect(screen.queryByRole('list', { name: 'Projects in Acme' })).toBeNull());
			expect(screen.getByRole('list', { name: 'Projects in Default' })).toBeTruthy();
		});
	});

	it("lets an Organization Manager change only its organization's projects", async () => {
		getMeMock.mockResolvedValue(acmeManager);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		listProjectsMock.mockResolvedValue([research, acmeOps]);
		render(Page);

		const acmeList = await screen.findByRole('list', { name: 'Projects in Acme' });
		await waitFor(() => expect(within(acmeList).getByRole('button', { name: 'Edit' })).toBeTruthy());
		expect(within(acmeList).getByRole('button', { name: 'Delete' })).toBeTruthy();
		const defaultList = screen.getByRole('list', { name: 'Projects in Default' });
		expect(within(defaultList).queryByRole('button', { name: 'Edit' })).toBeNull();
		expect(within(defaultList).queryByRole('button', { name: 'Delete' })).toBeNull();
	});

	it('creates in the one organization an Organization Manager may create in', async () => {
		getMeMock.mockResolvedValue(acmeManager);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		// One choice: shown, not offered.
		expect(await screen.findByText('Acme (acme)')).toBeTruthy();
		expect(screen.queryByRole('combobox', { name: 'Organization' })).toBeNull();
		fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Ops' } });
		fireEvent.input(screen.getByLabelText('Slug'), { target: { value: 'ops' } });
		fireEvent.click(screen.getByRole('button', { name: 'Add project' }));

		await waitFor(() => expect(createOrgProjectMock).toHaveBeenCalledWith(undefined, acme.id, { name: 'Ops', slug: 'ops' }));
	});

	it('opens the add form on the organization named by ?new= (IMM-2558)', async () => {
		fakeRoute.reset(`https://huddle.test/projects?new=${defaultOrg.id}`);
		getMeMock.mockResolvedValue(multi);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		render(Page);

		const select = await screen.findByRole('combobox', { name: 'Organization' });
		expect((select as HTMLSelectElement).value).toBe(defaultOrg.id);
		expect(screen.getByRole('heading', { name: 'Add a project' })).toBeTruthy();
	});

	it('ignores ?new= for an organization the caller may not create projects in', async () => {
		fakeRoute.reset('https://huddle.test/projects?new=00000000-0000-4000-8000-0000000000ff');
		getMeMock.mockResolvedValue(multi);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		render(Page);

		await screen.findByRole('button', { name: 'Add project' });
		expect(screen.queryByRole('heading', { name: 'Add a project' })).toBeNull();
	});

	it('lets the operator, Admin and Owner of two organizations, choose the organization of a new project', async () => {
		getMeMock.mockResolvedValue(multi);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		const select = await screen.findByRole('combobox', { name: 'Organization' });
		expect(within(select).getAllByRole('option').map((o) => o.textContent)).toEqual(['Acme (acme)', 'Default (default)']);
		fireEvent.change(select, { target: { value: defaultOrg.id } });
		fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Ops' } });
		fireEvent.input(screen.getByLabelText('Slug'), { target: { value: 'ops' } });
		fireEvent.click(screen.getByRole('button', { name: 'Add project' }));

		await waitFor(() => expect(createOrgProjectMock).toHaveBeenCalledWith(undefined, defaultOrg.id, { name: 'Ops', slug: 'ops' }));
	});

	it("offers only the chosen organization's providers, and forgets the choice made from another", async () => {
		const acmeProvider: Provider = { ...anthropic, id: '66666666-6666-4666-8666-666666666666', name: 'Acme only' };
		getMeMock.mockResolvedValue(multi);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		listProvidersMock.mockImplementation(async (_c, org) => (org === acme.id ? [acmeProvider] : [anthropic]));
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		// Acme is the first choice, so its providers come first.
		await waitFor(() => expect(listProvidersMock).toHaveBeenCalledWith(undefined, acme.id));
		await waitFor(() => expect((screen.getByLabelText('Choose providers') as HTMLInputElement).disabled).toBe(false));
		fireEvent.click(screen.getByLabelText('Choose providers'));
		expect(await screen.findByLabelText('Acme only')).toBeTruthy();
		expect(screen.queryByLabelText('Anthropic')).toBeNull();

		fireEvent.change(screen.getByRole('combobox', { name: 'Organization' }), { target: { value: defaultOrg.id } });
		await waitFor(() => expect(listProvidersMock).toHaveBeenCalledWith(undefined, defaultOrg.id));
		// Back to every provider, and the other organization's provider is gone.
		await waitFor(() => expect((screen.getByLabelText('Every provider') as HTMLInputElement).checked).toBe(true));
		fireEvent.click(screen.getByLabelText('Choose providers'));
		expect(await screen.findByLabelText('Anthropic')).toBeTruthy();
		expect(screen.queryByLabelText('Acme only')).toBeNull();
	});

	it("drops a slow answer for an organization the form has left", async () => {
		const acmeProvider: Provider = { ...anthropic, id: '66666666-6666-4666-8666-666666666666', name: 'Acme only' };
		let answerAcme: (p: Provider[]) => void = () => {};
		getMeMock.mockResolvedValue(multi);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		listProvidersMock.mockImplementation((_c, org) =>
			org === acme.id ? new Promise<Provider[]>((r) => (answerAcme = r)) : Promise.resolve([anthropic])
		);
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		await waitFor(() => expect(listProvidersMock).toHaveBeenCalledWith(undefined, acme.id));
		fireEvent.change(await screen.findByRole('combobox', { name: 'Organization' }), { target: { value: defaultOrg.id } });
		await waitFor(() => expect((screen.getByLabelText('Choose providers') as HTMLInputElement).disabled).toBe(false));

		// Acme's answer lands after the switch: it must not replace default's providers.
		answerAcme([acmeProvider]);
		await new Promise((r) => setTimeout(r, 20));
		fireEvent.click(screen.getByLabelText('Choose providers'));
		expect(await screen.findByLabelText('Anthropic')).toBeTruthy();
		expect(screen.queryByLabelText('Acme only')).toBeNull();
	});

	it('does not ask for providers in an organization where /me shows no Providers: Read', async () => {
		// An Organization Manager of acme only: default is not creatable, and an edit there is not offered.
		getMeMock.mockResolvedValue(acmeManager);
		listOrganizationsMock.mockResolvedValue([acme, defaultOrg]);
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		await waitFor(() => expect(listProvidersMock).toHaveBeenCalledWith(undefined, acme.id));
		expect(listProvidersMock).not.toHaveBeenCalledWith(undefined, defaultOrg.id);
	});

	it('creates nothing and says so when no organization is listed (no flat create exists)', async () => {
		listOrganizationsMock.mockResolvedValue([]);
		render(Page);

		fireEvent.click(await screen.findByRole('button', { name: 'Add project' }));
		fireEvent.input(await screen.findByLabelText('Name'), { target: { value: 'Ops' } });
		fireEvent.input(screen.getByLabelText('Slug'), { target: { value: 'ops' } });
		fireEvent.click(screen.getByRole('button', { name: 'Add project' }));

		expect(await screen.findByText('Create an organization first.')).toBeTruthy();
		expect(createOrgProjectMock).not.toHaveBeenCalled();
	});
});

// The edit page as tabs (IMM-2459).
describe('the Organizations section menu (IMM-2941)', () => {
	it('is the left pane while the page shows, for the selected organization, with Projects open', async () => {
		orgSelection.load('u', [defaultOrg]);
		render(Page);
		await waitFor(() => expect(leftPane.current?.label).toBe('Organization'));
		expect(leftPane.current?.level).toBe('section');
		cleanup();
		// It goes with the page.
		expect(leftPane.current).toBeNull();
	});
});

describe('the edit page moved to /projects/<slug>/<page> (IMM-3310)', () => {
	const projectManager: Me = { ...robin, roles: [{ role: 'Project Manager', domain: research.id }] };

	it('sends Edit to the General page of the project', async () => {
		listProjectsMock.mockResolvedValue([research]);
		render(Page);
		fireEvent.click(await screen.findByRole('button', { name: 'Edit' }));
		await waitFor(() => expect(fakeRoute.href).toBe('https://huddle.test/projects/research/general?org=default'));
	});

	it('gives a Project Manager an Images button, not Edit, that opens the Images page', async () => {
		getMeMock.mockResolvedValue(projectManager);
		listProjectsMock.mockResolvedValue([research]);
		render(Page);
		fireEvent.click(await screen.findByRole('button', { name: 'Images of Research' }));
		expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
		await waitFor(() => expect(fakeRoute.href).toBe('https://huddle.test/projects/research/images?org=default'));
	});

	// Old ?edit=<id or slug>[&tab=<tab>] links, which the MCP sign-in callback also uses.
	it.each([
		['', 'general'],
		['&tab=general', 'general'],
		['&tab=providers', 'providers'],
		['&tab=default', 'providers'],
		['&tab=kubernetes', 'general'],
		['&tab=instructions', 'instructions'],
		['&tab=mcp', 'mcp-servers'],
		['&tab=nonsense', 'general']
	])('redirects ?edit=<id>%s to the %s page', async (tab, page) => {
		listProjectsMock.mockResolvedValue([research]);
		fakeRoute.reset(`https://huddle.test/projects?edit=${research.id}${tab}`);
		render(Page);
		await waitFor(() => expect(fakeRoute.href).toBe(`https://huddle.test/projects/research/${page}?org=default`));
	});

	it('accepts the slug in ?edit= and keeps the MCP sign-in result', async () => {
		listProjectsMock.mockResolvedValue([research]);
		fakeRoute.reset('https://huddle.test/projects?edit=research&tab=mcp&mcp_result=connected&mcp_server=monarch');
		render(Page);
		await waitFor(() => expect(fakeRoute.href).toBe('https://huddle.test/projects/research/mcp-servers?org=default&mcp_result=connected&mcp_server=monarch'));
	});

	it('does not repeat org when the old link already has one', async () => {
		listProjectsMock.mockResolvedValue([research]);
		fakeRoute.reset('https://huddle.test/projects?edit=research&tab=mcp&org=default&mcp_result=connected');
		render(Page);
		await waitFor(() => expect(fakeRoute.href).toBe('https://huddle.test/projects/research/mcp-servers?org=default&mcp_result=connected'));
	});

	it('stays on the list for a project that is not there', async () => {
		listProjectsMock.mockResolvedValue([research]);
		fakeRoute.reset('https://huddle.test/projects?edit=no-such-project');
		render(Page);
		await screen.findByRole('heading', { name: 'Projects' });
		expect(fakeRoute.href).toBe('https://huddle.test/projects?edit=no-such-project');
	});
});

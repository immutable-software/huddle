import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within, cleanup } from '@testing-library/svelte';
import Fixture from '$lib/testing/ProjectSettingsFixture.svelte';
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
import { projectSectionHref } from '$lib/routing';
// The Default model section is stood in for (its own test covers it); the page's own route is a fake page whose goto moves it.
vi.mock('./ProjectDefault.svelte', async () => ({ default: (await import('$lib/testing/Marker.svelte')).default }));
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


const reload = vi.fn(async () => {});
/** Open one settings page of Research as the caller /me names (the layout's job in the app). */
async function openPage(page: string, project: Project = research) {
	const me = await getMeMock();
	fakeRoute.reset(`https://huddle.test${projectSectionHref(project, page as 'general').split('?')[0]}`);
	render(Fixture, { project, me, page, reload });
}

describe('the General and Providers pages (IMM-3310)', () => {
	const nameField = () => screen.getByLabelText(/^Name/) as HTMLInputElement;

	it('saves the name from General by project id and stays on the page, reloading the project', async () => {
		listProjectsMock.mockResolvedValue([research]);
		await openPage('general');
		await fireEvent.input(nameField(), { target: { value: 'Research 2' } });
		fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(patchProjectMock).toHaveBeenCalledWith(undefined, research.id, expect.objectContaining({ name: 'Research 2' })));
		await waitFor(() => expect(reload).toHaveBeenCalled());
		expect(screen.queryByRole('tab')).toBeNull();
		expect(screen.queryByRole('link', { name: 'Back to projects' })).toBeNull();
	});

	it('asks for the project\'s own organization\'s providers on Providers, and shows the Default model section under the form', async () => {
		await openPage('providers');
		await waitFor(() => expect(listProvidersMock).toHaveBeenCalledWith(undefined, research.organization_id));
		await waitFor(() => expect((screen.getByLabelText('Choose providers') as HTMLInputElement).disabled).toBe(false));
		expect(screen.getByTestId('marker')).toBeTruthy();
		// The Default model section sits under the form, not in it.
		expect(screen.getByTestId('marker').closest('form')).toBeNull();
		expect(screen.queryByRole('tab')).toBeNull();
		expect(screen.queryByText(/Kubernetes/i)).toBeNull();
	});

	it('saves the providers from Providers, with its own Save', async () => {
		await openPage('providers');
		await waitFor(() => expect((screen.getByLabelText('Choose providers') as HTMLInputElement).disabled).toBe(false));
		fireEvent.click(screen.getByLabelText('Choose providers'));
		fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(patchProjectMock).toHaveBeenCalledTimes(1));
		expect(patchProjectMock.mock.calls[0][2]).toStrictEqual({ name: 'Research', allowed_providers: [{ provider_id: anthropic.id }] });
	});

	it('never sends allowed_providers once the API refuses the list (a stale /me)', async () => {
		listProvidersMock.mockRejectedValue(new ApiError(403, 'GET', undefined));
		await openPage('general');
		await waitFor(() => expect(listProvidersMock).toHaveBeenCalled());
		fireEvent.input(screen.getByLabelText(/^Name/), { target: { value: 'Renamed' } });
		fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(patchProjectMock).toHaveBeenCalledTimes(1));
		expect(patchProjectMock.mock.calls[0][2]).toStrictEqual({ name: 'Renamed' });
	});

	it('does not offer the Default model section on General', async () => {
		await openPage('general');
		expect(screen.queryByTestId('marker')).toBeNull();
	});

	it('shows the form pages to nobody without Projects: Patch, and still its own pages', async () => {
		getMeMock.mockResolvedValue({ ...robin, roles: [{ role: 'Contributor', domain: research.id }] });
		await openPage('general');
		expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
		// Not a blank page: the alert says why, and links the first page this caller can open (a Contributor's landing page).
		const alert = screen.getByRole('alert');
		expect(alert.textContent).toContain('You do not have permission');
		expect(within(alert).getByRole('link').getAttribute('href')).toBe('/projects/research/sessions?org=default');
	});
});

describe('the other own pages (IMM-3310)', () => {
	it('shows the slug fixed on General, not editable', async () => {
		await openPage('general');
		expect(screen.queryByLabelText('Slug')).toBeNull();
		expect((screen.getByLabelText('Name') as HTMLInputElement).value).toBe('Research');
	});

	it('shows the Tokens section, and Rotate confirms and shows the new secret once (IMM-2842)', async () => {
		const t = { id: 't1', name: 'backend', role: 'Agent Client', permissions: [], status: 'active', created_by: 'u', created_at: '2026-11-01T00:00:00Z', last_used_at: null, expires_at: null, revoked_at: null, rotated_at: null } as never;
		listProjectTokensMock.mockResolvedValue([t]);
		vi.mocked(rotateProjectToken).mockResolvedValue({ token: { ...(t as object), name: 'backend-2' } as never, secret: 'hgo_' + 'C'.repeat(43), previous: t });
		await openPage('tokens');
		await waitFor(() => expect(listProjectTokensMock).toHaveBeenCalledWith(undefined, research.id));
		fireEvent.click(await screen.findByRole('button', { name: 'Rotate' }));
		fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Rotate' }));
		await waitFor(() => expect(rotateProjectToken).toHaveBeenCalledWith(undefined, research.id, 't1'));
		expect((await screen.findByRole('region', { name: 'New token secret' })).textContent).toContain('You will not see it again');
	});

	it("shows the API's problem detail rather than the raw operation", async () => {
		patchProjectMock.mockRejectedValue(
			new ApiError(422, `PATCH /api/v1/projects/${research.id}`, {
				type: 'about:blank',
				title: 'Unprocessable Entity',
				detail: 'validation failed',
				errors: [{ location: 'body.name', message: 'expected length >= 1' }]
			})
		);
		await openPage('general');
		fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
		expect(await screen.findByText('validation failed: body.name: expected length >= 1')).toBeTruthy();
		expect(screen.queryByText(/answered 422/)).toBeNull();
	});
});

describe('leaving a settings page with an unsaved change (IMM-3310)', () => {
	// The page counts as unsaved while closing the tab would warn.
	const unsaved = () => {
		const e = new Event('beforeunload', { cancelable: true });
		window.dispatchEvent(e);
		return e.defaultPrevented;
	};
	it('stops a navigation to another page and asks, then leaves on Discard changes', async () => {
		let guard: ((n: { cancel: () => void; to: { url: URL } | null }) => void) | undefined;
		vi.mocked(beforeNavigate).mockImplementation((fn) => {
			guard = fn as typeof guard;
		});
		await openPage('general');
		const field = screen.getByLabelText(/^Name/) as HTMLInputElement;
		await fireEvent.input(field, { target: { value: 'Changed' } });
		const cancel = vi.fn();
		// The form reports the change after it renders.
		await waitFor(() => {
			guard?.({ cancel, to: { url: new URL('https://huddle.test/projects/research/sessions') } });
			expect(cancel).toHaveBeenCalled();
		});
		const dialog = await screen.findByRole('alertdialog', { name: 'Discard unsaved changes?' });
		expect(within(dialog).getByText(/changes that are not saved/)).toBeTruthy();
		fireEvent.click(within(dialog).getByRole('button', { name: 'Discard changes' }));
		await waitFor(() => expect(fakeRoute.href).toContain('/projects/research/sessions'));
	});

	it('does not stop a navigation to another site, or a reload or close (the browser asks for those)', async () => {
		let guard: ((n: { cancel: () => void; to: { url: URL } | null; type?: string }) => void) | undefined;
		vi.mocked(beforeNavigate).mockImplementation((fn) => {
			guard = fn as typeof guard;
		});
		await openPage('general');
		await fireEvent.input(screen.getByLabelText(/^Name/), { target: { value: 'Changed' } });
		await waitFor(() => expect(unsaved()).toBe(true));
		const other = { cancel: vi.fn(), to: { url: new URL('https://example.com/projects/research/sessions') }, type: 'link' };
		guard?.(other);
		expect(other.cancel).not.toHaveBeenCalled();
		const close = { cancel: vi.fn(), to: { url: new URL('https://huddle.test/projects/research/sessions') }, type: 'leave' };
		guard?.(close);
		expect(close.cancel).not.toHaveBeenCalled();
		expect(screen.queryByRole('alertdialog', { name: 'Discard unsaved changes?' })).toBeNull();
	});

	it('keeps editing on Keep editing and on Escape', async () => {
		let guard: ((n: { cancel: () => void; to: { url: URL } | null }) => void) | undefined;
		vi.mocked(beforeNavigate).mockImplementation((fn) => {
			guard = fn as typeof guard;
		});
		await openPage('general');
		const field = screen.getByLabelText(/^Name/) as HTMLInputElement;
		await fireEvent.input(field, { target: { value: 'Changed' } });
		await waitFor(() => expect(unsaved()).toBe(true));
		for (const dismiss of ['button', 'escape']) {
			guard?.({ cancel: vi.fn(), to: { url: new URL('https://huddle.test/projects/research/sessions') } });
			const dialog = await screen.findByRole('alertdialog', { name: 'Discard unsaved changes?' });
			if (dismiss === 'button') fireEvent.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
			else fireEvent.keyDown(dialog, { key: 'Escape' });
			expect(screen.queryByRole('alertdialog')).toBeNull();
			expect(field.value).toBe('Changed');
			expect(fakeRoute.href).toContain('/projects/research/general');
		}
	});

	it('counts a providers change alone as unsaved', async () => {
		await openPage('providers');
		await waitFor(() => expect((screen.getByLabelText('Choose providers') as HTMLInputElement).disabled).toBe(false));
		fireEvent.click(screen.getByLabelText('Choose providers'));
		await waitFor(() => expect(unsaved()).toBe(true));
	});

	describe('closing or reloading the tab', () => {
		const ev = () => {
			const e = new Event('beforeunload', { cancelable: true });
			window.dispatchEvent(e);
			return e.defaultPrevented;
		};

		it('warns only while there is a change', async () => {
			await openPage('general');
			expect(ev()).toBe(false);
			fireEvent.input(screen.getByLabelText(/^Name/), { target: { value: 'Changed' } });
			await waitFor(() => expect(ev()).toBe(true));
			fireEvent.input(screen.getByLabelText(/^Name/), { target: { value: 'Research' } });
			await waitFor(() => expect(ev()).toBe(false));
		});

		it('does not warn after the change was saved', async () => {
			await openPage('general');
			fireEvent.input(screen.getByLabelText(/^Name/), { target: { value: 'Changed' } });
			await waitFor(() => expect(ev()).toBe(true));
			fireEvent.click(screen.getByRole('button', { name: 'Save' }));
			await waitFor(() => expect(patchProjectMock).toHaveBeenCalledTimes(1));
			await waitFor(() => expect(ev()).toBe(false));
		});

		it('says it saved when only the refresh failed, and is no longer unsaved', async () => {
			reload.mockRejectedValueOnce(new Error('offline'));
			await openPage('general');
			fireEvent.input(screen.getByLabelText(/^Name/), { target: { value: 'Changed' } });
			await waitFor(() => expect(ev()).toBe(true));
			fireEvent.click(screen.getByRole('button', { name: 'Save' }));
			expect((await screen.findByRole('alert')).textContent).toContain('Saved, but could not refresh');
			expect(patchProjectMock).toHaveBeenCalledTimes(1);
			expect(ev()).toBe(false);
		});
	});

	it('does not stop a clean page', async () => {
		let guard: ((n: { cancel: () => void; to: { url: URL } | null }) => void) | undefined;
		vi.mocked(beforeNavigate).mockImplementation((fn) => {
			guard = fn as typeof guard;
		});
		await openPage('general');
		const cancel = vi.fn();
		guard?.({ cancel, to: { url: new URL('https://huddle.test/projects/research/sessions') } });
		expect(cancel).not.toHaveBeenCalled();
	});
});

describe('project Images tab', () => {
	const projectManager: Me = { ...robin, roles: [{ role: 'Project Manager', domain: research.id }] };
	const contributor: Me = { ...robin, roles: [{ role: 'Contributor', domain: research.id }] };
	const imagesPanel = () => document.body;

	it('is read-only for a Contributor', async () => {
		getMeMock.mockResolvedValue(contributor);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('images');
		expect(screen.queryByRole('button', { name: 'Images of Research' })).toBeNull();
		const panel = imagesPanel();
		expect(await within(panel).findByText('coding')).toBeTruthy();
		expect(within(panel).queryByRole('button')).toBeNull();
		expect(within(panel).getByText(/Only a Project Manager/)).toBeTruthy();
		expect(vi.mocked(listProjectImageCatalog)).not.toHaveBeenCalled();
	});

	it('gives an Organization Owner the controls on the Images tab', async () => {
		listProjectsMock.mockResolvedValue([research]);
		await openPage('images');
		expect(await within(imagesPanel()).findByRole('button', { name: 'Remove coding' })).toBeTruthy();
	});
});

// The Skills tab (IMM-2880): every member reads it; a Project Manager and above change it.
describe('project Skills tab', () => {
	const projectManager: Me = { ...robin, roles: [{ role: 'Project Manager', domain: research.id }] };
	const contributor: Me = { ...robin, roles: [{ role: 'Contributor', domain: research.id }] };
	const skillsPanel = () => document.body;
	const effective = vi.fn();

	beforeEach(() => {
		effective.mockResolvedValue([
			{ id: 'a', name: 'wiki', description: 'd', tier: 'organization', file_count: 1, size_bytes: 10, sha256: 'x', updated_at: '', switched_off: false },
			{ id: 'b', name: 'mine', description: 'd', tier: 'project', file_count: 1, size_bytes: 10, sha256: 'x', updated_at: '', switched_off: false }
		]);
		vi.mocked(skillsRegistry).mockReturnValue({ path: '/x', effective } as unknown as SkillsRegistry);
	});

	it('is read-only for a Contributor: the effective list with downloads, no switch and no form', async () => {
		getMeMock.mockResolvedValue(contributor);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('skills');
		expect(await within(skillsPanel()).findByText('wiki', { selector: 'code' })).toBeTruthy();
		expect(vi.mocked(skillsRegistry)).toHaveBeenCalledWith({ tier: 'project', id: research.id });
		expect(within(skillsPanel()).queryAllByRole('button')).toEqual([]);
		expect(within(skillsPanel()).queryByRole('checkbox')).toBeNull();
		expect(within(skillsPanel()).queryByRole('form')).toBeNull();
	});

	it('gives a Project Manager the switch, the upload form and delete on its own skill', async () => {
		getMeMock.mockResolvedValue(projectManager);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('skills');
		expect(await within(skillsPanel()).findByRole('checkbox', { name: /Use in this project/ })).toBeTruthy();
		expect(within(skillsPanel()).getByRole('form', { name: 'Add a skill' })).toBeTruthy();
		expect(within(skillsPanel()).getByRole('button', { name: 'Delete mine' })).toBeTruthy();
	});
});

// The Profiles tab (IMM-2894): every member reads it; a Project Manager and above change it.
describe('project Profiles tab', () => {
	const projectManager: Me = { ...robin, roles: [{ role: 'Project Manager', domain: research.id }] };
	const contributor: Me = { ...robin, roles: [{ role: 'Contributor', domain: research.id }] };
	const profilesPanel = () => document.body;
	const effective = vi.fn();
	const profile = (id: string, name: string, tier: string) => ({
		id, name, description: 'd', tier, provider_id: null, model: null, allowed_tools: null, system_prompt: '',
		created_by: 'u', updated_by: 'u', created_at: '', updated_at: '', switched_off: false
	});

	beforeEach(() => {
		effective.mockResolvedValue([profile('a', 'reviewer', 'organization'), profile('b', 'mine', 'project')]);
		vi.mocked(profilesRegistry).mockReturnValue({ path: '/x', effective } as unknown as ProfilesRegistry);
	});

	it('is read-only for a Contributor: the effective list with tiers, no switch and no form', async () => {
		getMeMock.mockResolvedValue(contributor);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('profiles');
		expect(await within(profilesPanel()).findByText('reviewer', { selector: 'code' })).toBeTruthy();
		expect(vi.mocked(profilesRegistry)).toHaveBeenCalledWith({ tier: 'project', id: research.id });
		expect(within(profilesPanel()).queryAllByRole('button')).toEqual([]);
		expect(within(profilesPanel()).queryByRole('checkbox')).toBeNull();
	});

	it('gives a Project Manager the switch, the add button and edit and delete on its own profile', async () => {
		getMeMock.mockResolvedValue(projectManager);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('profiles');
		expect(await within(profilesPanel()).findByRole('checkbox', { name: /Use in this project/ })).toBeTruthy();
		expect(within(profilesPanel()).getByRole('button', { name: 'Add profile...' })).toBeTruthy();
		expect(within(profilesPanel()).getByRole('button', { name: 'Edit mine' })).toBeTruthy();
		expect(within(profilesPanel()).getByRole('button', { name: 'Delete mine' })).toBeTruthy();
	});
});

// The Integrations tab (IMM-2999): every member reads the links; a Project Manager and above link and unlink.
describe('project Integrations tab', () => {
	const projectManager: Me = { ...robin, roles: [{ role: 'Project Manager', domain: research.id }] };
	const contributor: Me = { ...robin, roles: [{ role: 'Contributor', domain: research.id }] };
	const panel = () => document.body;
	const link = {
		id: '22222222-2222-4222-8222-222222222222', kind: 'slack', resource_kind: 'channel', resource_id: 'C1',
		resource_label: '#general', created_by: 'u', created_at: '2026-12-01T00:00:00Z'
	};

	beforeEach(() => {
		vi.mocked(listProjectIntegrations).mockResolvedValue({ links: [link], linkable: [{ kind: 'slack', name: 'Slack', description: '' }], configurable: [] });
		vi.mocked(listIntegrationCandidates).mockResolvedValue([]);
	});

	it('is read-only for a Contributor: the links, no unlink and no link form', async () => {
		getMeMock.mockResolvedValue(contributor);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('integrations');
		expect(await within(panel()).findByText('#general')).toBeTruthy();
		expect(vi.mocked(listProjectIntegrations)).toHaveBeenCalledWith(undefined, research.id);
		expect(within(panel()).queryByRole('button')).toBeNull();
		expect(within(panel()).queryByRole('form', { name: 'Link a resource' })).toBeNull();
	});

	it('gives a Project Manager the unlink button and the link form', async () => {
		getMeMock.mockResolvedValue(projectManager);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('integrations');
		expect(await within(panel()).findByRole('button', { name: /Unlink/ })).toBeTruthy();
		expect(within(panel()).getByRole('button', { name: 'Link a resource...' })).toBeTruthy();
	});
});

// The MCP servers tab (IMM-2677): every member reads it; a Project Manager and above change it.
describe('project MCP servers tab', () => {
	const projectManager: Me = { ...robin, roles: [{ role: 'Project Manager', domain: research.id }] };
	const contributor: Me = { ...robin, roles: [{ role: 'Contributor', domain: research.id }] };
	const mcpPanel = () => document.body;
	const monarch = {
		id: '11111111-1111-4111-8111-111111111111',
		name: 'monarch',
		url: 'https://api.monarch.com/mcp',
		transport: 'http',
		auth_kind: 'oauth',
		oauth_callback: 'web',
		enabled: true,
		tier: 'project',
		status: 'needs_auth',
		status_detail: '',
		oauth_connected: false,
		client_secret_set: false,
		created_by: 'u',
		updated_by: 'u',
		created_at: '2026-11-23T00:00:00Z',
		updated_at: '2026-11-23T00:00:00Z'
	} as const;

	beforeEach(() => {
		vi.mocked(listMcpServers).mockResolvedValue([{ ...monarch }]);
	});

	it('is read-only for a Contributor', async () => {
		getMeMock.mockResolvedValue(contributor);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('mcp');
		expect(await within(mcpPanel()).findByText('monarch', { selector: 'code' })).toBeTruthy();
		// The Tools button only shows the project's choice of tools (IMM-2870); it changes nothing.
		const buttons = within(mcpPanel()).queryAllByRole('button').map((b) => b.textContent?.trim() ?? '');
		expect(buttons.filter((t) => !t.startsWith('Tools'))).toEqual([]);
		expect(within(mcpPanel()).queryByRole('form')).toBeNull();
	});

	it('gives a Project Manager the controls', async () => {
		getMeMock.mockResolvedValue(projectManager);
		listProjectsMock.mockResolvedValue([research]);
		await openPage('mcp');
		expect(await within(mcpPanel()).findByRole('button', { name: /^Connect/ })).toBeTruthy();
		expect(within(mcpPanel()).getByRole('button', { name: 'Add server...' })).toBeTruthy();
	});

	it('links the Secrets page only to a caller who can open it', async () => {
		listProjectsMock.mockResolvedValue([research]);
		for (const [me, link] of [
			[projectManager, false],
			[robin, true]
		] as const) {
			getMeMock.mockResolvedValue(me);
			await openPage('mcp');
			fireEvent.click(await within(mcpPanel()).findByRole('button', { name: 'Add server...' }));
			const form = await within(mcpPanel()).findByRole('form', { name: 'Add an MCP server' });
			fireEvent.click(within(form).getByLabelText('A secret in a request header'));
			await within(form).findByLabelText('Header name');
			expect(within(form).queryByRole('link', { name: 'Open the Secrets page' }) !== null).toBe(link);
			cleanup();
		}
	});

	it('links Huddle Mail to the organization Email tab only for a caller who may manage the organization', async () => {
		listProjectsMock.mockResolvedValue([research]);
		vi.mocked(getHuddleMail).mockResolvedValue({
			enabled: false,
			backend: 'none',
			organization_id: research.organization_id,
			organization_slug: 'default'
		});
		const orgAdmin: Me = { ...contributor, roles: [...contributor.roles, { role: 'Organization Admin', domain: `org:${research.organization_id}` }] };
		for (const [me, href] of [
			[projectManager, null],
			[orgAdmin, '/orgs/default/email']
		] as const) {
			getMeMock.mockResolvedValue(me);
			await openPage('mcp');
			await within(mcpPanel()).findByRole('switch');
			expect(within(mcpPanel()).queryByRole('link', { name: /Email settings/ })?.getAttribute('href') ?? null).toBe(href);
			cleanup();
		}
	});

	it('shows the callback result and goes to the MCP page without the flag', async () => {
		getMeMock.mockResolvedValue(projectManager);
		listProjectsMock.mockResolvedValue([research]);
		const me = await getMeMock();
		fakeRoute.reset('https://huddle.test/projects/research/mcp-servers?org=default&mcp_result=connected&mcp_server=monarch');
		render(Fixture, { project: research, me, page: 'mcp', reload });
		expect(await within(mcpPanel()).findByText(/Connected monarch\./)).toBeTruthy();
		await waitFor(() => expect(new URL(fakeRoute.href).searchParams.has('mcp_result')).toBe(false));
		expect(new URL(fakeRoute.href).pathname).toBe('/projects/research/mcp-servers');
		// The message outlives the flag.
		expect(within(mcpPanel()).getByText(/Connected monarch\./)).toBeTruthy();
	});
});

describe('Protected namespaces on the Network tab (IMM-2915)', () => {
	// Both reach the Network tab as an Organization Admin; only one is also the global Admin.
	const orgAdmin: Me = { ...robin, roles: [{ role: 'Organization Admin', domain: `org:${research.organization_id}` }] };
	const admin: Me = { ...orgAdmin, roles: [...orgAdmin.roles, { role: 'Admin', domain: 'global' }] };

	it('mounts the section for the global Admin only', async () => {
		listProjectsMock.mockResolvedValue([research]);
		for (const [me, shown] of [
			[orgAdmin, false],
			[admin, true]
		] as const) {
			vi.mocked(listEgressFloor).mockClear();
			getMeMock.mockResolvedValue(me);
			await openPage('network');
			await screen.findByText('Internet');
			expect(screen.queryByRole('heading', { name: 'Protected namespaces' }) !== null).toBe(shown);
			expect(vi.mocked(listEgressFloor).mock.calls.length > 0).toBe(shown);
			cleanup();
		}
	});
});


// IMM-3312: each page of the project's menu keeps only what was in its tab. The page's name is in the menu, so no heading repeats it.
describe('project pages without a repeated heading (IMM-3312)', () => {
	// Secrets and Network are own pages: a caller who may not edit the project is shown a refusal instead.
	const orgAdmin: Me = { ...robin, roles: [{ role: 'Organization Admin', domain: `org:${research.organization_id}` }] };
	const pages: [string, string, RegExp][] = [
		['secrets', 'Secrets', /Each secret is an environment variable/],
		['network', 'Network', /The services inside the cluster/],
		['mcp', 'MCP servers', /^Add server\.\.\.$/],
		['skills', 'Skills', /A skill is a folder/],
		['profiles', 'Profiles', /No profiles yet/],
		['integrations', 'Integrations', /The repositories, channels/]
	];

	beforeEach(() => {
		vi.mocked(skillsRegistry).mockReturnValue({ path: '/x', effective: vi.fn().mockResolvedValue([]) } as unknown as SkillsRegistry);
		vi.mocked(profilesRegistry).mockReturnValue({ path: '/x', effective: vi.fn().mockResolvedValue([]) } as unknown as ProfilesRegistry);
		vi.mocked(listProjectIntegrations).mockResolvedValue({ links: [], linkable: [], configurable: [] });
		vi.mocked(listIntegrationCandidates).mockResolvedValue([]);
		getMeMock.mockResolvedValue(orgAdmin);
		listProjectsMock.mockResolvedValue([research]);
	});

	it.each(pages)('shows the %s page as its content only: no tab strip, no heading named for the page', async (page, name, lede) => {
		await openPage(page);
		expect(await screen.findByText(lede)).toBeTruthy();
		expect(screen.queryByRole('tablist')).toBeNull();
		expect(screen.queryByRole('heading', { name })).toBeNull();
		expect(screen.getByRole('region', { name })).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Back to projects' })).toBeNull();
	});
});

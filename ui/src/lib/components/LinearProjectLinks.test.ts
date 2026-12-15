import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import OrgIntegrations from './OrgIntegrations.svelte';
import LinearProjectLinks from './LinearProjectLinks.svelte';
import { ApiError } from '$lib/api';
import {
	linkLinearProjects,
	listIntegrationKinds,
	listLinearProjects,
	listLinearTeams,
	listOrgIntegrations,
	unlinkIntegrationResource,
	type LinearOrgProject
} from '$lib/api/integrations';

vi.mock('$lib/api/integrations', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return {
		...actual,
		listIntegrationKinds: vi.fn(),
		listOrgIntegrations: vi.fn(),
		listLinearTeams: vi.fn(),
		listLinearProjects: vi.fn(),
		linkLinearProjects: vi.fn(),
		unlinkIntegrationResource: vi.fn()
	};
});

const teamsMock = vi.mocked(listLinearTeams);
const projectsMock = vi.mocked(listLinearProjects);
const linkMock = vi.mocked(linkLinearProjects);
const unlinkMock = vi.mocked(unlinkIntegrationResource);

const ORG = '00000000-0000-4000-8000-000000000002';
const problem = (status: number, detail: string) => new ApiError(status, 'x', { title: 'x', status, detail } as never);
const TEAMS = [
	{ id: 't-imm', key: 'IMM', name: 'Immutable' },
	{ id: 't-ops', key: 'OPS', name: 'Operations' }
];
const proj = (id: string, over: Partial<LinearOrgProject> = {}): LinearOrgProject => ({
	project_id: id,
	slug: id,
	name: `Project ${id}`,
	links: [],
	can_link: true,
	...over
});
const suggestion = { team_id: 't-imm', key: 'IMM', name: 'Immutable', sessions: 4 };
const sel = (name: string) => screen.getByRole('combobox', { name }) as HTMLSelectElement;

beforeEach(() => {
	vi.clearAllMocks();
	teamsMock.mockResolvedValue({ teams: TEAMS, truncated: false });
});
afterEach(cleanup);

describe('LinearProjectLinks (IMM-3383)', () => {
	it('lists projects, pre-selects the suggestion only for an unlinked project, shows links', async () => {
		projectsMock.mockResolvedValue([
			proj('a', { suggested_team: suggestion }),
			proj('b', { links: [{ link_id: 'l1', team_id: 't-ops', key: 'OPS', label: 'OPS Operations' }], suggested_team: suggestion })
		]);
		render(LinearProjectLinks, { orgID: ORG });
		await screen.findByText('Project a');
		expect(sel('Team for Project a').value).toBe('t-imm');
		expect(sel('Team for Project b').value).toBe('');
		expect(screen.getByTestId('link-chip').textContent).toBe('OPS Operations');
	});

	it('shows a project the caller cannot link read-only with a reason', async () => {
		projectsMock.mockResolvedValue([
			proj('c', { can_link: false, links: [{ link_id: 'l2', team_id: 't-ops', key: 'OPS', label: 'OPS Operations' }], suggested_team: suggestion })
		]);
		render(LinearProjectLinks, { orgID: ORG });
		await screen.findByText('Project c');
		expect(screen.queryByRole('combobox', { name: 'Team for Project c' })).toBeNull();
		expect(screen.getByTestId('read-only').textContent).toMatch(/cannot manage/);
		expect(screen.getByTestId('link-chip').textContent).toBe('OPS Operations');
		expect(screen.queryByRole('button', { name: /Remove OPS/ })).toBeNull();
	});

	it('Save sends one PUT with the changed projects and shows each result', async () => {
		projectsMock.mockResolvedValue([proj('a', { suggested_team: suggestion }), proj('b'), proj('d')]);
		linkMock.mockResolvedValue([
			{ project_id: 'a', status: 'linked', linked: ['t-imm'], already: [] },
			{ project_id: 'b', status: 'refused', linked: [], already: [], error: 'no permission', code: 403 }
		]);
		render(LinearProjectLinks, { orgID: ORG });
		await screen.findByText('Project a');
		await fireEvent.change(sel('Team for Project b'), { target: { value: 't-ops' } });
		await fireEvent.click(screen.getByRole('button', { name: /Save team links/ }));
		await waitFor(() => expect(linkMock).toHaveBeenCalledTimes(1));
		expect(linkMock).toHaveBeenCalledWith(undefined, ORG, { a: ['t-imm'], b: ['t-ops'] });
		const list = await screen.findByRole('list', { name: 'Save results' });
		expect(within(list).getByText(/Project a: Linked/)).toBeTruthy();
		expect(within(list).getByText(/Project b: Refused: no permission/)).toBeTruthy();
	});

	it('Save is disabled with nothing to save', async () => {
		projectsMock.mockResolvedValue([proj('b')]);
		render(LinearProjectLinks, { orgID: ORG });
		await screen.findByText('Project b');
		expect((screen.getByRole('button', { name: /Save team links/ }) as HTMLButtonElement).disabled).toBe(true);
	});

	it('Link all fills every linkable project without a link, then Save sends them', async () => {
		projectsMock.mockResolvedValue([
			proj('a'),
			proj('b', { links: [{ link_id: 'l1', team_id: 't-imm', key: 'IMM', label: 'IMM' }] }),
			proj('c', { can_link: false }),
			proj('d', { suggested_team: suggestion })
		]);
		linkMock.mockResolvedValue([]);
		render(LinearProjectLinks, { orgID: ORG });
		await screen.findByText('Project a');
		await fireEvent.change(sel('Team for all projects'), { target: { value: 't-ops' } });
		await fireEvent.click(screen.getByRole('button', { name: /Link all projects to OPS Operations/ }));
		expect(sel('Team for Project a').value).toBe('t-ops');
		expect(sel('Team for Project d').value).toBe('t-ops');
		expect(sel('Team for Project b').value).toBe('');
		await fireEvent.click(screen.getByRole('button', { name: /Save team links/ }));
		await waitFor(() => expect(linkMock).toHaveBeenCalledWith(undefined, ORG, { a: ['t-ops'], d: ['t-ops'] }));
	});

	it('unlink calls the project link route and drops the link', async () => {
		projectsMock.mockResolvedValue([proj('b', { links: [{ link_id: 'l1', team_id: 't-ops', key: 'OPS', label: 'OPS Operations' }] })]);
		unlinkMock.mockResolvedValue(undefined);
		render(LinearProjectLinks, { orgID: ORG });
		await fireEvent.click(await screen.findByRole('button', { name: /Remove OPS Operations from Project b/ }));
		await waitFor(() => expect(unlinkMock).toHaveBeenCalledWith(undefined, 'b', 'l1'));
		await waitFor(() => expect(screen.queryByTestId('link-chip')).toBeNull());
	});

	it('says so when there are no projects or no teams', async () => {
		projectsMock.mockResolvedValue([]);
		const { unmount } = render(LinearProjectLinks, { orgID: ORG });
		expect(await screen.findByTestId('no-projects')).toBeTruthy();
		unmount();
		projectsMock.mockResolvedValue([proj('a')]);
		teamsMock.mockResolvedValue({ teams: [], truncated: false });
		render(LinearProjectLinks, { orgID: ORG });
		expect(await screen.findByTestId('no-teams')).toBeTruthy();
	});

	it('shows loading, then the server error text with a Reconnect pointer', async () => {
		teamsMock.mockRejectedValue(problem(422, 'Linear needs to be connected again (needs_reconnect)'));
		projectsMock.mockResolvedValue([]);
		render(LinearProjectLinks, { orgID: ORG });
		expect(screen.getByRole('status').textContent).toMatch(/Loading/);
		expect((await screen.findByRole('alert')).textContent).toMatch(/needs_reconnect/);
		expect(screen.getByText(/use Reconnect above/)).toBeTruthy();
	});

	it('shows a failed save as an error and keeps the picks', async () => {
		projectsMock.mockResolvedValue([proj('a', { suggested_team: suggestion })]);
		linkMock.mockRejectedValue(problem(422, 'Linear is not connected'));
		render(LinearProjectLinks, { orgID: ORG });
		await screen.findByText('Project a');
		await fireEvent.click(screen.getByRole('button', { name: /Save team links/ }));
		expect((await screen.findByRole('alert')).textContent).toMatch(/not connected/);
		expect(sel('Team for Project a').value).toBe('t-imm');
	});
});

describe('on the organization card', () => {
	const linear = {
		kind: 'linear',
		name: 'Linear',
		description: '',
		auth_model: 'org_oauth',
		linkable: true,
		requires: [],
		global: { present: true, valid: true },
		levels: [{ level: 'org', schema: { type: 'object', properties: { workspace_name: { type: 'string', readOnly: true } } } }]
	};
	const row = (config: Record<string, unknown>) =>
		({ id: 'i1', kind: 'linear', enabled: true, config: { workspace_id: 'w1', workspace_name: 'Acme', ...config }, secrets_set: [] }) as never;

	it('shows Projects once connected and not for a connection that needs reconnecting', async () => {
		vi.mocked(listIntegrationKinds).mockResolvedValue([linear] as never);
		vi.mocked(listOrgIntegrations).mockResolvedValue([row({})]);
		projectsMock.mockResolvedValue([proj('a')]);
		const first = render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		expect(await screen.findByRole('group', { name: 'Linear team links' })).toBeTruthy();
		first.unmount();
		vi.mocked(listOrgIntegrations).mockResolvedValue([row({ needs_reconnect: true })]);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await screen.findByTestId('linear-needs-reconnect');
		expect(screen.queryByRole('group', { name: 'Linear team links' })).toBeNull();
	});
});

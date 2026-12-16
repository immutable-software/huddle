import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import OrgIntegrations from './OrgIntegrations.svelte';
import { ApiError } from '$lib/api';
import {
	listIntegrationKinds,
	listOrgIntegrations,
	listGitHubInstallations,
	removeGitHubInstallation,
	removeOrgIntegration,
	setOrgIntegration,
	setInstallIntegration,
	startGitHubInstall,
	startGitHubLink,
	listGitHubLinkCandidates,
	chooseGitHubLink,
	startLinearInstall,
	GITHUB_INSTALL_MESSAGES,
	type IntegrationKind,
	type OrgGitHubInstallation,
	type OrgIntegration
} from '$lib/api/integrations';

vi.mock('$lib/api/integrations', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listIntegrationKinds: vi.fn(), listOrgIntegrations: vi.fn(), listGitHubInstallations: vi.fn(), removeGitHubInstallation: vi.fn(), setOrgIntegration: vi.fn(), setInstallIntegration: vi.fn(), removeOrgIntegration: vi.fn(), startGitHubInstall: vi.fn(), startGitHubLink: vi.fn(), listGitHubLinkCandidates: vi.fn(), chooseGitHubLink: vi.fn(), startLinearInstall: vi.fn(), listLinearTeams: vi.fn().mockResolvedValue({ teams: [], truncated: false }), listLinearProjects: vi.fn().mockResolvedValue([]) };
});

const kindsMock = vi.mocked(listIntegrationKinds);
const listMock = vi.mocked(listOrgIntegrations);
const setMock = vi.mocked(setOrgIntegration);
const installSetMock = vi.mocked(setInstallIntegration);
const removeMock = vi.mocked(removeOrgIntegration);
const installMock = vi.mocked(startGitHubInstall);
const linearInstallMock = vi.mocked(startLinearInstall);
const installationsMock = vi.mocked(listGitHubInstallations);
const removeInstallationMock = vi.mocked(removeGitHubInstallation);
const linkStartMock = vi.mocked(startGitHubLink);
const linkCandidatesMock = vi.mocked(listGitHubLinkCandidates);
const linkChooseMock = vi.mocked(chooseGitHubLink);

const ORG = '00000000-0000-4000-8000-000000000002';
const TOKEN = 'xoxb-secret-value-0001';

const slack: IntegrationKind = {
	kind: 'slack',
	name: 'Slack',
	description: 'Post to channels.',
	auth_model: 'keys',
	linkable: true,
	requires: [],
	levels: [
		{
			level: 'org',
			schema: {
				type: 'object',
				required: ['workspace', 'bot_token'],
				properties: {
					workspace: { type: 'string', title: 'Workspace' },
					team_id: { type: 'string', title: 'Team', readOnly: true },
					bot_token: { type: 'string', title: 'Bot token', writeOnly: true },
					signing_secret: { type: 'string', title: 'Signing secret', writeOnly: true }
				}
			}
		}
	]
};

const row = (over: Partial<OrgIntegration> = {}): OrgIntegration => ({
	id: '11111111-1111-4111-8111-111111111111',
	kind: 'slack',
	enabled: true,
	config: { workspace: 'acme', team_id: 'T123' },
	secrets_set: ['bot_token'],
	updated_by: 'u-1',
	created_at: '2026-12-01T00:00:00Z',
	updated_at: '2026-12-01T00:00:00Z',
	...over
});

const problem = (status: number, detail: string) => new ApiError(status, 'x', { title: 'x', status, detail } as never);

beforeEach(() => {
	vi.clearAllMocks();
	kindsMock.mockResolvedValue([slack]);
	listMock.mockResolvedValue([]);
	installationsMock.mockResolvedValue([]);
});
afterEach(cleanup);

const mount = () => render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
const input = (label: string) => screen.getByLabelText(label) as HTMLInputElement;

describe('organization integrations (IMM-2999)', () => {
	it('says plainly that nothing is available while no integration is compiled in', async () => {
		kindsMock.mockResolvedValue([]);
		mount();
		expect((await screen.findByText(/No integrations are available on this server yet/)).textContent).toContain('nothing is installed in Acme');
		expect(screen.queryByRole('list', { name: 'Integrations' })?.children.length ?? 0).toBe(0);
		expect(kindsMock).toHaveBeenCalledWith(undefined, ORG);
	});

	it('lists a kind that is not installed with an Add button and installs it, sending each secret once', async () => {
		setMock.mockResolvedValue(row());
		mount();
		const list = await screen.findByRole('list', { name: 'Integrations' });
		expect(within(list).getByText('Not installed')).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: /^Add/ }));
		// A server-set field is shown read-only, never as an input.
		expect(screen.queryByLabelText('Team')).toBeNull();
		expect(screen.getByText(/Set by Huddle when the account is connected/)).toBeTruthy();
		await fireEvent.input(input('Workspace'), { target: { value: ' acme ' } });
		await fireEvent.input(input('Bot token'), { target: { value: TOKEN } });
		expect(input('Bot token').type).toBe('password');
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(setMock).toHaveBeenCalledTimes(1));
		expect(setMock).toHaveBeenCalledWith(undefined, ORG, 'slack', { enabled: true, config: { workspace: 'acme' }, secrets: { bot_token: TOKEN } });
		expect(await screen.findByText('Slack saved.')).toBeTruthy();
		expect(within(screen.getByRole('list', { name: 'Integrations' })).getByText('Installed')).toBeTruthy();
	});

	it('never shows a saved secret: the form after a save and an edit have empty secret inputs and a "set" indicator', async () => {
		listMock.mockResolvedValue([row()]);
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		// The summary says the secret is set, and carries no value.
		const summary = screen.getByRole('list', { name: 'Slack settings' });
		expect(within(summary).getByText('Set')).toBeTruthy();
		expect(within(summary).getByText('Not set')).toBeTruthy();
		expect(document.body.textContent).not.toContain(TOKEN);
		await fireEvent.click(screen.getByRole('button', { name: /^Edit/ }));
		const token = input('Bot token');
		expect(token.value).toBe('');
		expect(token.placeholder).toBe('Stored. Leave empty to keep it.');
		expect(token.required).toBe(false);
		// Typing then saving, the answer says set and the input is gone, with the typed value nowhere in the page.
		setMock.mockResolvedValue(row());
		await fireEvent.input(token, { target: { value: TOKEN } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await screen.findByText('Slack saved.');
		expect(document.body.textContent).not.toContain(TOKEN);
		expect(document.querySelectorAll('input[type="password"]').length).toBe(0);
		await fireEvent.click(screen.getByRole('button', { name: /^Edit/ }));
		expect(input('Bot token').value).toBe('');
		expect(input('Signing secret').required).toBe(false);
	});

	it('keeps a stored secret when its input is left empty: no secrets in the request', async () => {
		listMock.mockResolvedValue([row()]);
		setMock.mockResolvedValue(row({ config: { workspace: 'acme2', team_id: 'T123' } }));
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		await fireEvent.click(screen.getByRole('button', { name: /^Edit/ }));
		expect(input('Workspace').value).toBe('acme');
		await fireEvent.input(input('Workspace'), { target: { value: 'acme2' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(setMock).toHaveBeenCalled());
		const sent = setMock.mock.calls[0][3];
		expect(sent).toEqual({ enabled: true, config: { workspace: 'acme2' } });
		expect('secrets' in sent).toBe(false);
	});

	it('requires a secret that has none stored', async () => {
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		await fireEvent.click(screen.getByRole('button', { name: /^Add/ }));
		expect(input('Bot token').required).toBe(true);
		expect(input('Signing secret').required).toBe(false);
	});

	it('turns an integration off without sending any secret, so every stored one is kept', async () => {
		listMock.mockResolvedValue([row()]);
		setMock.mockResolvedValue(row({ enabled: false }));
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		await fireEvent.click(screen.getByRole('checkbox', { name: /Enabled/ }));
		await waitFor(() => expect(setMock).toHaveBeenCalled());
		expect(setMock).toHaveBeenCalledWith(undefined, ORG, 'slack', { enabled: false, config: { workspace: 'acme' } });
		expect(await screen.findByText('Installed, turned off')).toBeTruthy();
	});

	it('removes only after an in-page confirmation', async () => {
		listMock.mockResolvedValue([row()]);
		removeMock.mockResolvedValue(undefined);
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		await fireEvent.click(screen.getByRole('button', { name: /^Remove/ }));
		const dialog = await screen.findByRole('alertdialog', { name: 'Remove Slack?' });
		expect(removeMock).not.toHaveBeenCalled();
		// Cancel does nothing.
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		expect(removeMock).not.toHaveBeenCalled();
		await fireEvent.click(screen.getByRole('button', { name: /^Remove/ }));
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }));
		await waitFor(() => expect(removeMock).toHaveBeenCalledWith(undefined, ORG, 'slack'));
		expect(await screen.findByText('Slack removed.')).toBeTruthy();
		expect(within(screen.getByRole('list', { name: 'Integrations' })).getByText('Not installed')).toBeTruthy();
	});

	it('shows the server’s reason for a refusal as text', async () => {
		setMock.mockRejectedValue(problem(422, 'config.workspace is required'));
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		await fireEvent.click(screen.getByRole('button', { name: /^Add/ }));
		await fireEvent.input(input('Workspace'), { target: { value: 'x' } });
		await fireEvent.input(input('Bot token'), { target: { value: TOKEN } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		expect((await screen.findByRole('alert')).textContent).toBe('config.workspace is required');
		expect(document.body.textContent).not.toContain(TOKEN);
	});

	it('offers only Remove for an installed kind this server no longer includes', async () => {
		kindsMock.mockResolvedValue([]);
		listMock.mockResolvedValue([row({ kind: 'github' })]);
		mount();
		expect(await screen.findByText('Not available on this server')).toBeTruthy();
		expect(screen.queryByRole('button', { name: /^Edit/ })).toBeNull();
		expect(screen.getByRole('button', { name: /^Remove/ })).toBeTruthy();
	});

	it('says what failed when the lists cannot be loaded', async () => {
		kindsMock.mockRejectedValue(problem(403, ''));
		mount();
		expect((await screen.findByRole('alert')).textContent).toContain('do not have permission');
	});

	it('draws typed inputs from the org-level schema, sends numbers, booleans and JSON typed, and shows what the kind requires (IMM-3025)', async () => {
		const typed: IntegrationKind = {
			kind: 'email',
			name: 'Mail',
			description: '',
			auth_model: 'keys',
			linkable: false,
			requires: ['slack'],
			levels: [
				{ level: 'project', schema: { type: 'object', properties: { never: { type: 'string' } } } },
				{
					level: 'org',
					schema: {
						type: 'object',
						properties: {
							port: { type: 'integer', minimum: 1, maximum: 65535 },
							mode: { type: 'string', enum: ['plain', 'tls'] },
							verbose: { type: 'boolean' },
							routes: { type: 'array', items: { type: 'object' } }
						}
					}
				}
			]
		};
		kindsMock.mockResolvedValue([slack, typed]);
		setMock.mockResolvedValue(row({ kind: 'email', config: {}, secrets_set: [] }));
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		expect(screen.getByText(/Needs Slack installed and turned on first/)).toBeTruthy();
		await fireEvent.click(screen.getAllByRole('button', { name: /^Add/ })[1]);
		// Only the org-level schema is drawn, not the project one.
		expect(screen.queryByLabelText('never')).toBeNull();
		await fireEvent.input(input('port'), { target: { value: '587' } });
		expect(input('port').type).toBe('number');
		await fireEvent.change(screen.getByLabelText('mode'), { target: { value: 'tls' } });
		await fireEvent.click(input('verbose'));
		await fireEvent.input(screen.getByLabelText('routes (JSON)'), { target: { value: '[{"to":"a"}]' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(setMock).toHaveBeenCalledTimes(1));
		expect(setMock).toHaveBeenCalledWith(undefined, ORG, 'email', { enabled: true, config: { port: 587, mode: 'tls', verbose: true, routes: [{ to: 'a' }] } });
	});

	it('shows JSON that does not parse as a field problem and sends nothing', async () => {
		kindsMock.mockResolvedValue([
			{ ...slack, levels: [{ level: 'org', schema: { type: 'object', properties: { routes: { type: 'array', items: { type: 'object' } } } } }] }
		]);
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		await fireEvent.click(screen.getByRole('button', { name: /^Add/ }));
		await fireEvent.input(screen.getByLabelText('routes (JSON)'), { target: { value: '[{' } });
		await fireEvent.submit(screen.getByRole('form', { name: 'Add Slack' }));
		expect((await screen.findByText(/routes is not valid JSON/)).textContent).toContain('JSON');
		expect(setMock).not.toHaveBeenCalled();
	});

	it('shows the server’s refusal of a requirement as it comes', async () => {
		setMock.mockRejectedValue(problem(422, '"slack" requires "github", which is not installed and enabled in this organization'));
		mount();
		await screen.findByRole('list', { name: 'Integrations' });
		await fireEvent.click(screen.getByRole('button', { name: /^Add/ }));
		await fireEvent.input(input('Workspace'), { target: { value: 'a' } });
		await fireEvent.input(input('Bot token'), { target: { value: TOKEN } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		expect((await screen.findByRole('alert')).textContent).toContain('requires "github"');
	});
});

describe('app-install kinds (IMM-2980)', () => {
	const github: IntegrationKind = {
		kind: 'github',
		name: 'GitHub',
		description: 'Repos.',
		auth_model: 'app_install',
		linkable: false,
		requires: [],
		global: { present: false, valid: false },
		levels: [
			{ level: 'global', schema: { type: 'object', properties: { private_key: { type: 'string', writeOnly: true } } } },
			{
				level: 'org',
				schema: {
					type: 'object',
					properties: {
						installation_id: { type: 'integer', title: 'Installation ID', readOnly: true },
						account_login: { type: 'string', title: 'GitHub account', readOnly: true }
					}
				}
			}
		]
	};

	it('says a kind with no valid global config needs operator configuration and hides the install hint', async () => {
		kindsMock.mockResolvedValue([github]);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		expect(await screen.findByTestId('needs-operator')).toBeTruthy();
		expect(screen.queryByTestId('not-installed-yet')).toBeNull();
		expect(screen.queryByRole('button', { name: /Install on GitHub/ })).toBeNull();
	});

	it('shows "Not installed yet" with an enabled install button that sends the browser to the URL the server issued', async () => {
		kindsMock.mockResolvedValue([{ ...github, global: { present: true, valid: true } }]);
		installMock.mockResolvedValue('https://github.com/apps/huddle/installations/new?state=abc');
		const assign = vi.fn();
		const real = window.location;
		Object.defineProperty(window, 'location', { configurable: true, value: { ...real, href: real.href, assign } });
		try {
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
			expect(await screen.findByTestId('not-installed-yet')).toBeTruthy();
			const button = screen.getByRole('button', { name: /Install on GitHub/ }) as HTMLButtonElement;
			expect(button.disabled).toBe(false);
			await fireEvent.click(button);
			await waitFor(() => expect(assign).toHaveBeenCalledWith('https://github.com/apps/huddle/installations/new?state=abc'));
			expect(installMock).toHaveBeenCalledWith(undefined, ORG);
		} finally {
			Object.defineProperty(window, 'location', { configurable: true, value: real });
		}
	});

	it('shows the server text when starting the install is refused', async () => {
		kindsMock.mockResolvedValue([{ ...github, global: { present: true, valid: true } }]);
		installMock.mockRejectedValue(problem(409, 'the GitHub App is not configured on this server'));
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await fireEvent.click(await screen.findByRole('button', { name: /Install on GitHub/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('not configured');
	});

	it('says what happened when GitHub sends the browser back with ?github=<code>', async () => {
		kindsMock.mockResolvedValue([{ ...github, global: { present: true, valid: true } }]);
		window.history.replaceState({}, '', '/orgs/acme/integrations?github=installation_suspended');
		try {
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
			expect((await screen.findByRole('alert')).textContent).toContain('suspended on GitHub');
			expect(window.location.search).toBe('');
		} finally {
			window.history.replaceState({}, '', '/');
		}
	});

	const inst = (over: Partial<OrgGitHubInstallation> = {}): OrgGitHubInstallation => ({
		id: '22222222-2222-4222-8222-222222222222',
		installation_id: 7,
		account_login: 'acme-inc',
		account_type: 'Organization',
		suspended: false,
		created_by: 'u-1',
		created_at: '2026-12-01T00:00:00Z',
		...over
	});
	const ready = { ...github, global: { present: true, valid: true } };

	it('lists each installation with its account, type and suspension, an uninstall link per account, and Install always on offer (IMM-3418)', async () => {
		kindsMock.mockResolvedValue([ready]);
		listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
		installationsMock.mockResolvedValue([
			inst(),
			inst({ id: '33333333-3333-4333-8333-333333333333', installation_id: 9, account_login: 'me', account_type: 'User', suspended: true })
		]);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		const list = await screen.findByRole('list', { name: 'GitHub installations' });
		const items = within(list).getAllByRole('listitem');
		expect(items).toHaveLength(2);
		expect(items[0].textContent).toContain('acme-inc');
		expect(items[0].textContent).toContain('Organization');
		expect(items[0].textContent).not.toContain('Suspended');
		expect(items[1].textContent).toContain('Personal account');
		expect(items[1].textContent).toContain('Suspended on GitHub');
		const links = within(list).getAllByRole('link', { name: 'Uninstall on GitHub' }) as HTMLAnchorElement[];
		expect(links.map((l) => l.href)).toEqual([
			'https://github.com/organizations/acme-inc/settings/installations/7',
			'https://github.com/settings/installations/9'
		]);
		expect(screen.getByRole('button', { name: /Install on GitHub/ })).toBeTruthy();
		expect(screen.getByText('Installed')).toBeTruthy();
		expect(installationsMock).toHaveBeenCalledWith(undefined, ORG);
	});

	it('shows "Not connected" and Install when the organization holds no installation, whatever the row config says (IMM-3418)', async () => {
		kindsMock.mockResolvedValue([ready]);
		listMock.mockResolvedValue([row({ kind: 'github', enabled: true, config: { installation_id: 7, account_login: 'acme-inc' }, secrets_set: [] })]);
		installationsMock.mockResolvedValue([]);
		const first = render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		expect(await screen.findByText('Not connected')).toBeTruthy();
		expect(screen.queryByText('Installed')).toBeNull();
		expect(screen.getByTestId('not-installed-yet')).toBeTruthy();
		expect(screen.getByRole('button', { name: /Install on GitHub/ })).toBeTruthy();
		expect(screen.queryByRole('list', { name: 'GitHub installations' })).toBeNull();
		first.unmount();
		listMock.mockResolvedValue([row({ kind: 'github', enabled: true, config: {}, secrets_set: [] })]);
		installationsMock.mockResolvedValue([inst()]);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		expect(await screen.findByText('Installed')).toBeTruthy();
		expect(screen.queryByText('Not connected')).toBeNull();
		expect(screen.queryByTestId('not-installed-yet')).toBeNull();
	});

	it('removes an installation after confirming, and drops it from the list (IMM-3418)', async () => {
		kindsMock.mockResolvedValue([ready]);
		listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
		installationsMock.mockResolvedValue([inst()]);
		removeInstallationMock.mockResolvedValue(undefined);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await fireEvent.click(await screen.findByRole('button', { name: 'Remove the installation on acme-inc' }));
		const dialog = await screen.findByRole('alertdialog');
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Remove' }));
		await waitFor(() => expect(removeInstallationMock).toHaveBeenCalledWith(undefined, ORG, '22222222-2222-4222-8222-222222222222'));
		expect(await screen.findByText(/The GitHub installation on acme-inc was removed/)).toBeTruthy();
		expect(screen.queryByRole('list', { name: 'GitHub installations' })).toBeNull();
		expect(screen.getByText('Not connected')).toBeTruthy();
		expect(screen.getByRole('button', { name: /Install on GitHub/ })).toBeTruthy();
	});

	it('shows the 409 when project links still use the installation, and keeps it listed (IMM-3418)', async () => {
		kindsMock.mockResolvedValue([ready]);
		listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
		installationsMock.mockResolvedValue([inst()]);
		removeInstallationMock.mockRejectedValue(problem(409, '2 project links still use the GitHub installation on acme-inc; unlink those repositories first'));
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await fireEvent.click(await screen.findByRole('button', { name: 'Remove the installation on acme-inc' }));
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }));
		expect((await screen.findByRole('alert')).textContent).toContain('2 project links still use the GitHub installation on acme-inc');
		expect(within(screen.getByRole('list', { name: 'GitHub installations' })).getByText('acme-inc')).toBeTruthy();
	});

	it('drops a row whose Remove is 404 (already gone, e.g. uninstalled on GitHub) instead of keeping it (IMM-3418)', async () => {
		kindsMock.mockResolvedValue([ready]);
		listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
		installationsMock.mockResolvedValue([inst()]);
		removeInstallationMock.mockRejectedValue(problem(404, 'this organization holds no such GitHub installation'));
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await fireEvent.click(await screen.findByRole('button', { name: 'Remove the installation on acme-inc' }));
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }));
		expect(await screen.findByText(/no longer bound to Acme/)).toBeTruthy();
		expect(screen.queryByRole('list', { name: 'GitHub installations' })).toBeNull();
		expect(screen.queryByRole('alert')).toBeNull();
	});

	it('shows the list error, not "Not connected" or the install hint, when the installation list fails (IMM-3418)', async () => {
		kindsMock.mockResolvedValue([ready]);
		listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
		installationsMock.mockRejectedValue(problem(500, 'the organization integration store failed; try again'));
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		expect((await screen.findByTestId('github-installations-error')).textContent).toContain('store failed');
		expect(screen.getByText('Status unknown')).toBeTruthy();
		expect(screen.queryByText('Not connected')).toBeNull();
		expect(screen.queryByTestId('not-installed-yet')).toBeNull();
	});

	it('clears the installation list when the whole GitHub integration is removed (IMM-3418)', async () => {
		kindsMock.mockResolvedValue([ready]);
		listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
		installationsMock.mockResolvedValue([inst()]);
		removeMock.mockResolvedValue(undefined);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await screen.findByRole('list', { name: 'GitHub installations' });
		await fireEvent.click(screen.getByRole('button', { name: 'Remove GitHub' }));
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }));
		await waitFor(() => expect(removeMock).toHaveBeenCalledWith(undefined, ORG, 'github'));
		expect(await screen.findByText('GitHub removed.')).toBeTruthy();
		expect(screen.queryByRole('list', { name: 'GitHub installations' })).toBeNull();
		expect(screen.queryByRole('button', { name: /Remove the installation/ })).toBeNull();
	});

	it('warns that uninstalling on GitHub affects every Huddle organization using the installation (IMM-3413)', async () => {
		kindsMock.mockResolvedValue([ready]);
		listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
		installationsMock.mockResolvedValue([inst()]);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		expect((await screen.findByTestId('github-uninstall-warning')).textContent?.replace(/\s+/g, ' ')).toContain('for every Huddle organization that uses it');
	});

	describe('linking an existing installation (IMM-3422)', () => {
		const withLocation = async (fn: (assign: ReturnType<typeof vi.fn>) => Promise<void>) => {
			const assign = vi.fn();
			const real = window.location;
			Object.defineProperty(window, 'location', { configurable: true, value: { ...real, href: real.href, assign } });
			try {
				await fn(assign);
			} finally {
				Object.defineProperty(window, 'location', { configurable: true, value: real });
			}
		};
		const withQuery = async (q: string, fn: () => Promise<void>) => {
			window.history.replaceState({}, '', `/orgs/acme/integrations?github=${q}`);
			try {
				await fn();
				expect(window.location.search).toBe('');
			} finally {
				window.history.replaceState({}, '', '/');
			}
		};

		it('offers Link beside Install while unbound, and Link sends the browser to the URL the server issued', async () => {
			kindsMock.mockResolvedValue([ready]);
			linkStartMock.mockResolvedValue('https://github.com/login/oauth/authorize?client_id=Iv1&state=abc');
			await withLocation(async (assign) => {
				render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
				expect(await screen.findByTestId('not-installed-yet')).toBeTruthy();
				expect(screen.getByRole('button', { name: /Install on GitHub/ })).toBeTruthy();
				await fireEvent.click(screen.getByRole('button', { name: /Link an existing installation/ }));
				await waitFor(() => expect(assign).toHaveBeenCalledWith('https://github.com/login/oauth/authorize?client_id=Iv1&state=abc'));
				expect(linkStartMock).toHaveBeenCalledWith(undefined, ORG);
				expect(installMock).not.toHaveBeenCalled();
			});
		});

		it('offers Link beside Install while bound too, so another installation can be added', async () => {
			kindsMock.mockResolvedValue([ready]);
			listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
			installationsMock.mockResolvedValue([inst()]);
			linkStartMock.mockResolvedValue('https://github.com/login/oauth/authorize?state=x');
			await withLocation(async (assign) => {
				render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
				await screen.findByRole('list', { name: 'GitHub installations' });
				expect(screen.getByRole('button', { name: /Install on GitHub/ })).toBeTruthy();
				await fireEvent.click(screen.getByRole('button', { name: /Link an existing installation/ }));
				await waitFor(() => expect(assign).toHaveBeenCalledWith('https://github.com/login/oauth/authorize?state=x'));
				expect(screen.getByTestId('github-uninstall-warning')).toBeTruthy();
			});
		});

		it('shows the server text when starting a link is refused', async () => {
			kindsMock.mockResolvedValue([ready]);
			linkStartMock.mockRejectedValue(problem(409, 'the GitHub App has no OAuth client configured'));
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
			await fireEvent.click(await screen.findByRole('button', { name: /Link an existing installation/ }));
			expect((await screen.findByRole('alert')).textContent).toContain('no OAuth client');
		});

		it.each([
			['linked', 'status', 'The existing GitHub installation is linked.'],
			['no_installations', 'alert', 'cannot use any installation of the Huddle App'],
			['link_declined', 'alert', 'GitHub was not authorized, so nothing was linked']
		])('says what ?github=%s means', async (code, role, text) => {
			kindsMock.mockResolvedValue([ready]);
			expect(GITHUB_INSTALL_MESSAGES[code]).toBeTruthy();
			await withQuery(code, async () => {
				render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
				await waitFor(() => expect(screen.getAllByRole(role).map((e) => e.textContent).join(' ')).toContain(text));
			});
			expect(linkCandidatesMock).not.toHaveBeenCalled();
		});

		it('on ?github=choose lists the candidates with account and type, posts the chosen id and refreshes the installation list', async () => {
			kindsMock.mockResolvedValue([ready]);
			listMock.mockResolvedValue([row({ kind: 'github', config: {}, secrets_set: [] })]);
			installationsMock.mockResolvedValue([inst()]);
			linkCandidatesMock.mockResolvedValue([
				{ installation_id: 7, account_login: 'acme-inc', account_type: 'Organization' },
				{ installation_id: 11, account_login: 'andrew', account_type: 'User' }
			]);
			linkChooseMock.mockResolvedValue({ installation_id: 11, account_login: 'andrew', account_type: 'User' });
			await withQuery('choose', async () => {
				render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
				const form = await screen.findByRole('form', { name: 'Choose a GitHub installation' });
				expect(screen.getByText(/Choose the one to link/)).toBeTruthy();
				expect(linkCandidatesMock).toHaveBeenCalledWith(undefined, ORG);
				const radios = within(form).getAllByRole('radio') as HTMLInputElement[];
				expect(radios).toHaveLength(2);
				expect(radios[0].closest('label')!.textContent).toContain('acme-inc');
				expect(radios[0].closest('label')!.textContent).toContain('Organization, already linked to Acme');
				expect(radios[0].disabled).toBe(true);
				expect(radios[1].disabled).toBe(false);
				await waitFor(() => expect(document.activeElement?.tagName).toBe('LEGEND'));
				expect(document.activeElement?.textContent).toContain('Choose the GitHub installation to link to Acme');
				expect(radios[1].closest('label')!.textContent).toContain('Personal account');
				const submit = within(form).getByRole('button', { name: /Link/ }) as HTMLButtonElement;
				expect(submit.disabled).toBe(true);
				installationsMock.mockResolvedValue([inst(), inst({ id: '44444444-4444-4444-8444-444444444444', installation_id: 11, account_login: 'andrew', account_type: 'User' })]);
				await fireEvent.click(radios[1]);
				await fireEvent.click(submit);
				await waitFor(() => expect(linkChooseMock).toHaveBeenCalledWith(undefined, ORG, 11));
				expect(await screen.findByText('The GitHub installation on andrew is linked to Acme.')).toBeTruthy();
				expect(screen.queryByRole('form', { name: 'Choose a GitHub installation' })).toBeNull();
				expect(installationsMock).toHaveBeenCalledTimes(2);
				expect(within(screen.getByRole('list', { name: 'GitHub installations' })).getByText('andrew')).toBeTruthy();
			});
		});

		it.each([409, 502])('on ?github=choose shows the refusal and keeps the list when the choice is refused with %i', async (status) => {
			kindsMock.mockResolvedValue([ready]);
			linkCandidatesMock.mockResolvedValue([
				{ installation_id: 7, account_login: 'acme-inc', account_type: 'Organization' },
				{ installation_id: 11, account_login: 'andrew', account_type: 'User' }
			]);
			linkChooseMock.mockRejectedValue(problem(status, 'that installation is suspended on GitHub'));
			await withQuery('choose', async () => {
				render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
				const form = await screen.findByRole('form', { name: 'Choose a GitHub installation' });
				await fireEvent.click(within(form).getAllByRole('radio')[0]);
				await fireEvent.click(within(form).getByRole('button', { name: /Link/ }));
				expect((await screen.findByRole('alert')).textContent).toContain('suspended on GitHub');
				expect(linkChooseMock).toHaveBeenCalledWith(undefined, ORG, 7);
				expect(screen.getByRole('form', { name: 'Choose a GitHub installation' })).toBeTruthy();
			});
		});

		it.each([
			['the server detail', 'the list expired or was already used; start the link again', 'the list expired or was already used; start the link again'],
			['the expired text when the server gives none', '', 'has expired or was already used']
		])('on a 403 for the choice drops the list and shows %s, not a permission message', async (_what, detail, text) => {
			kindsMock.mockResolvedValue([ready]);
			linkCandidatesMock.mockResolvedValue([
				{ installation_id: 7, account_login: 'acme-inc', account_type: 'Organization' },
				{ installation_id: 11, account_login: 'andrew', account_type: 'User' }
			]);
			linkChooseMock.mockRejectedValue(detail ? problem(403, detail) : new ApiError(403, 'x', undefined));
			await withQuery('choose', async () => {
				render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
				const form = await screen.findByRole('form', { name: 'Choose a GitHub installation' });
				await fireEvent.click(within(form).getAllByRole('radio')[1]);
				await fireEvent.click(within(form).getByRole('button', { name: /Link/ }));
				const alert = await screen.findByRole('alert');
				expect(alert.textContent).toContain(text);
				expect(alert.textContent).not.toContain('permission');
				expect(screen.queryByRole('form', { name: 'Choose a GitHub installation' })).toBeNull();
			});
		});

		it('on ?github=choose says the list expired when no candidates are stored', async () => {
			kindsMock.mockResolvedValue([ready]);
			linkCandidatesMock.mockResolvedValue([]);
			await withQuery('choose', async () => {
				render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
				expect((await screen.findByRole('alert')).textContent).toContain('has expired or was already used');
				expect(screen.queryByRole('form', { name: 'Choose a GitHub installation' })).toBeNull();
			});
		});
	});

	it('shows email as set up on its own tab: its status, and no Add, Edit, Enable or Remove (IMM-3005)', async () => {
		const email: IntegrationKind = { kind: 'email', name: 'Email', description: 'Mail.', auth_model: 'keys', linkable: false, requires: [], levels: [], managed_elsewhere: true };
		kindsMock.mockResolvedValue([email]);
		listMock.mockResolvedValue([row({ kind: 'email', config: { kind: 'ses' }, secrets_set: ['secret_access_key'] })]);
		mount();
		expect(await screen.findByText('Installed')).toBeTruthy();
		expect(screen.getByTestId('managed-elsewhere').textContent).toContain('Email tab');
		for (const name of [/^Add/, /^Edit/, /^Remove/, /^Enabled/]) {
			expect(screen.queryByRole('button', { name })).toBeNull();
		}
		expect(screen.queryByRole('checkbox')).toBeNull();
	});
});

describe('Linear (IMM-3376)', () => {
	const linear: IntegrationKind = {
		kind: 'linear',
		name: 'Linear',
		description: 'Issue stages.',
		auth_model: 'org_oauth', // as the server reports it (integrations/linear: AuthOrgOAuth)
		linkable: true,
		requires: [],
		global: { present: true, valid: true },
		levels: [
			{
				level: 'org',
				schema: {
					type: 'object',
					properties: {
						workspace_id: { type: 'string', readOnly: true },
						workspace_name: { type: 'string', title: 'Linear workspace', readOnly: true },
						needs_reconnect: { type: 'boolean', readOnly: true },
						stage_overrides: { type: 'object', additionalProperties: { type: 'string' } }
					}
				}
			}
		]
	};
	const connected = (config: Record<string, unknown> = {}) =>
		row({ kind: 'linear', config: { workspace_id: 'w1', workspace_name: 'Acme Linear', ...config }, secrets_set: [] });

	beforeEach(() => {
		kindsMock.mockResolvedValue([linear]);
		window.history.replaceState({}, '', '/orgs/acme/integrations');
	});

	it('Connect calls install and navigates to the returned URL', async () => {
		linearInstallMock.mockResolvedValue('https://linear.app/oauth/authorize?state=x');
		const assign = vi.fn();
		const real = window.location;
		Object.defineProperty(window, 'location', { configurable: true, value: { ...real, href: real.href, assign } });
		try {
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
			await fireEvent.click(await screen.findByRole('button', { name: /Connect Linear/ }));
			await waitFor(() => expect(assign).toHaveBeenCalledWith('https://linear.app/oauth/authorize?state=x'));
			expect(linearInstallMock).toHaveBeenCalledWith(undefined, ORG);
		} finally {
			Object.defineProperty(window, 'location', { configurable: true, value: real });
		}
	});

	it('shows an install error', async () => {
		linearInstallMock.mockRejectedValue(problem(409, 'the Linear app is not configured'));
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await fireEvent.click(await screen.findByRole('button', { name: /Connect Linear/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('not configured');
	});

	describe('Linear app setup (IMM-3384)', () => {
		const unconfigured = { ...linear, global: { present: false, valid: false } };
		const configured = { ...linear, global: { present: true, valid: true } };
		const fill = async () => {
			await fireEvent.input(await screen.findByLabelText('Client ID'), { target: { value: ' lin_abc ' } });
			await fireEvent.input(screen.getByLabelText('Client secret'), { target: { value: 'shh-secret' } });
		};

		it('shows a non-admin one line and no form or Connect', async () => {
			kindsMock.mockResolvedValue([unconfigured]);
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
			expect((await screen.findByTestId('linear-ask-admin')).textContent).toBe(
				'Ask your Huddle administrator to set up the Linear app (Settings, Integrations, Linear).'
			);
			expect(screen.queryByLabelText('Client ID')).toBeNull();
			expect(screen.queryByRole('button', { name: /Connect Linear/ })).toBeNull();
		});

		it('shows the admin the form with both URLs and the Linear link', async () => {
			kindsMock.mockResolvedValue([unconfigured]);
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme', isAdmin: true });
			expect((await screen.findByTestId('linear-callback-url')).textContent).toBe(`${window.location.origin}/api/v1/integrations/linear/callback`);
			expect(screen.getByTestId('linear-webhook-url').textContent).toBe(`${window.location.origin}/api/v1/integrations/linear/events`);
			expect(screen.getByRole('button', { name: 'Copy callback URL' })).toBeTruthy();
			expect(screen.getByRole('button', { name: 'Copy webhook URL' })).toBeTruthy();
			expect(screen.getByRole('link', { name: /Create the app in Linear/ }).getAttribute('href')).toBe('https://linear.app/settings/api/applications/new');
			expect(screen.queryByTestId('linear-ask-admin')).toBeNull();
		});

		it('saves client id and secrets, then shows Connect', async () => {
			kindsMock.mockResolvedValueOnce([unconfigured]).mockResolvedValue([configured]);
			installSetMock.mockResolvedValue({} as never);
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme', isAdmin: true });
			await fill();
			await fireEvent.input(screen.getByLabelText('Webhook secret (optional)'), { target: { value: 'w'.repeat(20) } });
			await fireEvent.click(screen.getByRole('button', { name: /Save Linear app/ }));
			await waitFor(() =>
				expect(installSetMock).toHaveBeenCalledWith(undefined, 'linear', {
					config: { client_id: 'lin_abc' },
					secrets: { client_secret: 'shh-secret', webhook_secret: 'w'.repeat(20) }
				})
			);
			expect(await screen.findByRole('button', { name: /Connect Linear/ })).toBeTruthy();
			expect(screen.queryByLabelText('Client ID')).toBeNull();
		});

		it('leaves the webhook secret out when empty', async () => {
			kindsMock.mockResolvedValue([unconfigured]);
			installSetMock.mockResolvedValue({} as never);
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme', isAdmin: true });
			await fill();
			await fireEvent.click(screen.getByRole('button', { name: /Save Linear app/ }));
			await waitFor(() =>
				expect(installSetMock).toHaveBeenCalledWith(undefined, 'linear', { config: { client_id: 'lin_abc' }, secrets: { client_secret: 'shh-secret' } })
			);
		});

		it('shows the server error and keeps the form', async () => {
			kindsMock.mockResolvedValue([unconfigured]);
			installSetMock.mockRejectedValue(problem(422, 'webhook_secret: minLength'));
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme', isAdmin: true });
			await fill();
			await fireEvent.click(screen.getByRole('button', { name: /Save Linear app/ }));
			expect((await screen.findByRole('alert')).textContent).toContain('webhook_secret');
			expect(screen.getByLabelText('Client ID')).toBeTruthy();
		});
	});

	it.each([
		['installed', /Linear is connected/, 'status'],
		['denied', /declined/, 'alert'],
		['linear_refused', /refused/, 'alert'],
		['linear_unavailable', /could not be reached/, 'alert'],
		['workspace_invalid', /usable workspace/, 'alert'],
		['workspace_claimed', /another organization/, 'alert']
	])('says what happened for ?linear=%s', async (code, text, role) => {
		window.history.replaceState({}, '', `/orgs/acme/integrations?linear=${code}`);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		expect((await screen.findByRole(role)).textContent).toMatch(text);
		expect(window.location.search).toBe('');
	});

	it('shows the connected workspace and no Reconnect while healthy', async () => {
		listMock.mockResolvedValue([connected()]);
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		expect((await screen.findByTestId('linear-connected')).textContent).toContain('Acme Linear');
		expect(screen.queryByRole('button', { name: /Reconnect/ })).toBeNull();
	});

	it('offers Reconnect when needs_reconnect, which starts the install again', async () => {
		listMock.mockResolvedValue([connected({ needs_reconnect: true })]);
		linearInstallMock.mockResolvedValue('https://linear.app/oauth/authorize?state=y');
		const assign = vi.fn();
		const real = window.location;
		Object.defineProperty(window, 'location', { configurable: true, value: { ...real, href: real.href, assign } });
		try {
			render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
			await fireEvent.click(await screen.findByRole('button', { name: /Reconnect Linear/ }));
			await waitFor(() => expect(assign).toHaveBeenCalledWith('https://linear.app/oauth/authorize?state=y'));
		} finally {
			Object.defineProperty(window, 'location', { configurable: true, value: real });
		}
	});

	it('adds, edits and removes stage overrides and saves the payload', async () => {
		listMock.mockResolvedValue([connected({ stage_overrides: { Blocked: 'blocked', QA: 'in_review' } })]);
		setMock.mockResolvedValue(connected({ stage_overrides: { Shipped: 'done', Hold: 'blocked' } }));
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await screen.findByTestId('linear-connected');
		expect((input('State name 1')).value).toBe('Blocked');
		await fireEvent.click(screen.getAllByRole('button', { name: /^Remove override 2/ })[0]);
		await fireEvent.input(input('State name 1'), { target: { value: 'Shipped' } });
		await fireEvent.change(screen.getByLabelText('Stage 1'), { target: { value: 'done' } });
		await fireEvent.click(screen.getByRole('button', { name: /Add override/ }));
		await fireEvent.input(input('State name 2'), { target: { value: 'Hold' } });
		await fireEvent.change(screen.getByLabelText('Stage 2'), { target: { value: 'blocked' } });
		await fireEvent.click(screen.getByRole('button', { name: /Save overrides/ }));
		await waitFor(() =>
			expect(setMock).toHaveBeenCalledWith(undefined, ORG, 'linear', { enabled: true, config: { stage_overrides: { Shipped: 'done', Hold: 'blocked' } } })
		);
		expect((await screen.findByText('Stage overrides saved.'))).toBeTruthy();
	});

	it('shows the server error when saving overrides is refused', async () => {
		listMock.mockResolvedValue([connected()]);
		setMock.mockRejectedValue(problem(422, 'stage_overrides: "x" is not a stage'));
		render(OrgIntegrations, { orgID: ORG, orgName: 'Acme' });
		await fireEvent.click(await screen.findByRole('button', { name: /Add override/ }));
		await fireEvent.click(screen.getByRole('button', { name: /Save overrides/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('is not a stage');
	});
});

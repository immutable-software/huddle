import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import AdminIntegrations from './AdminIntegrations.svelte';
import { ApiError } from '$lib/api';
import {
	listInstallIntegrations,
	postForm,
	removeInstallIntegration,
	setInstallIntegration,
	startGitHubManifest,
	testInstallIntegration,
	type InstallIntegration
} from '$lib/api/integrations';

vi.mock('$lib/api/integrations', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return {
		...actual,
		listInstallIntegrations: vi.fn(),
		setInstallIntegration: vi.fn(),
		removeInstallIntegration: vi.fn(),
		startGitHubManifest: vi.fn(),
		testInstallIntegration: vi.fn(),
		postForm: vi.fn()
	};
});

const listMock = vi.mocked(listInstallIntegrations);
const setMock = vi.mocked(setInstallIntegration);
const removeMock = vi.mocked(removeInstallIntegration);
const manifestMock = vi.mocked(startGitHubManifest);
const postMock = vi.mocked(postForm);
const testMock = vi.mocked(testInstallIntegration);

const SECRET = 'whsec-0123456789abcdef0123';

const schema = {
	type: 'object',
	required: ['app_id', 'app_slug', 'private_key', 'webhook_secret'],
	properties: {
		app_id: { type: 'string', title: 'App ID' },
		app_slug: { type: 'string', title: 'App slug' },
		private_key: { type: 'string', title: 'Private key (PEM)', writeOnly: true },
		webhook_secret: { type: 'string', title: 'Webhook secret', writeOnly: true }
	}
};

const github = (over: Partial<InstallIntegration> = {}): InstallIntegration => ({
	kind: 'github',
	name: 'GitHub',
	description: 'Connect GitHub.',
	schema,
	status: { state: 'not_configured', env_ignored: false },
	config: {},
	secrets_set: [],
	can_create_app: true,
	can_test: false,
	...over
});

const problem = (status: number, detail: string) => new ApiError(status, 'x', { title: 'x', status, detail } as never);

beforeEach(() => {
	vi.clearAllMocks();
	listMock.mockResolvedValue([github()]);
	window.history.replaceState(null, '', '/settings/integrations');
});
afterEach(cleanup);

describe('install integrations (IMM-3040)', () => {
	it('shows each state: not configured, seeded from the deployment (still editable), configured, env ignored and invalid with its reason', async () => {
		listMock.mockResolvedValue([
			github(),
			github({ kind: 'slack', name: 'Slack', status: { state: 'configured', source: 'seed', env_ignored: false }, config: { app_id: '5' }, updated_at: '2026-12-04T00:00:00Z' }),
			github({ kind: 'google', name: 'Google', status: { state: 'configured', source: 'stored', env_ignored: true }, config: { app_id: '9' }, secrets_set: ['webhook_secret'], updated_at: '2026-12-04T00:00:00Z' }),
			github({ kind: 'email', name: 'Email', status: { state: 'invalid', source: 'stored', env_ignored: false, reason: '/app_id: pattern' } })
		]);
		render(AdminIntegrations);
		expect((await screen.findByTestId('state-github')).textContent?.trim()).toBe('Not configured');
		expect(screen.getByTestId('state-slack').textContent?.trim()).toBe('Configured');
		expect(screen.getByTestId('state-google').textContent?.trim()).toBe('Configured');
		expect(screen.getByTestId('state-email').textContent?.trim()).toBe('Invalid');
		expect(screen.getByTestId('reason-email').textContent).toContain('/app_id: pattern');
		const slack = document.querySelector('[data-kind="slack"]')!.closest('li') as HTMLElement;
		expect(within(slack).getByTestId('seed-slack').textContent).toContain('at first start');
		expect(within(slack).queryByTestId('env-ignored-slack')).toBeNull();
		expect(within(slack).getByRole('button', { name: /Edit/ })).toBeTruthy();
		const google = document.querySelector('[data-kind="google"]')!.closest('li') as HTMLElement;
		expect(within(google).getByTestId('env-ignored-google').textContent).toContain('it is not used');
		expect(within(google).getByText('Set')).toBeTruthy();
	});

	it('saves the form, sending each secret once, and never shows it afterwards', async () => {
		setMock.mockResolvedValue(github({ status: { state: 'configured', source: 'stored', env_ignored: false }, config: { app_id: '42', app_slug: 'huddle' }, secrets_set: ['private_key', 'webhook_secret'] }));
		render(AdminIntegrations);
		await fireEvent.click(await screen.findByRole('button', { name: /Set up/ }));
		await fireEvent.input(screen.getByLabelText('App ID'), { target: { value: '42' } });
		await fireEvent.input(screen.getByLabelText('App slug'), { target: { value: 'huddle' } });
		await fireEvent.input(screen.getByLabelText('Private key (PEM)'), { target: { value: 'PEM-VALUE' } });
		await fireEvent.input(screen.getByLabelText('Webhook secret'), { target: { value: SECRET } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(setMock).toHaveBeenCalledTimes(1));
		expect(setMock).toHaveBeenCalledWith(undefined, 'github', {
			config: { app_id: '42', app_slug: 'huddle' },
			secrets: { private_key: 'PEM-VALUE', webhook_secret: SECRET }
		});
		expect((await screen.findByRole('status')).textContent).toContain('GitHub saved. It is in use now.');
		expect(document.body.textContent).not.toContain(SECRET);
		expect(document.body.textContent).not.toContain('PEM-VALUE');
	});

	it('edits Volumes in its own panel, not the generic form, and saves through the same route (IMM-3386)', async () => {
		const seeded = { builtin: { repos: { class: 'longhorn', size: '10Gi' } } };
		const volumes = github({ kind: 'volumes', name: 'Volumes', schema: { type: 'object', properties: { enabled: { type: 'boolean' } } }, config: seeded, secrets_set: [], can_create_app: false, status: { state: 'configured', source: 'seed', env_ignored: false } });
		listMock.mockResolvedValue([volumes]);
		setMock.mockResolvedValue(volumes);
		render(AdminIntegrations);
		expect((await screen.findByTestId('volumes-summary')).textContent).toContain('Projects cannot add their own volumes');
		expect(screen.queryByText('Not set')).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: /Edit/ }));
		await fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
		await waitFor(() => expect(setMock).toHaveBeenCalledWith(undefined, 'volumes', { config: seeded }));
	});

	it('shows the property and keyword the server refused on, as it comes', async () => {
		setMock.mockRejectedValue(problem(422, 'config: /app_id: pattern'));
		render(AdminIntegrations);
		await fireEvent.click(await screen.findByRole('button', { name: /Set up/ }));
		await fireEvent.input(screen.getByLabelText('App ID'), { target: { value: 'x' } });
		await fireEvent.input(screen.getByLabelText('App slug'), { target: { value: 's' } });
		await fireEvent.input(screen.getByLabelText('Private key (PEM)'), { target: { value: 'k' } });
		await fireEvent.input(screen.getByLabelText('Webhook secret'), { target: { value: SECRET } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		// The page shows the server's words, and the shared field shows its own line under the property (an alert each).
		await screen.findAllByRole('alert');
		expect(screen.getAllByRole('alert').map((a) => a.textContent).join(' ')).toContain('/app_id: pattern');
		expect(document.getElementById('install-github-app_id-error')?.textContent).toMatch(/not in the expected format/);
	});

	it('creates the GitHub App: asks for the manifest and posts it to GitHub, with the optional organization', async () => {
		manifestMock.mockResolvedValue({ url: 'https://github.com/settings/apps/new?state=s1', method: 'POST', fields: { manifest: '{"name":"x"}' }, state: 's1', expires_at: '2026-12-04T12:30:00Z' });
		render(AdminIntegrations);
		await fireEvent.click(await screen.findByRole('button', { name: 'Create GitHub App' }));
		await waitFor(() => expect(postMock).toHaveBeenCalledTimes(1));
		expect(manifestMock).toHaveBeenCalledWith(undefined, {});
		expect(postMock.mock.calls[0].slice(1)).toEqual(['https://github.com/settings/apps/new?state=s1', { manifest: '{"name":"x"}' }]);
		expect(postMock.mock.calls[0][0]).toBe(document);
	});

	it('asks for confirmation naming the stored App before replacing it, then sends replace', async () => {
		manifestMock.mockResolvedValue({ url: 'https://github.com/settings/apps/new?state=s3', method: 'POST', fields: { manifest: '{}' }, state: 's3', expires_at: '2026-12-04T12:30:00Z' });
		listMock.mockResolvedValue([github({ status: { state: 'configured', source: 'stored', env_ignored: false }, config: { app_id: '4242', app_slug: 'huddle-old' }, updated_at: '2026-12-04T00:00:00Z' })]);
		render(AdminIntegrations);
		await fireEvent.click(await screen.findByRole('button', { name: 'Create GitHub App' }));
		const dialog = await screen.findByRole('alertdialog');
		expect(dialog.textContent).toContain('huddle-old (id 4242)');
		expect(dialog.textContent).toContain('stops working');
		expect(manifestMock).not.toHaveBeenCalled();
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		expect(manifestMock).not.toHaveBeenCalled();
		await fireEvent.click(screen.getByRole('button', { name: 'Create GitHub App' }));
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Create a new App' }));
		await waitFor(() => expect(manifestMock).toHaveBeenCalledWith(undefined, { replace: true }));
	});

	it('sends the optional GitHub organization, trimmed', async () => {
		manifestMock.mockResolvedValue({ url: 'https://github.com/organizations/acme-inc/settings/apps/new?state=s2', method: 'POST', fields: { manifest: '{}' }, state: 's2', expires_at: '2026-12-04T12:30:00Z' });
		render(AdminIntegrations);
		await fireEvent.input(await screen.findByLabelText(/GitHub organization that should own the App/), { target: { value: ' acme-inc ' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Create GitHub App' }));
		await waitFor(() => expect(manifestMock).toHaveBeenCalledTimes(1));
		expect(manifestMock).toHaveBeenCalledWith(undefined, { organization: 'acme-inc' });
	});

	it('still offers Create GitHub App and Edit while the deployment seeded GitHub', async () => {
		listMock.mockResolvedValue([github({ status: { state: 'configured', source: 'seed', env_ignored: false }, config: { app_id: '1' }, updated_at: '2026-12-04T00:00:00Z' })]);
		render(AdminIntegrations);
		await screen.findByTestId('seed-github');
		expect(screen.getByRole('button', { name: 'Create GitHub App' })).toBeTruthy();
		expect(screen.getByRole('button', { name: /Edit/ })).toBeTruthy();
	});

	it('says why creating the App was refused (409) and posts nothing', async () => {
		manifestMock.mockRejectedValue(problem(409, "this deployment's public address is not set (HUDDLE_PUBLIC_URL)"));
		render(AdminIntegrations);
		await fireEvent.click(await screen.findByRole('button', { name: 'Create GitHub App' }));
		expect((await screen.findByRole('alert')).textContent).toContain('public address is not set');
		expect(postMock).not.toHaveBeenCalled();
	});

	it('reports the manifest callback result from ?github= and clears it from the address', async () => {
		window.history.replaceState(null, '', '/settings/integrations?github=created');
		render(AdminIntegrations);
		expect((await screen.findByRole('status')).textContent).toContain('The GitHub App was created');
		expect(window.location.search).toBe('');
		cleanup();
		window.history.replaceState(null, '', '/settings/integrations?github=github_unavailable');
		render(AdminIntegrations);
		expect((await screen.findByRole('alert')).textContent).toContain('GitHub could not be reached');
	});

	it('removes the stored settings after a confirmation', async () => {
		listMock.mockResolvedValue([github({ status: { state: 'configured', source: 'stored', env_ignored: false }, config: { app_id: '1' }, updated_at: '2026-12-04T00:00:00Z' })]);
		removeMock.mockResolvedValue(github());
		render(AdminIntegrations);
		await fireEvent.click(await screen.findByRole('button', { name: /Remove/ }));
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }));
		await waitFor(() => expect(removeMock).toHaveBeenCalledWith(undefined, 'github'));
		expect((await screen.findByTestId('state-github')).textContent?.trim()).toBe('Not configured');
	});

	const sink = (over: Partial<InstallIntegration> = {}): InstallIntegration =>
		github({
			kind: 'transcript_sink',
			name: 'Transcript sink',
			can_create_app: false,
			can_test: true,
			schema: {
				type: 'object',
				properties: { url: { type: 'string', title: 'Push URL' }, password: { type: 'string', title: 'Basic auth password', writeOnly: true } }
			},
			status: { state: 'configured', source: 'stored', env_ignored: false },
			config: { url: 'https://loki.example.com/loki/api/v1/push' },
			secrets_set: ['password'],
			updated_at: '2026-12-29T00:00:00Z',
			...over
		});

	it('shows the transcript shipping status for a configured sink (IMM-3674)', async () => {
		listMock.mockResolvedValue([
			sink({ transcript: { last_success: '2026-12-29T10:00:00Z', lag_seconds: 12.4, queued: 5, sent: 40, dropped: 2, last_error: 'the destination answered HTTP 503' } })
		]);
		render(AdminIntegrations);
		const line = await screen.findByTestId('shipping-transcript_sink');
		expect(line.textContent).toContain('lag 12s');
		expect(line.textContent).toContain('queued 5');
		expect(line.textContent).toContain('dropped 2');
		expect((await screen.findByTestId('shipping-error-transcript_sink')).textContent).toContain('HTTP 503');
	});

	it('shows no shipping line for a kind without one', async () => {
		listMock.mockResolvedValue([sink()]);
		render(AdminIntegrations);
		await screen.findByTestId('state-transcript_sink');
		expect(screen.queryByTestId('shipping-transcript_sink')).toBeNull();
	});

	it('offers Test only for a configured kind that can be tested, and shows the result line (IMM-3673)', async () => {
		listMock.mockResolvedValue([github({ status: { state: 'configured', source: 'stored', env_ignored: false }, config: { app_id: '1' }, updated_at: '2026-12-04T00:00:00Z' }), sink()]);
		testMock.mockResolvedValue({ ok: true, message: 'the loki destination accepted the test line (HTTP 204)' });
		render(AdminIntegrations);
		await screen.findByTestId('state-transcript_sink');
		expect(screen.queryByRole('button', { name: 'Test GitHub' })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Test Transcript sink' }));
		await waitFor(() => expect(testMock).toHaveBeenCalledWith(undefined, 'transcript_sink'));
		expect((await screen.findByTestId('test-transcript_sink')).textContent).toContain('HTTP 204');
		// The credential is shown only as Set.
		expect(document.body.textContent).toContain('Set');
	});

	it('shows a refused test as an error line and offers no Test while the sink is not configured', async () => {
		listMock.mockResolvedValue([sink()]);
		testMock.mockResolvedValue({ ok: false, message: 'the destination answered HTTP 401' });
		render(AdminIntegrations);
		await fireEvent.click(await screen.findByRole('button', { name: 'Test Transcript sink' }));
		expect((await screen.findByTestId('test-transcript_sink')).textContent).toContain('HTTP 401');
		cleanup();
		listMock.mockResolvedValue([sink({ status: { state: 'not_configured', env_ignored: false }, updated_at: undefined, config: {}, secrets_set: [] })]);
		render(AdminIntegrations);
		await screen.findByTestId('state-transcript_sink');
		expect(screen.queryByRole('button', { name: /^Test/ })).toBeNull();
	});
});

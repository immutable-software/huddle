import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import ProjectTokens from './ProjectTokens.svelte';
import {
	listProjectTokens,
	listOrganizationTokens,
	listInstallTokens,
	editProjectToken,
	editOrganizationToken,
	editInstallToken,
	tokenEditMissing,
	ApiError,
	type ProjectToken,
	type OrganizationToken,
	type InstallToken
} from '$lib/api';

vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return {
		...actual,
		listProjectTokens: vi.fn(),
		listOrganizationTokens: vi.fn(),
		listInstallTokens: vi.fn(),
		editProjectToken: vi.fn(),
		editOrganizationToken: vi.fn(),
		editInstallToken: vi.fn()
	};
});

const PROJECT = '33333333-3333-4333-8333-333333333333';
const ORG = '44444444-4444-4444-8444-444444444444';

const live: ProjectToken = {
	id: '55555555-5555-4555-8555-555555555555',
	name: 'acme-app',
	role: 'Agent Client',
	permissions: [],
	status: 'active',
	created_by: '100000000000000000001',
	created_at: '2026-11-01T00:00:00Z',
	last_used_at: null,
	expires_at: null,
	revoked_at: null,
	rotated_at: null
};
const custom: ProjectToken = {
	...live,
	id: '66666666-6666-4666-8666-666666666666',
	name: 'reader',
	role: 'Custom',
	permissions: ['AgentConversations: Read', 'ProjectFiles: Read']
};
const revoked: ProjectToken = { ...live, id: '77777777-7777-4777-8777-777777777777', name: 'gone', status: 'revoked', revoked_at: '2026-11-03T00:00:00Z' };
const rotated: ProjectToken = { ...live, id: '88888888-8888-4888-8888-888888888888', name: 'was', rotated_at: '2026-11-05T00:00:00Z' };

const listP = vi.mocked(listProjectTokens);
const editP = vi.mocked(editProjectToken);
const editO = vi.mocked(editOrganizationToken);
const editI = vi.mocked(editInstallToken);

beforeEach(() => {
	vi.clearAllMocks();
	listP.mockResolvedValue([live, custom, revoked, rotated]);
	editP.mockResolvedValue(live);
});

function row(name: string): HTMLElement {
	const item = screen.getByText(name).closest('li');
	if (!item) throw new Error(`no row for ${name}`);
	return item as HTMLElement;
}

const editButton = (name: string) => within(row(name)).queryByRole('button', { name: `Edit the permissions of ${name}` });

function group(form: HTMLElement, legend: string): HTMLElement {
	const g = within(form)
		.getAllByRole('group')
		.find((el) => el.querySelector('legend')?.textContent === legend);
	if (!g) throw new Error(`no group ${legend}`);
	return g;
}

async function openEdit(name: string): Promise<HTMLElement> {
	await screen.findByText(name);
	const button = editButton(name);
	if (!button) throw new Error(`no Edit on ${name}`);
	await fireEvent.click(button);
	return screen.findByRole('region', { name: 'Edit token permissions' });
}

describe('Edit on the Tokens section (IMM-3494)', () => {
	it('is offered on a live token, not on a revoked one or one already rotated', async () => {
		render(ProjectTokens, { props: { projectID: PROJECT } });
		await screen.findByText('acme-app');
		expect(editButton('acme-app')).toBeTruthy();
		expect(editButton('reader')).toBeTruthy();
		expect(editButton('gone')).toBeNull();
		expect(editButton('was')).toBeNull();
	});

	it('opens pre-filled with the token’s preset, and saves a changed set as permissions', async () => {
		render(ProjectTokens, { props: { projectID: PROJECT } });
		const form = await openEdit('acme-app');
		const presets = within(form).getByRole('group', { name: 'Presets' });
		expect(within(presets).getByRole('button', { name: 'Agent Client (default)' }).getAttribute('aria-pressed')).toBe('true');
		await fireEvent.click(within(group(form, 'Project files')).getByRole('checkbox', { name: 'Read' }));
		await fireEvent.click(within(form).getByRole('button', { name: 'Save the permissions of acme-app' }));
		await waitFor(() => expect(editP).toHaveBeenCalledTimes(1));
		const [, project, id, input] = editP.mock.calls[0];
		expect(project).toBe(PROJECT);
		expect(id).toBe(live.id);
		expect('role' in input).toBe(false);
		expect([...(input.permissions ?? [])].sort()).toEqual(
			[
				'AgentConversations: Create',
				'AgentConversations: ReadOwn',
				'AgentMessages: CreateOwn',
				'AgentMessages: ReadOwn',
				'ProjectFiles: Read',
				'Requests: PatchOwn',
				'Requests: ReadOwn'
			].sort()
		);
		// Saved: the form closes and the list is read again.
		await waitFor(() => expect(screen.queryByRole('region', { name: 'Edit token permissions' })).toBeNull());
		expect(listP).toHaveBeenCalledTimes(2);
	});

	it('opens a Custom token with its own set ticked, and a preset chosen is sent as the role', async () => {
		render(ProjectTokens, { props: { projectID: PROJECT } });
		const form = await openEdit('reader');
		expect((within(group(form, 'Sessions')).getByRole('checkbox', { name: 'Read' }) as HTMLInputElement).checked).toBe(true);
		expect((within(group(form, 'Project files')).getByRole('checkbox', { name: 'Read' }) as HTMLInputElement).checked).toBe(true);
		expect((within(group(form, 'Sessions')).getByRole('checkbox', { name: 'Create' }) as HTMLInputElement).checked).toBe(false);
		await fireEvent.click(within(form).getByRole('button', { name: /^Project Agent Client/ }));
		await fireEvent.click(within(form).getByRole('button', { name: 'Save the permissions of reader' }));
		await waitFor(() => expect(editP).toHaveBeenCalledTimes(1));
		expect(editP.mock.calls[0][3]).toEqual({ role: 'Project Agent Client' });
	});

	it('Cancel closes the form and sends nothing', async () => {
		render(ProjectTokens, { props: { projectID: PROJECT } });
		const form = await openEdit('acme-app');
		await fireEvent.click(within(form).getByRole('button', { name: /Cancel/ }));
		await waitFor(() => expect(screen.queryByRole('region', { name: 'Edit token permissions' })).toBeNull());
		expect(editP).not.toHaveBeenCalled();
	});

	it('shows a ceiling refusal naming the permissions the editor lacks, and keeps the form open', async () => {
		editP.mockRejectedValue(
			new ApiError(422, 'PATCH', {
				type: 'about:blank',
				title: 'Unprocessable Entity',
				status: 422,
				detail: 'you do not hold ProjectFiles: Delete, Requests: Patch in this project, so you cannot give it to a token',
				errors: [
					{ message: 'you do not hold ProjectFiles: Delete', location: 'body.permissions', value: 'ProjectFiles: Delete' },
					{ message: 'you do not hold Requests: Patch', location: 'body.permissions', value: 'Requests: Patch' }
				]
			})
		);
		render(ProjectTokens, { props: { projectID: PROJECT } });
		const form = await openEdit('reader');
		await fireEvent.click(within(form).getByRole('button', { name: 'Save the permissions of reader' }));
		const alert = await within(form).findByRole('alert');
		expect(alert.textContent).toContain('You do not hold ProjectFiles: Delete, Requests: Patch in this project');
		expect(screen.getByRole('region', { name: 'Edit token permissions' })).toBeTruthy();
	});

	it('reloads the list on a 409 (revoked or rotated elsewhere)', async () => {
		editP.mockRejectedValue(new ApiError(409, 'PATCH', { type: 'about:blank', title: 'Conflict', status: 409, detail: 'the token is revoked' }));
		render(ProjectTokens, { props: { projectID: PROJECT } });
		const form = await openEdit('acme-app');
		await fireEvent.click(within(form).getByRole('button', { name: 'Save the permissions of acme-app' }));
		const alert = await within(form).findByRole('alert');
		expect(alert.textContent).toContain('revoked or rotated');
		await waitFor(() => expect(listP).toHaveBeenCalledTimes(2));
	});

	it('edits an organization token, offering the Projects group on a Custom set', async () => {
		const orgToken: OrganizationToken = { ...custom, organization_id: ORG, name: 'fleet', permissions: ['Projects: Read'] };
		vi.mocked(listOrganizationTokens).mockResolvedValue([orgToken]);
		editO.mockResolvedValue(orgToken);
		render(ProjectTokens, { props: { scope: 'organization', organizationID: ORG } });
		const form = await openEdit('fleet');
		const projects = group(form, 'Projects');
		expect((within(projects).getByRole('checkbox', { name: 'Read' }) as HTMLInputElement).checked).toBe(true);
		await fireEvent.click(within(form).getByRole('button', { name: 'Save the permissions of fleet' }));
		await waitFor(() => expect(editO).toHaveBeenCalledTimes(1));
		expect(editO.mock.calls[0].slice(1)).toEqual([ORG, orgToken.id, { permissions: ['Projects: Read'] }]);
	});

	it('edits an install token’s operator reads, never a role', async () => {
		const inst: InstallToken = { ...custom, name: 'ops', permissions: ['Users: Read'], expires_at: '2027-01-01T00:00:00Z' } as InstallToken;
		vi.mocked(listInstallTokens).mockResolvedValue([inst]);
		editI.mockResolvedValue(inst);
		render(ProjectTokens, { props: { scope: 'install' } });
		const form = await openEdit('ops');
		expect(within(form).queryByRole('group', { name: 'Presets' })).toBeNull();
		await fireEvent.click(within(form).getByRole('checkbox', { name: 'Organizations' }));
		await fireEvent.click(within(form).getByRole('button', { name: 'Save the permissions of ops' }));
		await waitFor(() => expect(editI).toHaveBeenCalledTimes(1));
		expect(editI.mock.calls[0][1]).toBe(inst.id);
		expect([...(editI.mock.calls[0][2].permissions ?? [])].sort()).toEqual(['Organizations: Read', 'Users: Read']);
	});
});

describe('tokenEditMissing', () => {
	it('reads the permissions from the body.permissions errors only', () => {
		expect(
			tokenEditMissing({
				errors: [
					{ location: 'body.permissions', value: 'Users: Read', message: 'x' },
					{ location: 'body.name', value: 'n', message: 'y' }
				]
			})
		).toEqual(['Users: Read']);
		expect(tokenEditMissing(undefined)).toEqual([]);
		expect(tokenEditMissing({ detail: 'no errors' })).toEqual([]);
	});
});

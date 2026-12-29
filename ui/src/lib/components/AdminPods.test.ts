import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import AdminPods from './AdminPods.svelte';
import { ApiError, listAdminPods, releaseSessionPod, type AdminPod, type AdminPods as Pods } from '$lib/api';

vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listAdminPods: vi.fn(), releaseSessionPod: vi.fn(), createApiClient: vi.fn(() => ({})) };
});

const listMock = vi.mocked(listAdminPods);
const releaseMock = vi.mocked(releaseSessionPod);
const GIB = 1024 ** 3;

const pod = (name: string, state: AdminPod['state'], extra: Partial<AdminPod> = {}): AdminPod => ({
	name,
	sessionId: `s-${name}`,
	sessionName: `Session ${name}`,
	organizationId: 'o1',
	organizationName: 'Personal (Andrew Myhre)',
	organizationSlug: 'p',
	projectId: `p-${name}`,
	projectName: 'Huddle',
	owner: 'sub',
	ownerName: 'Andrew Myhre',
	state,
	lastActivityAt: new Date(Date.now() - 5 * 60_000).toISOString(),
	node: 'node-a',
	memoryRequestBytes: 5 * GIB,
	podCreatedAt: new Date().toISOString(),
	...extra
});

const answer = (pods: AdminPod[], listed = true): Pods => ({
	listed,
	pods,
	totals: { pods: pods.length, memoryRequestBytes: pods.reduce((n, p) => n + p.memoryRequestBytes, 0) },
	asOf: new Date().toISOString()
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe('AdminPods (IMM-3677)', () => {
	it('lists each pod with a total, and offers Release only on an idle pod', async () => {
		listMock.mockResolvedValue(answer([pod('a', 'idle'), pod('b', 'running'), pod('c', 'waiting')]));
		render(AdminPods);
		expect((await screen.findByTestId('pods-total')).textContent).toContain('3 pods, 15 GiB reserved');
		expect(screen.getAllByRole('button', { name: /Release the pod/ })).toHaveLength(1);
		expect(screen.getByText('Idle 5m')).toBeTruthy();
		expect(screen.getByText('Waiting for a person')).toBeTruthy();
		expect(screen.getAllByText(/Personal \(Andrew Myhre\) \/ Huddle \/ Andrew Myhre/)).toHaveLength(3);
	});

	it('releases an idle pod through the session route and reloads', async () => {
		listMock.mockResolvedValueOnce(answer([pod('a', 'idle')])).mockResolvedValueOnce(answer([]));
		releaseMock.mockResolvedValue({} as never);
		render(AdminPods);
		await fireEvent.click(await screen.findByRole('button', { name: /Release the pod of Session a/ }));
		await waitFor(() => expect(releaseMock).toHaveBeenCalledWith(expect.anything(), 'p-a', 's-a'));
		expect(await screen.findByText('No agent pod is running.')).toBeTruthy();
		expect((screen.getByRole('status')).textContent).toContain('Released the pod of Session a.');
	});

	it('says so when a pod is no longer idle', async () => {
		listMock.mockResolvedValue(answer([pod('a', 'idle')]));
		releaseMock.mockRejectedValue(new ApiError(409, 'POST', undefined));
		render(AdminPods);
		await fireEvent.click(await screen.findByRole('button', { name: /Release the pod/ }));
		expect((await screen.findByRole('alert')).textContent).toContain('no longer idle');
	});

	it('explains an install with no cluster', async () => {
		listMock.mockResolvedValue(answer([], false));
		render(AdminPods);
		expect(await screen.findByText(/no cluster/)).toBeTruthy();
	});

	it('shows an error with Try again', async () => {
		listMock.mockRejectedValue(new ApiError(500, 'GET', undefined));
		render(AdminPods);
		expect((await screen.findByRole('alert')).textContent).toContain('Could not load the agent pods.');
		expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
	});
});

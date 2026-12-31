import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import AdminPods from './AdminPods.svelte';
import { setAdminPodsFeed, type ListingFeed } from '$lib/listingFeed';
import { ApiError, listAdminPods, releaseSessionPod, stopSession, type AdminPod, type AdminPods as Pods } from '$lib/api';

vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, listAdminPods: vi.fn(), releaseSessionPod: vi.fn(), stopSession: vi.fn(), createApiClient: vi.fn(() => ({})) };
});

const listMock = vi.mocked(listAdminPods);
const releaseMock = vi.mocked(releaseSessionPod);
const stopMock = vi.mocked(stopSession);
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
	parentSessionId: '',
	parentSessionName: '',
	parentProjectId: '',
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
	vi.useRealTimers();
	vi.clearAllMocks();
	setAdminPodsFeed({ live: () => false, subscribe: () => () => {} });
});

/** A feed the test drives: signal() is a `pods` event, setLive() the stream going up or down. */
function drivenFeed() {
	let onSignal: (() => void) | null = null;
	let onLive: ((l: boolean) => void) | null = null;
	let unsubscribed = 0;
	const feed: ListingFeed = {
		live: () => false,
		subscribe(s, l) {
			onSignal = () => s('structure');
			onLive = l ?? null;
			return () => unsubscribed++;
		}
	};
	setAdminPodsFeed(feed);
	return { signal: () => onSignal?.(), setLive: (l: boolean) => onLive?.(l), unsubscribed: () => unsubscribed };
}

describe('AdminPods (IMM-3677)', () => {
	it('lists each pod with a total, and offers Stop on every row', async () => {
		listMock.mockResolvedValue(answer([pod('a', 'idle'), pod('b', 'running'), pod('c', 'waiting')]));
		render(AdminPods);
		expect((await screen.findByTestId('pods-total')).textContent).toContain('3 pods, 15 GiB reserved');
		expect(screen.getAllByRole('button', { name: /^Stop / })).toHaveLength(3);
		expect(screen.getByText('Idle 5m')).toBeTruthy();
		expect(screen.getByText('Waiting for a person')).toBeTruthy();
		expect(screen.getAllByText(/Personal \(Andrew Myhre\) \/ Huddle \/ Andrew Myhre/)).toHaveLength(3);
	});

	it('releases an idle pod through the session route and reloads', async () => {
		listMock.mockResolvedValueOnce(answer([pod('a', 'idle')])).mockResolvedValueOnce(answer([]));
		releaseMock.mockResolvedValue({} as never);
		render(AdminPods);
		await fireEvent.click(await screen.findByRole('button', { name: 'Stop Session a' }));
		await waitFor(() => expect(releaseMock).toHaveBeenCalledWith(expect.anything(), 'p-a', 's-a'));
		expect(await screen.findByText('No agent pod is running.')).toBeTruthy();
		expect((screen.getByRole('status')).textContent).toContain('Released the pod of Session a.');
	});

	it('says so when a pod is no longer idle', async () => {
		listMock.mockResolvedValue(answer([pod('a', 'idle')]));
		releaseMock.mockRejectedValue(new ApiError(409, 'POST', undefined));
		render(AdminPods);
		await fireEvent.click(await screen.findByRole('button', { name: /^Stop / }));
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

	it('stops a running pod only after a confirm, through the session stop route', async () => {
		listMock.mockResolvedValueOnce(answer([pod('b', 'running')])).mockResolvedValueOnce(answer([]));
		stopMock.mockResolvedValue({} as never);
		render(AdminPods);
		await fireEvent.click(await screen.findByRole('button', { name: 'Stop Session b' }));
		expect(stopMock).not.toHaveBeenCalled();
		expect(screen.getByText('The session stops. It cannot be resumed.')).toBeTruthy();
		await fireEvent.click(document.querySelector('[data-confirm]')!);
		await waitFor(() => expect(stopMock).toHaveBeenCalledWith(expect.anything(), 'p-b', 's-b'));
		expect(releaseMock).not.toHaveBeenCalled();
		expect(await screen.findByText('Stopped Session b.')).toBeTruthy();
	});

	it('cancelling the confirm stops nothing', async () => {
		listMock.mockResolvedValue(answer([pod('b', 'waiting')]));
		render(AdminPods);
		await fireEvent.click(await screen.findByRole('button', { name: 'Stop Session b' }));
		await fireEvent.click(screen.getByRole('button', { name: /Cancel/ }));
		expect(stopMock).not.toHaveBeenCalled();
		expect(screen.queryByText('The session stops. It cannot be resumed.')).toBeNull();
	});

	it('an idle pod is stopped by releasing it, with no confirm', async () => {
		listMock.mockResolvedValue(answer([pod('a', 'idle')]));
		releaseMock.mockResolvedValue({} as never);
		render(AdminPods);
		await fireEvent.click(await screen.findByRole('button', { name: 'Stop Session a' }));
		await waitFor(() => expect(releaseMock).toHaveBeenCalledWith(expect.anything(), 'p-a', 's-a'));
		expect(stopMock).not.toHaveBeenCalled();
	});

	it('groups a sub-agent under its parent, indented with a tree glyph', async () => {
		listMock.mockResolvedValue(
			answer([
				pod('k1', 'running', { sessionName: 'kid one', parentSessionId: 's-p', parentSessionName: 'Parent', parentProjectId: 'p-p' }),
				pod('p', 'idle', { sessionName: 'Parent' }),
				pod('k2', 'idle', { sessionName: 'kid two', parentSessionId: 's-p', parentSessionName: 'Parent', parentProjectId: 'p-p' }),
				pod('z', 'idle', { sessionName: 'Zed' })
			])
		);
		render(AdminPods);
		await screen.findByTestId('pods-total');
		const rows = [...document.querySelectorAll('li')].map((li) => li.getAttribute('data-pod'));
		expect(rows).toEqual(['p', 'k1', 'k2', 'z']);
		const glyph = (n: string) => document.querySelector(`li[data-pod="${n}"] .branch`)?.textContent;
		expect(glyph('k1')).toBe('├');
		expect(glyph('k2')).toBe('└');
		expect(glyph('p')).toBeUndefined();
		expect(document.querySelector('li[data-pod="k1"]')!.getAttribute('data-depth')).toBe('1');
	});

	it('shows a header row for a parent with no pod, its sub-agent beneath', async () => {
		listMock.mockResolvedValue(answer([pod('k', 'running', { parentSessionId: 's-gone', parentSessionName: 'Gone parent', parentProjectId: 'p-g' })]));
		render(AdminPods);
		await screen.findByTestId('pods-total');
		const header = document.querySelector('li[data-parent-header="s-gone"]')!;
		expect(header.textContent).toContain('Gone parent');
		expect(header.querySelector('.pip')).toBeNull();
		expect(header.querySelector('button')).toBeNull();
		expect(header.nextElementSibling!.getAttribute('data-pod')).toBe('k');
	});

	it('uses the side list pip: states, Ready, and the sub-agent count on a working parent', async () => {
		listMock.mockResolvedValue(
			answer([
				pod('p', 'idle', { sessionName: 'Parent' }),
				pod('k1', 'running', { parentSessionId: 's-p' }),
				pod('k2', 'running', { parentSessionId: 's-p' }),
				pod('w', 'waiting'),
				pod('i', 'idle')
			])
		);
		render(AdminPods);
		await screen.findByTestId('pods-total');
		const pip = (n: string) => document.querySelector(`li[data-pod="${n}"] .pip`)!;
		expect(pip('p').getAttribute('data-state')).toBe('idle');
		expect(pip('p').getAttribute('data-pod')).toBe('ready');
		expect(pip('p').querySelector('[data-testid="pip-halo-count"]')!.textContent).toBe('2');
		expect(pip('p').getAttribute('aria-label')).toBe('Idle, 2 sub-agents working');
		expect(pip('k1').getAttribute('data-state')).toBe('working');
		expect(pip('w').getAttribute('data-state')).toBe('needs-input');
		expect(pip('i').getAttribute('data-state')).toBe('idle');
		expect(pip('i').getAttribute('data-pod')).toBe('ready');
		expect(pip('i').getAttribute('title')).toBe('Idle, its agent is running and holds a pod');
	});

	it('a waiting sub-agent makes its idle parent need input', async () => {
		listMock.mockResolvedValue(answer([pod('p', 'idle'), pod('k', 'waiting', { parentSessionId: 's-p' })]));
		render(AdminPods);
		await screen.findByTestId('pods-total');
		expect(document.querySelector('li[data-pod="p"] .pip')!.getAttribute('data-state')).toBe('needs-input');
	});

	// IMM-3737: live over the pods stream.
	it('shows a pod that starts, a session that goes idle and a release without a reload, on each stream signal', async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const feed = drivenFeed();
		listMock
			.mockResolvedValueOnce(answer([pod('a', 'running')]))
			.mockResolvedValueOnce(answer([pod('a', 'idle'), pod('b', 'running')]))
			.mockResolvedValueOnce(answer([pod('b', 'running')]));
		render(AdminPods);
		expect((await screen.findByTestId('pods-total')).textContent).toContain('1 pod,');
		feed.signal();
		await vi.advanceTimersByTimeAsync(1600);
		await waitFor(() => expect(screen.getByTestId('pods-total').textContent).toContain('2 pods,'));
		expect(screen.getByText('Idle 5m')).toBeTruthy();
		await vi.advanceTimersByTimeAsync(1600);
		feed.signal();
		await vi.advanceTimersByTimeAsync(1600);
		await waitFor(() => expect(screen.getByTestId('pods-total').textContent).toContain('1 pod,'));
		expect(document.querySelector('li[data-pod="a"]')).toBeNull();
	});

	it('reads once for a burst of signals', async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const feed = drivenFeed();
		listMock.mockResolvedValue(answer([pod('a', 'idle')]));
		render(AdminPods);
		await screen.findByTestId('pods-total');
		const before = listMock.mock.calls.length;
		for (let i = 0; i < 10; i++) feed.signal();
		await vi.advanceTimersByTimeAsync(1600);
		expect(listMock.mock.calls.length - before).toBe(1);
	});

	it('falls back to a slow poll while the stream is down, and stops polling when it is up', async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const feed = drivenFeed();
		listMock.mockResolvedValue(answer([pod('a', 'idle')]));
		render(AdminPods);
		await screen.findByTestId('pods-total');
		const base = listMock.mock.calls.length;
		await vi.advanceTimersByTimeAsync(30_500);
		expect(listMock.mock.calls.length).toBe(base + 1);
		feed.setLive(true);
		await vi.advanceTimersByTimeAsync(65_000);
		expect(listMock.mock.calls.length).toBe(base + 1);
		feed.setLive(false); // the stream dropped: polling again
		await vi.advanceTimersByTimeAsync(30_500);
		expect(listMock.mock.calls.length).toBe(base + 2);
	});

	it('unsubscribes from the stream when it goes away', async () => {
		const feed = drivenFeed();
		listMock.mockResolvedValue(answer([]));
		render(AdminPods);
		await screen.findByTestId('pods-total');
		cleanup();
		expect(feed.unsubscribed()).toBe(1);
	});

	it('the open reads plain (audited); each stream signal and slow poll re-read live (IMM-3738)', async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		const feed = drivenFeed();
		listMock.mockResolvedValue(answer([pod('a', 'idle')]));
		render(AdminPods);
		await screen.findByTestId('pods-total');
		expect(listMock.mock.calls[0]?.[1]).toEqual({ live: false });
		feed.signal();
		await vi.advanceTimersByTimeAsync(1600);
		feed.setLive(false); // the stream is down: the slow poll reads live
		await vi.advanceTimersByTimeAsync(30_500);
		expect(listMock.mock.calls.length).toBeGreaterThan(2);
		for (const call of listMock.mock.calls.slice(1)) expect(call[1]).toEqual({ live: true });
	});
});

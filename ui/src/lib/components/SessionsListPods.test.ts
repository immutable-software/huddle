import { describe, it, expect, afterEach, vi } from 'vitest';
import { cleanup, render, screen, fireEvent, waitFor } from '@testing-library/svelte';

const api = vi.hoisted(() => ({ releaseSessionPod: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), ...api, createApiClient: () => ({}) }));

import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import { sessionRow } from '$lib/testing/sessionFixtures';

// IMM-3640: an idle session shows whether it holds a harness pod (Ready, solid) or not (Asleep, a ring); Release pod is
// on the row's menu for an idle session with a pod, for a caller who may stop it.
const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const onchanged = vi.fn();
const props = (rows: ReturnType<typeof sessionRow>[], o: Record<string, unknown> = {}) => ({ controller, rows, loaded: true, invites: [], onjoined: () => {}, canStop: () => true, onchanged, ...o });
const li = (id: string) => document.querySelector(`li[data-id="${id}"]`) as HTMLElement;
afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe('pod pips in the sessions list (IMM-3640)', () => {
	it('tells a ready, an asleep and a running session apart', () => {
		const rows = [
			{ ...sessionRow({ id: 'a', status: 'idle', state: 'idle' }), harness_live: true },
			sessionRow({ id: 'b', status: 'idle', state: 'idle' }),
			{ ...sessionRow({ id: 'c', status: 'running', state: 'running' }), harness_live: true }
		];
		render(SessionsList, props(rows));
		expect(li('a').dataset.pod).toBe('ready');
		expect(li('b').dataset.pod).toBe('asleep');
		expect(li('c').dataset.pod).toBeUndefined();
		expect(li('a').querySelector('.pip')!.getAttribute('title')).toBe('Idle, its agent is running and holds a pod');
		expect(li('b').querySelector('.pip')!.getAttribute('title')).toBe('Idle, no pod; the next message starts it');
	});

	it('flips when the row says the pod is gone', async () => {
		const held = { ...sessionRow({ id: 'a', status: 'idle', state: 'idle' }), harness_live: true };
		const view = render(SessionsList, props([held]));
		expect(li('a').dataset.pod).toBe('ready');
		await view.rerender(props([sessionRow({ id: 'a', status: 'idle', state: 'idle' })]));
		expect(li('a').dataset.pod).toBe('asleep');
	});

	it('offers Release pod only on an idle row with a pod, and calls the release route', async () => {
		api.releaseSessionPod.mockResolvedValue({});
		const rows = [{ ...sessionRow({ id: 'a', status: 'idle', state: 'idle' }), harness_live: true }, sessionRow({ id: 'b', status: 'idle', state: 'idle' })];
		render(SessionsList, props(rows));
		await fireEvent.click(li('b').querySelector('[data-testid="row-action-more"]')!);
		expect(screen.queryByRole('menuitem', { name: 'Release pod' })).toBeNull();
		cleanup();
		render(SessionsList, props(rows));
		await fireEvent.click(li('a').querySelector('[data-testid="row-action-more"]')!);
		await fireEvent.click(await screen.findByRole('menuitem', { name: 'Release pod' }));
		await waitFor(() => expect(api.releaseSessionPod).toHaveBeenCalledWith({}, 'p-1', 'a'));
		await waitFor(() => expect(onchanged).toHaveBeenCalled());
	});

	it('hides Release pod from someone who may not stop the session', async () => {
		const rows = [{ ...sessionRow({ id: 'a', status: 'idle', state: 'idle' }), harness_live: true }];
		render(SessionsList, props(rows, { canStop: () => false }));
		await fireEvent.click(li('a').querySelector('[data-testid="row-action-more"]')!);
		expect(screen.queryByRole('menuitem', { name: 'Release pod' })).toBeNull();
	});
});

// IMM-3683, IMM-3736: an idle session whose sub-agents run keeps its own pip, inside the halo with the count.
describe('working sub-agents in the sessions list (IMM-3683, IMM-3736)', () => {
	const sub = (id: string, state: 'running' | 'waiting' | 'done', waiting = false) => ({ id, parent_id: 'a', name: id, model: 'm', state, state_since: '2026-12-29T00:00:00Z', waiting, detail: '' });
	const pip = (id: string) => li(id).querySelector('[data-testid="session-pip"]')!;

	it('keeps the own pip, shows the halo with the count, and drops it when the last child ends', async () => {
		const idle = { ...sessionRow({ id: 'a', status: 'idle', state: 'idle', sub_agents: [sub('x', 'running'), sub('y', 'running'), sub('z', 'done')] }), harness_live: true };
		const view = render(SessionsList, props([idle]));
		expect(pip('a').getAttribute('data-state')).toBe('idle');
		expect(pip('a').getAttribute('data-pod')).toBe('ready');
		expect(pip('a').querySelector('[data-testid="pip-halo-count"]')!.textContent).toBe('2');
		expect(pip('a').querySelector('[data-testid="pip-halo"]')).not.toBeNull();
		expect(pip('a').getAttribute('aria-label')).toBe('Idle, 2 sub-agents working');
		await view.rerender(props([{ ...idle, sub_agents: [sub('x', 'done')] }]));
		expect(li('a').dataset.state).toBe('idle');
		expect(pip('a').querySelector('[data-testid="pip-halo"]')).toBeNull();
	});

	it('a working parent shows the H inside the halo', () => {
		render(SessionsList, props([sessionRow({ id: 'a', status: 'running', state: 'running', sub_agents: [sub('x', 'running')] })]));
		expect(pip('a').getAttribute('data-state')).toBe('working');
		expect(pip('a').querySelector('.huddle-turn')).not.toBeNull();
		expect(pip('a').getAttribute('aria-label')).toBe('Working, 1 sub-agent working');
	});

	it('a child waiting for a person makes the row needs-input with no halo', () => {
		render(SessionsList, props([sessionRow({ id: 'a', status: 'idle', state: 'idle', sub_agents: [sub('x', 'running'), sub('y', 'waiting', true)] })]));
		expect(li('a').dataset.state).toBe('needs-input');
		expect(pip('a').querySelector('[data-testid="pip-halo"]')).toBeNull();
	});
});

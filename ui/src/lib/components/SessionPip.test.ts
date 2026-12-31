import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';
import { readFileSync } from 'node:fs';

const api = vi.hoisted(() => ({ releaseSessionPod: vi.fn(), listAdminPods: vi.fn(), stopSession: vi.fn() }));
vi.mock('$lib/api', async (orig) => ({ ...(await orig<typeof import('$lib/api')>()), ...api, createApiClient: () => ({}) }));

import SessionPip from './SessionPip.svelte';
import SessionsList from './SessionsList.svelte';
import AdminPods from './AdminPods.svelte';
import SessionTitle from './sessions/SessionTitle.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import type { AdminPod } from '$lib/api';
import { SESSION_STATE_LABELS, type SessionState } from '$lib/sessions';
import { sessionRow } from '$lib/testing/sessionFixtures';

// IMM-3736: the status halo. The inner pip is the session's own state; a halo with the count says sub-agents work.
afterEach(cleanup);
const pip = () => screen.getByTestId('session-pip');
const halo = () => screen.queryByTestId('pip-halo');

const OWN: { state: SessionState; pod: 'ready' | 'asleep' | ''; text: string }[] = [
	{ state: 'working', pod: '', text: 'Working' },
	{ state: 'starting', pod: '', text: 'Starting' },
	{ state: 'idle', pod: 'ready', text: 'Idle' },
	{ state: 'idle', pod: 'asleep', text: 'Idle' },
	{ state: 'unread', pod: '', text: SESSION_STATE_LABELS.unread },
	{ state: 'stopped', pod: '', text: 'Stopped' },
	{ state: 'failed', pod: '', text: 'Failed' }
];

describe('SessionPip halo (IMM-3736)', () => {
	for (const own of OWN) {
		const ends = own.state === 'stopped' || own.state === 'failed';
		it(`${own.state}${own.pod ? ` (${own.pod})` : ''}: no halo at 0, ${ends ? 'none for an ended session' : 'a halo with the count at 2'}`, () => {
			const view = render(SessionPip, { ...own, subs: 0 });
			expect(halo()).toBeNull();
			expect(pip().dataset.state).toBe(own.state);
			expect(pip().getAttribute('aria-label')).toContain(own.text);
			expect(pip().getAttribute('aria-label')).not.toContain('sub-agent');
			view.unmount();
			render(SessionPip, { ...own, subs: 2 });
			expect(pip().dataset.state).toBe(own.state);
			expect(pip().dataset.pod).toBe(own.pod || undefined);
			if (ends) {
				expect(halo()).toBeNull();
				return;
			}
			expect(halo()).not.toBeNull();
			expect(screen.getByTestId('pip-halo-count').textContent).toBe('2');
			expect(pip().getAttribute('aria-label')).toBe(`${own.text}, 2 sub-agents working`);
			// Only a working or starting own state draws the H, in or out of the halo.
			expect(!!pip().querySelector('.huddle-turn')).toBe(own.state === 'working' || own.state === 'starting');
		});
	}

	it('names one sub-agent in the singular and both states in words', () => {
		render(SessionPip, { state: 'idle', pod: 'ready', subs: 1, text: 'Idle' });
		expect(pip().getAttribute('aria-label')).toBe('Idle, 1 sub-agent working');
		expect(pip().getAttribute('title')).toBe('Idle, 1 sub-agent working');
	});

	it('a waiting sub-agent shows the needs-input pip with no halo, which wins', () => {
		render(SessionPip, { state: 'needs-input', subs: 3, text: 'Needs input' });
		expect(pip().dataset.state).toBe('needs-input');
		expect(halo()).toBeNull();
		expect(pip().getAttribute('aria-label')).toBe('Needs input');
	});

	it('without a halo the label keeps the pod words', () => {
		render(SessionPip, { state: 'idle', pod: 'asleep', text: 'Idle' });
		expect(pip().getAttribute('aria-label')).toBe('Idle: Idle, no pod; the next message starts it');
	});

	it('the halo turns, and does not under prefers-reduced-motion', () => {
		const src = readFileSync('src/lib/components/SessionPip.svelte', 'utf8');
		expect(src).toMatch(/\.halo \{[^}]*animation: halo-turn [\d.]+s linear infinite/);
		expect(src).toMatch(/@media \(prefers-reduced-motion: reduce\) \{\s*\.halo \{\s*animation: none;/);
		expect(src).toContain('var(--pip-sub)');
		expect(src).not.toMatch(/\.pip\s*\{[^}]*(width|margin)[^}]*1\.\d/); // the pip's own footprint is unchanged
	});
});

describe('the same pip on all three surfaces (IMM-3736)', () => {
	const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
	const sub = (id: string) => ({ id, parent_id: 'a', name: id, model: 'm', state: 'running' as const, state_since: '2026-12-29T00:00:00Z', waiting: false, detail: '' });
	const pod = (name: string, state: AdminPod['state'], extra: Partial<AdminPod> = {}): AdminPod => ({
		name,
		sessionId: `s-${name}`,
		sessionName: name,
		organizationId: 'o',
		organizationName: 'O',
		organizationSlug: 'o',
		projectId: 'p',
		projectName: 'P',
		owner: 'u',
		ownerName: 'U',
		state,
		lastActivityAt: new Date().toISOString(),
		node: 'n',
		memoryRequestBytes: 1,
		podCreatedAt: new Date().toISOString(),
		parentSessionId: '',
		parentSessionName: '',
		parentProjectId: '',
		...extra
	});
	const list = (row: ReturnType<typeof sessionRow>) => {
		render(SessionsList, { controller, rows: [row], loaded: true, invites: [], onjoined: () => {}, canStop: () => true, onchanged: () => {} });
		const html = document.querySelector('li[data-id="a"] [data-testid="session-pip"]')!.outerHTML;
		cleanup();
		return html;
	};
	const admin = async (pods: AdminPod[]) => {
		api.listAdminPods.mockResolvedValue({ listed: true, pods, totals: { pods: pods.length, memoryRequestBytes: 0 }, asOf: new Date().toISOString() });
		render(AdminPods);
		await screen.findByTestId('pods-total');
		const html = document.querySelector('li[data-pod="p"] [data-testid="session-pip"]')!.outerHTML;
		cleanup();
		return html;
	};
	const header = (props: Record<string, unknown>) => {
		render(SessionTitle, { title: 'T', save: vi.fn(), ...props });
		const html = pip().outerHTML;
		cleanup();
		return html;
	};

	it('idle with a live pod and 2 sub-agents working: Ready inside the halo', async () => {
		const a = list({ ...sessionRow({ id: 'a', status: 'idle', state: 'idle', sub_agents: [sub('x'), sub('y')] }), harness_live: true });
		const b = await admin([pod('p', 'idle'), pod('k1', 'running', { parentSessionId: 's-p' }), pod('k2', 'running', { parentSessionId: 's-p' })]);
		const c = header({ pod: 'ready', ownState: 'idle', subAgents: 2 });
		expect(a).toContain('data-halo');
		expect(b).toBe(a);
		expect(c).toBe(a);
	});

	it('working with 2 sub-agents working: the H inside the halo', async () => {
		const a = list(sessionRow({ id: 'a', status: 'running', state: 'running', sub_agents: [sub('x'), sub('y')] }));
		const b = await admin([pod('p', 'running'), pod('k1', 'running', { parentSessionId: 's-p' }), pod('k2', 'running', { parentSessionId: 's-p' })]);
		const c = header({ ownState: 'working', subAgents: 2 });
		expect(a).toContain('huddle-turn');
		expect(a).toContain('data-halo');
		expect(b).toBe(a);
		expect(c).toBe(a);
	});

	it('idle with no sub-agents: Ready, no halo', async () => {
		const a = list({ ...sessionRow({ id: 'a', status: 'idle', state: 'idle' }), harness_live: true });
		const b = await admin([pod('p', 'idle')]);
		const c = header({ pod: 'ready', ownState: 'idle' });
		expect(a).not.toContain('data-halo');
		expect(b).toBe(a);
		expect(c).toBe(a);
	});
});

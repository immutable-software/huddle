import pageSrc from './+page.svelte?raw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { goto } from '$app/navigation';
import { fakeRoute } from '$lib/testing/fakePage.svelte';
import { sessionRow as row } from '$lib/testing/sessionFixtures';
import { inv } from '$lib/testing/invitationFixtures';
import type { Session, SessionDetail, Me, Project } from '$lib/api';

import { ApiError } from '$lib/api';

const api = vi.hoisted(() => ({
	getMe: vi.fn(),
	signOut: vi.fn(),
	listOrganizations: vi.fn(),
	ensurePersonalOrganization: vi.fn(),
	listActivity: vi.fn(),
	getActivityCounts: vi.fn(),
	listProjects: vi.fn(),
	getSession: vi.fn(),
	listSessionEvents: vi.fn(),
	listSessionPage: vi.fn(),
	listProjectProviders: vi.fn(),
	createOrganizationProvider: vi.fn(),
	listProjectImages: vi.fn(),
	createSession: vi.fn(),
	stopSession: vi.fn(),
	markSessionRead: vi.fn(),
	getMySettings: vi.fn(),
	listUsers: vi.fn(),
	listProjectFiles: vi.fn(),
	listParticipants: vi.fn(),
	listProjectMembers: vi.fn(),
	listSessionInvitations: vi.fn(),
	// The open session's queued requests: an unmocked call made a real fetch to localhost:3000 (a refused or 404 request
	// whose abort at teardown printed AbortError, and whose latency made the run depend on the machine).
	listRequests: vi.fn()
}));
vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));
vi.mock('$app/navigation', async () => {
	const { fakeRoute } = await import('$lib/testing/fakePage.svelte');
	return { goto: vi.fn((to: string, opts?: { replaceState?: boolean }) => fakeRoute.goto(to, opts)) };
});
vi.mock('$lib/api', async (importOriginal) => ({ ...(await importOriginal<typeof import('$lib/api')>()), ...api }));

import Harness from '$lib/testing/DashboardHarness.svelte';
import { orgSelection } from '$lib/orgSelection.svelte';
import { orgFilter } from '$lib/orgFilter.svelte';
import { newSessionAsk } from '$lib/sessionsStore.svelte';
import { NARROW_QUERY } from '$lib/narrow.svelte';
import { shell } from '$lib/shell.svelte';
import { sessionViewOptions } from '$lib/sessionViewOptions.svelte';
import { sessionSort } from '$lib/sessionSortState.svelte';

const A = '11111111-1111-4111-8111-111111111111';
const B = '22222222-2222-4222-8222-222222222222';
const C = '33333333-3333-4333-8333-333333333333';
const D = '44444444-4444-4444-8444-444444444444';

const me: Me = {
	id: 'u-1',
	name: 'Andrew',
	email: 'a@example.com',
	avatar: '',
	roles: [{ role: 'Contributor', domain: 'org:o-1' }],
	multiple_organizations: false
} as Me;

const proj = (o: Partial<Project> = {}): Project =>
	({ id: 'p-1', slug: 'web', name: 'Web', organization_id: 'o-1', organization_slug: 'acme', allowed_providers: null, default: null, created_at: '', updated_at: '', ...o }) as Project;

function conv(id: string, o: Partial<Session> = {}): Session {
	return {
		id,
		title: 'Conv ' + id.slice(0, 2),
		created_by: 'u-1',
		harness: 'claude-agent-sdk',
		provider_id: 'prov-1',
		provider_name: 'Anthropic',
		model: 'claude-3-opus',
		project_id: 'p-1',
		status: 'running',
		summary: { end_reason: '', error_count: 0, errors: [], events: 0, final_answer: '', messages: 0, sub_agents: 0, tool_calls: 0, total_time_ms: 0, turns: 0, wall_time_ms: 0 },
		unattended: false,
		created_at: '2026-11-20T10:00:00Z',
		updated_at: '2026-11-20T10:00:00Z',
		...o
	} as Session;
}
const detail = (id: string, o: Partial<Session> = {}): SessionDetail => ({ session: conv(id, o), messages: [], view: null as never });

/** matchMedia as the narrow query answers it (a phone). */
function phone() {
	vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === NARROW_QUERY, addEventListener: () => {}, removeEventListener: () => {} }));
}

/** Make the tab hidden or visible and tell the page. */
function setVisibility(state: 'hidden' | 'visible') {
	Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state });
	document.dispatchEvent(new Event('visibilitychange'));
}

/** The server's per-state counts for the rows() fixture (IMM-2947): every state, as the SQL and the live view would count them. */
const COUNTS = { running: 1, queued: 0, idle: 1, waiting: 1, attention: 1, lost: 0, stopping: 0, failed: 1, interrupted: 0, stopped: 4 };

const anthropic = { id: 'prov-1', name: 'Anthropic', accepts_temperature: false, models: ['claude-3-opus'] };

beforeEach(() => {
	newSessionAsk.pending = false;
	vi.clearAllMocks();
	localStorage.clear();
	sessionSort.reset();
	sessionViewOptions.reset();
	orgSelection.clear();
	orgFilter.reset();
	fakeRoute.reset('https://huddle.test/?new=1');
	api.getMe.mockResolvedValue(me);
	api.listOrganizations.mockResolvedValue([{ id: 'o-1', slug: 'acme', name: 'Acme' }]);
	// Refused (403): these tests are about a user with a team organization, not the first run (IMM-2737).
	api.ensurePersonalOrganization.mockReset().mockRejectedValue(new ApiError(403));
	api.listProjects.mockResolvedValue([proj()]);
	api.listActivity.mockResolvedValue([]);
	api.getActivityCounts.mockReset().mockResolvedValue(COUNTS);
	api.listSessionInvitations.mockReset().mockResolvedValue([]);
	api.listRequests.mockReset().mockResolvedValue({ requests: [], truncated: false });
	api.getSession.mockImplementation(async (_c: unknown, _p: string, id: string) => detail(id));
	api.listSessionEvents.mockResolvedValue({ events: [], next_after_seq: 0 });
	api.listSessionPage.mockResolvedValue({ sessions: [] });
	api.listProjectProviders.mockResolvedValue({ providers: [anthropic], default: null });
	api.listProjectImages.mockResolvedValue({ images: [{ id: 's', name: 'Stock', description: '', reference: 'r', builtin: true, default: true, allowed_by: '', allowed_at: '' }], default_image_id: 's' });
	api.createSession.mockResolvedValue(conv(D));
	api.stopSession.mockResolvedValue(detail(A, { status: 'stopped' }));
	api.markSessionRead.mockResolvedValue(0);
	api.getMySettings.mockResolvedValue({ display: { messages: true, thoughts: true, tool_uses: true, hooks: true }, updated_at: null });
	api.listUsers.mockResolvedValue([]);
	api.listParticipants.mockResolvedValue({
		participants: [
			{ user_id: 'u-me', role: 'owner', state: 'joined', invited_by: '', invited_at: '2026-11-20T10:00:00Z', joined_at: '2026-11-20T10:00:00Z' },
			{ user_id: 'u-bo', role: 'participant', state: 'joined', invited_by: 'u-me', invited_at: '2026-11-20T10:00:00Z', joined_at: '2026-11-20T10:01:00Z' },
			{ user_id: 'u-cy', role: 'participant', state: 'invited', invited_by: 'u-me', invited_at: '2026-11-20T10:00:00Z', joined_at: null }
		],
		you: { state: 'joined', can_invite: true, can_manage: true }
	});
	api.listProjectMembers.mockResolvedValue(['u-me', 'u-bo', 'u-cy', 'u-di']);
	api.listProjectFiles.mockResolvedValue({ path: '', truncated: false, entries: [{ name: 'notes.md', kind: 'file', size: 4, mod_time: '2026-11-19T10:00:00Z' }, { name: 'docs', kind: 'dir', size: 0, mod_time: '2026-11-19T10:00:00Z' }] });
});
afterEach(() => {
	cleanup();
	orgSelection.clear();
	setVisibility('visible');
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

const fourRows = () => [
	row({ id: A, title: 'Idle one', status: 'idle', state: 'idle', updated_at: '2026-11-20T10:09:00Z' }),
	row({ id: B, title: 'Working one', updated_at: '2026-11-20T10:08:00Z' }),
	row({ id: C, title: 'Needs one', state: 'waiting', waiting: true, updated_at: '2026-11-20T10:01:00Z' }),
	row({ id: D, title: 'Unread one', status: 'idle', state: 'idle', unread: true, updated_at: '2026-11-20T10:02:00Z' })
];

/** The sessions list in the left pane (IMM-2939): always there, so "opening" it is finding it. */
const openPopout = async () => screen.findByRole('complementary', { name: 'Sessions' });
const ready = async () => {
	const pane = await openPopout();
	await waitFor(() => expect(within(pane).queryByText('Loading sessions…')).toBeNull());
	return pane;
};
const titles = () => Array.from(document.querySelectorAll('[data-testid="left-pane"] li[data-id] .name')).map((t) => t.textContent);



const sessionOf = (id: string) => row({ id, title: 'Fix login', status: 'running', state: 'running', model: 'claude-3-opus' });

// IMM-3104: one row above a phone's stream, with or without child sessions.
describe('a phone session has one top row (IMM-3104)', () => {
	async function open(kids: { id: string; name: string; status: string }[] = []) {
		api.listActivity.mockResolvedValue([sessionOf(A)]);
		api.getSession.mockImplementation(async (_c: unknown, _p: string, id: string) => ({ ...detail(id), session: { ...conv(id), dispatched_children: kids } }));
		fakeRoute.reset(`https://huddle.test/?session=${A}`);
		render(Harness);
		await screen.findByTestId('session-bar');
	}

	it('merges the app header and the view tabs, with no page bar, tab row or toolbar', async () => {
		phone();
		await open([{ id: 'k1', name: 'coder', status: 'running' }]);
		expect(document.querySelectorAll('[data-testid="phone-bar"]')).toHaveLength(1);
		expect(document.querySelector('header.topbar')).toBeNull();
		const bar = screen.getByTestId('phone-bar');
		expect(within(bar).getByRole('button', { name: 'Back to sessions' })).toBeTruthy();
		expect(within(bar).getByTestId('back-icon')).toBeTruthy();
		expect(within(bar).getByTestId('bar-title')).toBeTruthy();
		// IMM-3358: the stream, Files and More at the right, and no New; the rest is in More.
		expect(within(bar).queryByRole('button', { name: 'New' })).toBeNull();
		expect(within(bar).getByRole('link', { name: 'Stream' })).toBeTruthy();
		expect(within(bar).getByRole('link', { name: 'Files' })).toBeTruthy();
		expect(within(bar).getByRole('button', { name: 'More' })).toBeTruthy();
		expect(within(bar).queryByTestId('agent-switcher')).toBeNull();
		expect(within(bar).queryByTestId('people-menu')).toBeNull();
		expect(screen.queryByTestId('agent-tabs')).toBeNull();
		expect(screen.queryByTestId('status-row')).toBeNull();
		await waitFor(() => expect(screen.getAllByTestId('composer')).toHaveLength(1));
	});

	it('is the same without child sessions', async () => {
		phone();
		await open();
		expect(document.querySelector('header.topbar')).toBeNull();
		expect(screen.queryByTestId('agent-tabs')).toBeNull();
		expect(screen.queryByTestId('status-row')).toBeNull();
	});

	it('keeps the page bar, the tab row and the composer row on a desktop (IMM-3360)', async () => {
		api.listActivity.mockResolvedValue([sessionOf(A)]);
		fakeRoute.reset(`https://huddle.test/?session=${A}`);
		render(Harness);
		await screen.findByTestId('bar-actions');
		expect(document.querySelector('header.topbar')).toBeTruthy();
		expect(screen.queryByTestId('session-bar')).toBeNull();
		await screen.findByTestId('composer-row-tools');
		expect(screen.queryByTestId('status-row')).toBeNull();
	});
});

// IMM-3313: the chip row under the bar, and the bar's actions, on a phone and a desktop.
describe('the session view chip row and bar actions (IMM-3313)', () => {
	const withChips = (id: string) => ({
		...detail(id),
		session: { ...conv(id), branch: 'fix/avatar-upload-with-a-very-long-name', pull_request: { number: 233, url: 'https://github.com/acme/web/pull/233', repository: 'acme/web', state: 'open' }, linked_issue: { key: 'IMM-1234', url: 'https://linear.app/x/issue/IMM-1234' } }
	});
	async function open(session: (id: string) => unknown, labels?: { name: string; color?: string }[]) {
		api.listActivity.mockResolvedValue([{ ...sessionOf(A), labels }]);
		api.getSession.mockImplementation(async (_c: unknown, _p: string, id: string) => session(id));
		fakeRoute.reset(`https://huddle.test/?session=${A}`);
		render(Harness);
		await screen.findByTestId('bar-actions');
		await waitFor(() => expect(screen.getAllByTestId('composer')).toHaveLength(1));
	}

	for (const mode of ['phone', 'desktop'] as const) {
		it(`shows the PR, issue and labels pips under the bar on a ${mode}`, async () => {
			if (mode === 'phone') phone();
			await open(withChips, [{ name: 'bug', color: 'red' }]);
			const row = await screen.findByTestId('session-chips');
			expect(Array.from(row.children).map((c) => (c as HTMLElement).dataset.kind)).toEqual(['pr', 'issue', 'label']);
			expect(within(row).getByTestId('pr-chip').textContent).toContain('233');
			expect(within(row).getByTestId('issue-chip').textContent).toBe('IMM-1234');
			// The branch pip is for a branch with no pull request yet (IMM-3358).
			expect(within(row).queryByTestId('session-branch')).toBeNull();
			expect(within(row).getByTestId('label-chip').textContent).toBe('bug');
			// Below the bar, above the stream.
			await waitFor(() => expect(screen.getAllByTestId('composer')).toHaveLength(1));
		});

		it(`shows no chip row on a ${mode} when the session has none`, async () => {
			if (mode === 'phone') phone();
			await open(detail);
			await waitFor(() => expect(screen.getAllByTestId('composer')).toHaveLength(1));
			expect(screen.queryByTestId('session-chips')).toBeNull();
		});
	}

	it('the desktop header has the same three buttons and no Back button (IMM-3358)', async () => {
		await open(withChips);
		const bar = document.querySelector('header.topbar') as HTMLElement;
		const actions = within(bar).getByTestId('bar-actions');
		expect(Array.from(actions.querySelectorAll('a, button')).map((e) => e.getAttribute('aria-label'))).toEqual(['Stream', 'Files', 'More']);
		expect(screen.queryByTestId('back-icon')).toBeNull();
		expect(screen.queryByRole('button', { name: 'Back to sessions' })).toBeNull();
		expect(within(bar).queryByRole('button', { name: 'New' })).toBeNull();
	});

	it('Files switches to the Files tab and the stream back to the chat', async () => {
		phone();
		await open(detail);
		const bar = screen.getByTestId('session-bar');
		expect(within(bar).getByRole('link', { name: 'Files' }).getAttribute('href')).toBe(`/?session=${A}&tab=files`);
		expect(within(bar).getByRole('link', { name: 'Stream' }).getAttribute('href')).toBe(`/?session=${A}`);
	});

	it('More opens the menu with Participants and Copy link', async () => {
		phone();
		await open(detail);
		const bar = screen.getByTestId('session-bar');
		await fireEvent.click(within(bar).getByRole('button', { name: 'More' }));
		expect(within(bar).getByRole('menuitem', { name: /^Participants/ })).toBeTruthy();
		expect(within(bar).getByRole('menuitem', { name: 'Copy link' })).toBeTruthy();
	});

	it('has no overflowing rule: the name is cut, the actions keep their width', () => {
		const src = pageSrc;
		expect(src).toMatch(/\.bar-title \{[^}]*min-width: 0/);
		expect(src).toMatch(/\.bar-title :global\(\.title\) \{[^}]*text-overflow: ellipsis/);
	});
});

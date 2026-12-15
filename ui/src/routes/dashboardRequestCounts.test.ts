import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/svelte';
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
	// The open session's queued requests: an unmocked call made a real fetch to localhost:3000 (a refused or 404 request
	// whose abort at teardown printed AbortError, and whose latency made the run depend on the machine).
	listRequests: vi.fn()
}));
vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));
vi.mock('$app/navigation', async () => {
	const { fakeRoute } = await import('$lib/testing/fakePage.svelte');
	return { goto: vi.fn((to: string, opts?: { replaceState?: boolean }) => fakeRoute.goto(to, opts)) };
});
// The Files tab's volume list (IMM-3315) is not under test: none, so no call goes through fetch.
vi.mock('$lib/api/storage', async (importOriginal) => ({ ...(await importOriginal<typeof import('$lib/api/storage')>()), listFilesVolumes: vi.fn().mockResolvedValue([]) }));
vi.mock('$lib/api', async (importOriginal) => ({ ...(await importOriginal<typeof import('$lib/api')>()), ...api }));
const runs = vi.hoisted(() => ({ list: vi.fn(), get: vi.fn() }));
vi.mock('$lib/api/workflowRuns', async (importOriginal) => {
	const actual = await importOriginal<typeof import('$lib/api/workflowRuns')>();
	return {
		...actual,
		listOrganizationWorkflowRuns: runs.list,
		workflowRunsRegistry: vi.fn(() => ({ ...actual.workflowRunsRegistry('p-1'), get: runs.get }))
	};
});

import Harness from '$lib/testing/DashboardHarness.svelte';
import { orgSelection } from '$lib/orgSelection.svelte';
import { orgFilter } from '$lib/orgFilter.svelte';
import { newSessionAsk } from '$lib/sessionsStore.svelte';
import { NARROW_QUERY } from '$lib/narrow.svelte';
import { sessionViewOptions } from '$lib/sessionViewOptions.svelte';
import { sessionSort } from '$lib/sessionSortState.svelte';
import { setSharedListingFeed } from '$lib/listingFeed';
import { tickFeed } from '$lib/testing/tickFeed';

// IMM-3388: the requests Home makes with a session's Files tab open, counted as the fetch calls and EventSources it
// makes over simulated time, with the real listing feed. The activity and invitation reads are not mocked: they run
// through the API client against a stubbed fetch, so two identical reads in flight show as the one request they share.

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

const RUN = 'r-1';
const orgRun = {
	run_id: RUN,
	project_id: 'p-1',
	project_slug: 'web',
	workflow_id: 'w-1',
	workflow_name: 'Issue flow',
	state: 'running',
	step_name: 'Build',
	step_status: 'running',
	started_at: '2026-11-20T10:00:00Z',
	last_activity_at: '2026-11-20T10:30:00Z',
	pinned: false,
	hidden: false,
	archived: false
};
const runDetail = {
	id: RUN,
	project_id: 'p-1',
	workflow_id: 'w-1',
	workflow_name: 'Issue flow',
	status: 'running',
	inputs: {},
	snapshot: { steps: [], links: [] },
	steps: [{ id: 'e1', seq: 0, step_name: 'Build', status: 'running', session_id: A, created_at: '2026-11-20T10:00:00Z' }],
	created_at: '2026-11-20T10:00:00Z'
};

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
	api.getActivityCounts.mockReset().mockResolvedValue(COUNTS);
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
	runs.list.mockReset().mockResolvedValue({ runs: [orgRun] });
	runs.get.mockReset().mockResolvedValue(runDetail);
	api.listProjectFiles.mockResolvedValue({ path: '', truncated: false, entries: [{ name: 'notes.md', kind: 'file', size: 4, mod_time: '2026-11-19T10:00:00Z' }, { name: 'docs', kind: 'dir', size: 0, mod_time: '2026-11-19T10:00:00Z' }] });
});
afterEach(() => {
	cleanup();
	orgSelection.clear();
	setVisibility('visible');
	vi.useRealTimers();
	vi.unstubAllGlobals();
});

/** An EventSource the test drives: the listing stream sends its first `listing` event at once, as the server does. */
const sources: ProbeSource[] = [];
class ProbeSource {
	readyState = 0;
	private ls = new Map<string, ((e: Event) => void)[]>();
	constructor(public url: string) {
		sources.push(this);
		setTimeout(() => this.listing('structure'), 5);
	}
	get isListing() {
		return this.url.includes('/listing/stream');
	}
	addEventListener(t: string, f: (e: Event) => void) {
		this.ls.set(t, [...(this.ls.get(t) ?? []), f]);
	}
	removeEventListener() {}
	close() {
		this.readyState = 2;
	}
	listing(reason: 'structure' | 'events') {
		if (this.readyState === 2 || !this.isListing) return;
		this.readyState = 1;
		for (const f of this.ls.get('listing') ?? []) f(Object.assign(new Event('listing'), { data: JSON.stringify({ reason }) }));
	}
}

/** Every fetch the page makes, by path; the activity and invitation reads answer, anything else is a 404. */
const fetched: string[] = [];
const sessionRows = () => [row({ id: A, title: 'Idle one', status: 'idle', state: 'idle', updated_at: '2026-11-20T10:09:00Z' })];
function stubFetch() {
	vi.stubGlobal('fetch', async (input: Request | string) => {
		const url = new URL(typeof input === 'string' ? input : input.url, 'http://localhost');
		fetched.push(url.pathname + url.search);
		const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
		if (url.pathname === '/api/v1/activity') return json({ sessions: url.searchParams.get('status')?.includes('running') ? sessionRows() : [] });
		if (url.pathname === '/api/v1/session-invitations') return json({ invitations: [] });
		return json({ title: 'Not Found', status: 404 }, 404);
	});
}

const count = (path: string) => fetched.filter((u) => u.startsWith(path + '?') || u === path).length;
const activity = () => count('/api/v1/activity');
const invitations = () => count('/api/v1/session-invitations');
const listingStreams = () => sources.filter((s) => s.isListing).length;

async function openFilesTab() {
	vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === NARROW_QUERY, addEventListener: () => {}, removeEventListener: () => {} }));
	vi.stubGlobal('EventSource', ProbeSource);
	stubFetch();
	setSharedListingFeed(null);
	vi.useFakeTimers({ shouldAdvanceTime: true });
	fakeRoute.reset(`https://huddle.test/?session=${A}&tab=files`);
	render(Harness);
	// Settle: the first reads, the stream's first event and what it reads.
	await vi.advanceTimersByTimeAsync(10_000);
}

describe('Home with a session Files tab open makes no request loop (IMM-3388)', () => {
	beforeEach(() => {
		sources.length = 0;
		fetched.length = 0;
	});
	afterEach(() => {
		setSharedListingFeed(tickFeed);
	});

	it('with nothing changing makes no periodic request and keeps one listing stream', async () => {
		await openFilesTab();
		const settled = { activity: activity(), invitations: invitations(), files: api.listProjectFiles.mock.calls.length, read: api.markSessionRead.mock.calls.length };
		await vi.advanceTimersByTimeAsync(120_000);
		const after = { activity: activity() - settled.activity, invitations: invitations() - settled.invitations, files: api.listProjectFiles.mock.calls.length - settled.files, read: api.markSessionRead.mock.calls.length - settled.read };
		process.stderr.write(`IMM-3388 idle: settled ${JSON.stringify(settled)}, next 120 s ${JSON.stringify(after)}, listing streams ${listingStreams()}\n`);
		expect(after).toEqual({ activity: 0, invitations: 0, files: 0, read: 0 });
		expect(listingStreams()).toBe(1);
		// The Files tab read its folder once, and the identical list reads of the two lists were shared.
		expect(settled.files).toBe(1);
	});

	it('one listing event reads each list once, and the Files tab not at all', async () => {
		await openFilesTab();
		const stream = sources.filter((s) => s.isListing).at(-1)!;
		const files = api.listProjectFiles.mock.calls.length;

		let a = activity();
		let i = invitations();
		stream.listing('events');
		await vi.advanceTimersByTimeAsync(5_000);
		const events = { activity: activity() - a, invitations: invitations() - i };

		a = activity();
		i = invitations();
		const before = fetched.length;
		stream.listing('structure');
		await vi.advanceTimersByTimeAsync(5_000);
		const structure = { activity: activity() - a, invitations: invitations() - i };
		const reads = fetched.slice(before).filter((u) => u.startsWith('/api/v1/activity'));
		process.stderr.write(`IMM-3388 per event: events ${JSON.stringify(events)}, structure ${JSON.stringify(structure)}, files ${api.listProjectFiles.mock.calls.length - files}\n`);

		// An events signal: at most one activity fetch (the open sessions); it cannot change an invitation.
		expect(events.activity).toBeLessThanOrEqual(1);
		expect(events.invitations).toBe(0);
		// A structure signal: each distinct query once, however many lists ask it: the open sessions (shared by the two
		// lists), the failed ones of the shared list, and the side pane's own first page of failed ones.
		expect(new Set(reads).size).toBe(reads.length);
		expect(structure.activity).toBeLessThanOrEqual(3);
		expect(structure.invitations).toBe(1);
		expect(api.listProjectFiles.mock.calls.length - files).toBe(0);
	});
});

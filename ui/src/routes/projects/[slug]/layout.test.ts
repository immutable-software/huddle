import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, cleanup, waitFor, within, fireEvent } from '@testing-library/svelte';
import Layout from './+layout.svelte';
import layoutSource from './+layout.svelte?raw';
import SessionsPage from './sessions/+page.svelte';
import FilesPage from './files/+page.svelte';
import WorkflowsPage from './workflows/+page.svelte';
import LayoutHost from '$lib/testing/ProjectLayoutHost.svelte';
import type { Component } from 'svelte';
import { narrow } from '$lib/narrow.svelte';
import { barTitle } from '$lib/barTitle.svelte';
import { leftPane } from '$lib/leftPane.svelte';
import { ApiError, createSession, getMe, getProject, listProjectFiles, listProjects, listSessionPage, projectAccess, type Me, type Organization, type Project, type Session } from '$lib/api';
import { goto } from '$app/navigation';
import Marker from '$lib/testing/Marker.svelte';
import { orgSelection } from '$lib/orgSelection.svelte';

const route = vi.hoisted(() => ({ params: { slug: 'research' } as Record<string, string>, url: new URL('https://huddle.test/projects/research/sessions') }));
vi.mock('$app/state', () => ({ page: route }));
vi.mock('$app/navigation', () => ({ goto: vi.fn(async () => {}), beforeNavigate: vi.fn() }));
vi.mock('$lib/api', async (importOriginal) => ({
	...((await importOriginal()) as Record<string, unknown>),
	// IMM-3242: the real projectAccess unless a test narrows it.
	projectAccess: vi.fn(((await importOriginal()) as typeof import('$lib/api')).projectAccess),
	getMe: vi.fn(),
	getProject: vi.fn(),
	listProjects: vi.fn(),
	listProjectFiles: vi.fn(),
	listSessionPage: vi.fn(),
	createSession: vi.fn()
}));

vi.mock('$lib/api/workflowRuns', async (importOriginal) => ({
	...((await importOriginal()) as Record<string, unknown>),
	workflowRunsRegistry: vi.fn(() => ({ workflows: vi.fn(async () => [{ id: 'w-1', name: 'Issue flow', inputs: [] }]), page: vi.fn(async () => ({ runs: [], nextBefore: undefined })), get: vi.fn() }))
}));

const org = (slug: string, id: string): Organization => ({ id, slug, name: slug, created_at: '', updated_at: '' }) as Organization;
const defaultOrg = org('default', 'o-default');
const acme = org('acme', 'o-acme');
const project = (id: string, slug: string, name: string, o: Organization): Project =>
	({ id, slug, name, organization_id: o.id, organization_slug: o.slug }) as Project;
const mine = project('11111111-1111-4111-8111-111111111111', 'research', 'Research', defaultOrg);
const theirs = project('22222222-2222-4222-8222-222222222222', 'research', 'Acme research', acme);
const acmeOnly = project('33333333-3333-4333-8333-333333333333', 'ops', 'Ops', acme);
const as = (role: string, domain: string): Me => ({ id: 'u', roles: [{ role, domain }] }) as unknown as Me;

const at = (slug: string, search = '', section = 'sessions') => {
	route.params = { slug };
	route.url = new URL(`https://huddle.test/projects/${slug}/${section}${search}`);
};
const open = (page: Component = SessionsPage) => render(LayoutHost, { layout: Layout as never, page });

beforeEach(() => {
	cleanup();
	narrow.current = false;
	barTitle.clear();
	localStorage.clear();
	leftPane.clear();
	orgSelection.clear();
	orgSelection.load('u', [defaultOrg, acme]);
	orgSelection.select(defaultOrg.id);
	vi.mocked(goto).mockReset();
	vi.mocked(getMe).mockReset().mockResolvedValue(as('Contributor', mine.id));
	vi.mocked(getProject).mockReset();
	vi.mocked(listProjects).mockReset().mockResolvedValue([theirs, mine, acmeOnly]);
	vi.mocked(listProjectFiles).mockReset().mockResolvedValue({ path: '', truncated: false, entries: [{ name: 'docs', kind: 'dir', size: 0, mod_time: '2026-11-19T10:00:00Z' }] });
	vi.mocked(createSession).mockReset();
	vi.mocked(listSessionPage).mockReset().mockResolvedValue({ sessions: [{ id: 's1', status: 'idle', title: 'Alpha', project_id: mine.id, updated_at: new Date().toISOString() } as Session] });
	at('research');
});
afterEach(cleanup);
/** The project's name in its side menu, the one loaded-page signal now that the page shows its own name (IMM-3311). */
const menuTitle = (name: string, options?: { timeout: number }) => screen.findByText(name, { selector: '.title' }, options);

describe('slug resolution (IMM-2779, IMM-3310)', () => {
	it('opens the selected organization\'s project when another organization has the same slug', async () => {
		open();
		expect(await screen.findByText('Research', { selector: '.title' })).toBeTruthy();
		await waitFor(() => expect(listSessionPage).toHaveBeenCalledWith(undefined, mine.id));
		cleanup();
		orgSelection.select(acme.id);
		open();
		expect(await screen.findByText('Acme research', { selector: '.title' })).toBeTruthy();
		await waitFor(() => expect(listSessionPage).toHaveBeenLastCalledWith(undefined, theirs.id));
	});

	it('switches to the one other organization that has the slug', async () => {
		at('ops');
		open();
		expect(await screen.findByText('Ops', { selector: '.title' })).toBeTruthy();
		expect(orgSelection.selected?.slug).toBe('acme');
	});

	it('does not flip the organization back when the person switches to one without the slug (IMM-2796)', async () => {
		at('ops');
		open();
		expect(await screen.findByText('Ops', { selector: '.title' })).toBeTruthy();
		expect(orgSelection.selected?.slug).toBe('acme');
		vi.mocked(goto).mockClear();
		// The switcher's choice: the default organization has no 'ops'.
		orgSelection.select(defaultOrg.id);
		await waitFor(() => expect(goto).toHaveBeenCalledWith('/projects', { replaceState: true }));
		await new Promise((r) => setTimeout(r, 30));
		expect(orgSelection.selected?.slug).toBe('default');
		expect(screen.queryByText('Ops', { selector: '.title' })).toBeNull();
	});

	it('switches the organization for a link with ?org= without a notice (IMM-2796, IMM-3279)', async () => {
		at('ops', '?org=acme');
		open();
		expect(await screen.findByText('Ops', { selector: '.title' })).toBeTruthy();
		expect(orgSelection.selected?.slug).toBe('acme');
	});

	it('says not found for a slug nobody has, and for one two other organizations share', async () => {
		at('nope');
		open();
		expect((await screen.findByRole('alert')).textContent).toContain('No such project');
		cleanup();
		orgSelection.select(defaultOrg.id);
		vi.mocked(listProjects).mockResolvedValue([theirs, { ...theirs, id: 'x', organization_id: 'o-third', organization_slug: 'third' }]);
		at('research');
		open();
		expect((await screen.findByRole('alert')).textContent).toContain('No such project');
	});

	it('redirects an old project id to the slug in its own organization, selecting it first, keeping the folder and file', async () => {
		vi.mocked(getProject).mockResolvedValue(theirs);
		orgSelection.select(defaultOrg.id);
		let selectedAtGoto = '';
		vi.mocked(goto).mockImplementation(async () => {
			selectedAtGoto = orgSelection.selected?.slug ?? '';
		});
		at(theirs.id, '?path=docs&file=docs%2Fn.md', 'files');
		open();
		await waitFor(() => expect(goto).toHaveBeenCalledWith('/projects/research/files?path=docs&file=docs%2Fn.md&org=acme', { replaceState: true }));
		expect(selectedAtGoto).toBe('acme');
		expect(getProject).toHaveBeenCalledWith(undefined, theirs.id);
	});

	it('replaces an org already on an old id link, and adds one to a bare id', async () => {
		vi.mocked(getProject).mockResolvedValue(mine);
		at(mine.id, '?org=acme', 'files');
		open();
		await waitFor(() => expect(goto).toHaveBeenCalledWith('/projects/research/files?org=default', { replaceState: true }));
		cleanup();
		vi.mocked(goto).mockClear();
		at(mine.id);
		open();
		await waitFor(() => expect(goto).toHaveBeenCalledWith('/projects/research/sessions?org=default', { replaceState: true }));
	});

	it('lets a project whose slug looks like an id win over the id route', async () => {
		vi.mocked(listProjects).mockResolvedValue([project('real-id', '44444444-4444-4444-8444-444444444444', 'Odd slug', defaultOrg)]);
		at('44444444-4444-4444-8444-444444444444');
		open();
		expect(await screen.findByText('Odd slug', { selector: '.title' })).toBeTruthy();
		expect(getProject).not.toHaveBeenCalled();
		expect(goto).not.toHaveBeenCalled();
	});

	it('opens the organization a link names when the slug exists in two, and the selected one without it', async () => {
		orgSelection.select(defaultOrg.id);
		at('research', '?org=acme');
		open();
		expect(await screen.findByText('Acme research', { selector: '.title' })).toBeTruthy();
		expect(orgSelection.selected?.slug).toBe('acme');
		cleanup();
		orgSelection.select(acme.id);
		at('research');
		open();
		expect(await screen.findByText('Acme research', { selector: '.title' })).toBeTruthy();
		cleanup();
		orgSelection.select(defaultOrg.id);
		at('research');
		open();
		expect(await screen.findByText('Research', { selector: '.title' })).toBeTruthy();
	});

	it('ignores an org that is not one of the caller\'s', async () => {
		at('research', '?org=stranger');
		open();
		expect(await screen.findByText('Research', { selector: '.title' })).toBeTruthy();
		expect(orgSelection.selected?.slug).toBe('default');
	});

	it('resolves the slug again when the menu\'s organization changes', async () => {
		at('research');
		open();
		await screen.findByText('Research', { selector: '.title' });
		orgSelection.select(acme.id);
		expect(await screen.findByText('Acme research', { selector: '.title' }, { timeout: 4000 })).toBeTruthy();
	});

	it('does not let the link\'s org override the menu after the person changes it', async () => {
		at('research', '?org=acme');
		open();
		await screen.findByText('Acme research', { selector: '.title' });
		orgSelection.select(defaultOrg.id);
		expect(await screen.findByText('Research', { selector: '.title' }, { timeout: 4000 })).toBeTruthy();
	});

	it('says not found for an old id nobody can see', async () => {
		vi.mocked(getProject).mockRejectedValue(new ApiError(404, 'GET', undefined));
		at(mine.id);
		open();
		expect((await screen.findByRole('alert')).textContent).toContain('No such project');
		expect(goto).not.toHaveBeenCalled();
	});
});

describe('the breadcrumb (IMM-2797, IMM-3311)', () => {
	it('is not on a loaded page: the project side menu is the way back', async () => {
		open();
		await menuTitle('Research');
		expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).toBeNull();
	});

	it('is the one back on a failed load too', async () => {
		vi.mocked(getProject).mockRejectedValue(new ApiError(404, 'GET /x', { type: 'about:blank', status: 404, title: 'Not Found' }));
		vi.mocked(listProjects).mockResolvedValue([]);
		at('nope');
		open();
		const nav = await screen.findByRole('navigation', { name: 'Breadcrumb' });
		expect(within(nav).getByRole('link', { name: 'Projects' }).getAttribute('href')).toBe('/projects');
	});
});

describe('the title in the phone bar (IMM-3066)', () => {
	const renderIt = () => open();
	const inBar = () => within(screen.getByTestId('phone-title'));

	it('registers the name in the bar on a phone and hides the h1, the page name, from sight, not from screen readers', async () => {
		narrow.current = true;
		vi.mocked(getProject).mockResolvedValue(mine);
		renderIt();
		const h1 = await screen.findByRole('heading', { level: 1, name: 'Sessions' });
		expect(inBar().getByTestId('bar-name').textContent).toBe('Research');
		expect(h1.classList.contains('visually-hidden')).toBe(true);
	});

	it('registers nothing on desktop, and the h1 is the page name for screen readers only', async () => {
		narrow.current = false;
		vi.mocked(getProject).mockResolvedValue(mine);
		renderIt();
		const h1 = await screen.findByRole('heading', { level: 1, name: 'Sessions' });
		expect(inBar().queryByTestId('bar-name')).toBeNull();
		expect(barTitle.current).toBeNull();
		expect(h1.classList.contains('visually-hidden')).toBe(true);
	});
});

describe('the Edit project button beside the name in the phone bar (IMM-3067)', () => {
	const renderIt = () => open();
	const inBar = () => within(screen.getByTestId('phone-title'));

	it('on a phone is in the bar after the name, absent from the page body, and opens the editor', async () => {
		narrow.current = true;
		vi.mocked(getMe).mockResolvedValue(as('Organization Manager', mine.id));
		vi.mocked(getProject).mockResolvedValue(mine);
		renderIt();
		await screen.findByRole('heading', { level: 1, name: 'Sessions' });
		const link = await inBar().findByRole('link', { name: 'Edit project' });
		expect(link.getAttribute('href')).toBe('/projects/research/general?org=default');
		const name = inBar().getByTestId('bar-name');
		expect(name.compareDocumentPosition(link) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(screen.getAllByRole('link', { name: 'Edit project' })).toHaveLength(1);
	});

	it('on desktop is nowhere on the page: General is in the side menu (IMM-3311)', async () => {
		narrow.current = false;
		vi.mocked(getMe).mockResolvedValue(as('Organization Manager', mine.id));
		vi.mocked(getProject).mockResolvedValue(mine);
		renderIt();
		await menuTitle('Research');
		expect(screen.queryByRole('link', { name: 'Edit project' })).toBeNull();
		expect(inBar().queryByRole('link', { name: 'Edit project' })).toBeNull();
	});

	it('on a phone is not shown to a caller who may not edit', async () => {
		narrow.current = true;
		vi.mocked(getProject).mockResolvedValue(mine);
		renderIt();
		await screen.findByRole('heading', { level: 1, name: 'Sessions' });
		expect(inBar().getByTestId('bar-name')).toBeTruthy();
		expect(screen.queryByRole('link', { name: 'Edit project' })).toBeNull();
	});
});

describe('no signed-in user (IMM-3078)', () => {
	it('offers sign-in, not a spinner, when /me returned nothing', async () => {
		orgSelection.clear();
		orgSelection.markSignedOut();
		at('research', '?org=default&file=docs%2Fa.md', 'files');
		open();
		await screen.findByText('You are not signed in.');
		expect(screen.getByRole('link', { name: 'Sign in with Google' }).getAttribute('href')).toBe('/auth/google');
		expect(screen.queryByText('Loading the project…')).toBeNull();
		expect(getProject).not.toHaveBeenCalled();
	});

	it('shows an error with Retry, not a spinner, when /me failed', async () => {
		orgSelection.clear();
		orgSelection.markMeFailed();
		open();
		await screen.findByRole('alert');
		expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
		expect(screen.queryByText('Loading the project…')).toBeNull();
	});

	it('remembers the shared link, so sign-in comes back to it', async () => {
		at('research', '?file=docs%2Fa.md', 'files');
		orgSelection.clear();
		orgSelection.markSignedOut();
		open();
		const link = await screen.findByRole('link', { name: 'Sign in with Google' });
		expect(listProjects).not.toHaveBeenCalled();
		link.addEventListener('click', (e) => e.preventDefault());
		link.click();
		expect(JSON.parse(sessionStorage.getItem('huddle.signInReturn') ?? '{}').path).toBe('/projects/research/files?file=docs%2Fa.md');
	});

	it('still waits quietly while it is not known yet who is signed in', async () => {
		orgSelection.clear();
		open();
		expect(screen.getByText('Loading the project…')).toBeTruthy();
		expect(screen.queryByRole('link', { name: 'Sign in with Google' })).toBeNull();
	});
});

describe('the project menu in the left pane (IMM-3310, IMM-2941)', () => {
	it('is the project\'s menu while a page shows, with the open page marked and Back to the owning organization', async () => {
		open();
		await screen.findByText('Research', { selector: '.title' });
		await waitFor(() => expect(leftPane.current?.label).toBe('Project'));
		expect(leftPane.current?.level).toBe('section');
		const menu = await screen.findByRole('navigation', { name: 'Project sections' });
		expect(within(menu).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.textContent)).toEqual(['Sessions']);
		await fireEvent.click(within(menu).getByRole('button', { name: /Back/ }));
		expect(goto).toHaveBeenCalledWith('/orgs/default');
		cleanup();
		expect(leftPane.current).toBeNull();
	});

	it('marks the page the path names', async () => {
		at('research', '', 'files');
		vi.mocked(getMe).mockResolvedValue(as('Organization Admin', 'org:o-default'));
		open(FilesPage);
		const menu = await screen.findByRole('navigation', { name: 'Project sections' });
		await waitFor(() => expect(within(menu).getAllByRole('link').length).toBeGreaterThan(3));
		expect(within(menu).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.textContent)).toEqual(['Files']);
	});
});

describe('the Sessions page (IMM-3310)', () => {
	it('lists the project\'s sessions and reads no files', async () => {
		open();
		await screen.findByRole('region', { name: 'Active sessions' }, { timeout: 4000 });
		expect(listProjectFiles).not.toHaveBeenCalled();
	});
});

describe('the Files page, URL and no session (IMM-2760, IMM-2779, IMM-3310)', () => {
	const asAdmin = () => vi.mocked(getMe).mockResolvedValue(as('Organization Admin', 'org:o-default'));

	it('shows the folders without reading any session', async () => {
		at('research', '', 'files');
		open(FilesPage);
		const list = await screen.findByRole('list', { name: 'Files' }, { timeout: 4000 });
		expect(within(list).getByRole('link', { name: /docs/ }).getAttribute('href')).toBe('/projects/research/files?path=docs&org=default');
		expect(listSessionPage).not.toHaveBeenCalled();
		expect(createSession).not.toHaveBeenCalled();
		expect(listProjectFiles).toHaveBeenCalledWith(expect.anything(), mine.id, '', '');
	});

	it('keeps working for a caller who may not read sessions', async () => {
		vi.mocked(listSessionPage).mockRejectedValue(new ApiError(403, 'GET', undefined));
		at('research', '', 'files');
		open(FilesPage);
		await screen.findByRole('list', { name: 'Files' }, { timeout: 4000 });
		expect(screen.queryByRole('alert')).toBeNull();
	});

	it('says so inside the page when the API refuses the files', async () => {
		vi.mocked(listProjectFiles).mockRejectedValue(new ApiError(403, 'GET', undefined));
		at('research', '', 'files');
		open(FilesPage);
		expect((await screen.findByRole('alert')).textContent).toContain('You do not have access to this project\'s files');
	});

	it('opens a folder from the deep link', async () => {
		at('research', '?path=docs', 'files');
		open(FilesPage);
		await screen.findByRole('list', { name: 'Files in docs' }, { timeout: 4000 });
		expect(listProjectFiles).toHaveBeenCalledWith(expect.anything(), mine.id, 'docs', '');
	});

	it('opens a file from the deep link by its path from the root, with its folder\'s Back link', async () => {
		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response('hi', { status: 206, headers: { 'Content-Range': 'bytes 0-1/2' } }));
		vi.stubGlobal('fetch', fetchMock);
		at('research', '?file=docs%2Fa%20b%2Fn.txt', 'files');
		open(FilesPage);
		expect(await screen.findByTitle('Rendered n.txt')).toBeTruthy();
		expect(screen.getByRole('link', { name: 'Back to docs/a b' }).getAttribute('href')).toBe('/projects/research/files?path=docs%2Fa%20b&org=default');
		expect(String(fetchMock.mock.calls[0][0])).toBe(`/api/v1/projects/${mine.id}/files/content?path=docs%2Fa%20b%2Fn.txt`);
		vi.unstubAllGlobals();
	});

	it('offers no Files entry, and lists no files, to a caller without ProjectFiles: Read', async () => {
		vi.mocked(getMe).mockResolvedValue(as('Provider Manager', 'org:o-default'));
		at('research', '', 'files');
		open(FilesPage);
		await waitFor(() => expect(getMe).toHaveBeenCalled());
		expect((await screen.findByText(/do not have permission to view the files/)).textContent).toBeTruthy();
		expect(listProjectFiles).not.toHaveBeenCalled();
		expect(within(screen.getByRole('navigation', { name: 'Project sections' })).queryByRole('link', { name: 'Files' })).toBeNull();
	});

	it('offers the Files entry for a role bound in the organization, and not when /me failed', async () => {
		asAdmin();
		open();
		const menu = await screen.findByRole('navigation', { name: 'Project sections' });
		expect(await within(menu).findByRole('link', { name: 'Files' })).toBeTruthy();
		cleanup();
		vi.mocked(getMe).mockRejectedValue(new ApiError(500, 'GET', undefined));
		open();
		await screen.findByRole('region', { name: 'Active sessions' }, { timeout: 4000 });
		expect(screen.queryByRole('link', { name: 'Files' })).toBeNull();
	});
});

describe('the Workflows page (IMM-3036, IMM-3310)', () => {
	it('is shown to a Contributor and opens the Run list and the runs', async () => {
		at('research', '', 'workflows');
		open(WorkflowsPage);
		await screen.findByText('Research', { selector: '.title' });
		expect(await screen.findByRole('button', { name: /^Run Issue flow/ })).toBeTruthy();
		expect(await screen.findByText('No runs yet.')).toBeTruthy();
		expect(within(await screen.findByRole('navigation', { name: 'Project sections' })).getByRole('link', { name: 'Workflows' }).getAttribute('href')).toBe('/projects/research/workflows?org=default');
	});

	it('is not offered to a Workflow Manager, who holds neither right in the project', async () => {
		vi.mocked(getMe).mockResolvedValue(as('Workflow Manager', `org:${defaultOrg.id}`));
		at('research', '', 'workflows');
		open(WorkflowsPage);
		await screen.findByText('Research', { selector: '.title' });
		expect(await screen.findByText(/do not have permission to view the workflows/)).toBeTruthy();
		expect(screen.queryByRole('button', { name: /^Run / })).toBeNull();
		expect(screen.queryByRole('link', { name: 'Workflows' })).toBeNull();
	});
});

describe('the Run form’s Permission mode on the Workflows page (IMM-3242)', () => {
	const modeSelect = async () => {
		at('research', '', 'workflows');
		open(WorkflowsPage);
		await fireEvent.click(await screen.findByRole('button', { name: /^Run Issue flow/ }));
		return (await screen.findByLabelText('Permission mode')) as HTMLSelectElement;
	};
	const disabled = (s: HTMLSelectElement) => [...s.options].filter((o) => o.disabled).map((o) => o.value);

	afterEach(async () => {
		const actual = (await vi.importActual('$lib/api')) as typeof import('$lib/api');
		vi.mocked(projectAccess).mockImplementation(actual.projectAccess);
	});

	it('offers Auto and Auto-accept edits to a Contributor, who holds PermissionRules: Create', async () => {
		const actual = (await vi.importActual('$lib/api')) as typeof import('$lib/api');
		vi.mocked(projectAccess).mockImplementation((me) => ({ ...actual.projectAccess(me), canReadPermissionRules: () => false }));
		expect(disabled(await modeSelect())).toEqual([]);
	});

	it('disables Auto and Auto-accept edits without PermissionRules: Create', async () => {
		const actual = (await vi.importActual('$lib/api')) as typeof import('$lib/api');
		vi.mocked(projectAccess).mockImplementation((me) => ({ ...actual.projectAccess(me), canReadPermissionRules: () => false, canCreatePermissionRules: () => false }));
		const select = await modeSelect();
		expect(disabled(select)).toEqual(['accept_edits', 'auto']);
		expect(select.querySelector('option[value="auto"]')?.textContent).toBe('Auto (Needs the right to add always-allow rules)');
	});
});


describe('a load overtaken by another (IMM-3310)', () => {
	const deferred = <T,>() => {
		let resolve!: (v: T) => void;
		const promise = new Promise<T>((r) => (resolve = r));
		return { promise, resolve };
	};

	it('drops the answer of a load the person switched organization away from', async () => {
		const first = deferred<Project[]>();
		vi.mocked(listProjects).mockReset().mockReturnValueOnce(first.promise).mockResolvedValue([theirs, mine, acmeOnly]);
		open();
		await waitFor(() => expect(listProjects).toHaveBeenCalledTimes(1));
		orgSelection.select(acme.id);
		expect(await screen.findByText('Acme research', { selector: '.title' })).toBeTruthy();
		// The first load settles late, with the default organization's project: it must not replace what is on screen.
		first.resolve([theirs, mine, acmeOnly]);
		await new Promise((r) => setTimeout(r, 30));
		expect(screen.getByText('Acme research', { selector: '.title' })).toBeTruthy();
		expect(screen.queryByText('Research', { selector: '.title' })).toBeNull();
	});

	it('keeps the page mounted through a reload for another organization, so unsaved edits survive', async () => {
		open();
		expect(await screen.findByText('Research', { selector: '.title' })).toBeTruthy();
		const pending = deferred<Project[]>();
		vi.mocked(listProjects).mockReset().mockReturnValue(pending.promise);
		orgSelection.select(acme.id);
		await waitFor(() => expect(listProjects).toHaveBeenCalled());
		expect(screen.queryByText('Loading the project…')).toBeNull();
		expect(screen.getByText('Research', { selector: '.title' })).toBeTruthy();
		pending.resolve([theirs, mine, acmeOnly]);
		expect(await screen.findByText('Acme research', { selector: '.title' })).toBeTruthy();
	});
});

describe('the header links are touch targets (IMM-3310)', () => {
	it('gives the bar edit button 44px (read from the source: no layout engine here)', () => {
		const css = layoutSource.slice(layoutSource.indexOf('<style>'));
		const block = (sel: string) => css.slice(css.indexOf(sel), css.indexOf('}', css.indexOf(sel)));
		expect(block('.bar-edit {')).toContain('min-width: var(--touch, 44px)');
		expect(block('.bar-edit {')).toContain('min-height: var(--touch, 44px)');
	});
});

describe('the page name (IMM-3311)', () => {
	it.each([
		['general', 'General'],
		['providers', 'Providers'],
		['instructions', 'Instructions'],
		['images', 'Images'],
		['tokens', 'Tokens']
	])('is the h1 of the %s page, for screen readers, with no other page heading', async (section, name) => {
		at('research', '', section);
		open(Marker);
		expect(await screen.findByRole('heading', { level: 1, name })).toBeTruthy();
		expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
		expect(screen.queryByRole('link', { name: 'Back to projects' })).toBeNull();
	});
});

describe('the project menu in the left pane (IMM-3310, IMM-2941)', () => {
	it('is the project\'s menu while a page shows, with the open page marked and Back to the owning organization', async () => {
		open();
		await screen.findByRole('heading', { name: 'Research' });
		await waitFor(() => expect(leftPane.current?.label).toBe('Project'));
		expect(leftPane.current?.level).toBe('section');
		const menu = await screen.findByRole('navigation', { name: 'Project sections' });
		expect(within(menu).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.textContent)).toEqual(['Sessions']);
		await fireEvent.click(within(menu).getByRole('button', { name: /Back/ }));
		expect(goto).toHaveBeenCalledWith('/orgs/default');
		cleanup();
		expect(leftPane.current).toBeNull();
	});

	it('marks the page the path names', async () => {
		at('research', '', 'files');
		vi.mocked(getMe).mockResolvedValue(as('Organization Admin', 'org:o-default'));
		open(FilesPage);
		const menu = await screen.findByRole('navigation', { name: 'Project sections' });
		await waitFor(() => expect(within(menu).getAllByRole('link').length).toBeGreaterThan(3));
		expect(within(menu).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.textContent)).toEqual(['Files']);
	});
});

describe('the Sessions page (IMM-3310)', () => {
	it('lists the project\'s sessions and reads no files', async () => {
		open();
		await screen.findByRole('region', { name: 'Active sessions' }, { timeout: 4000 });
		expect(listProjectFiles).not.toHaveBeenCalled();
	});
});

describe('the Files page, URL and no session (IMM-2760, IMM-2779, IMM-3310)', () => {
	const asAdmin = () => vi.mocked(getMe).mockResolvedValue(as('Organization Admin', 'org:o-default'));

	it('shows the folders without reading any session', async () => {
		at('research', '', 'files');
		open(FilesPage);
		const list = await screen.findByRole('list', { name: 'Files' }, { timeout: 4000 });
		expect(within(list).getByRole('link', { name: /docs/ }).getAttribute('href')).toBe('/projects/research/files?path=docs&org=default');
		expect(listSessionPage).not.toHaveBeenCalled();
		expect(createSession).not.toHaveBeenCalled();
		expect(listProjectFiles).toHaveBeenCalledWith(expect.anything(), mine.id, '', '');
	});

	it('keeps working for a caller who may not read sessions', async () => {
		vi.mocked(listSessionPage).mockRejectedValue(new ApiError(403, 'GET', undefined));
		at('research', '', 'files');
		open(FilesPage);
		await screen.findByRole('list', { name: 'Files' }, { timeout: 4000 });
		expect(screen.queryByRole('alert')).toBeNull();
	});

	it('says so inside the page when the API refuses the files', async () => {
		vi.mocked(listProjectFiles).mockRejectedValue(new ApiError(403, 'GET', undefined));
		at('research', '', 'files');
		open(FilesPage);
		expect((await screen.findByRole('alert')).textContent).toContain('You do not have access to this project\'s files');
	});

	it('opens a folder from the deep link', async () => {
		at('research', '?path=docs', 'files');
		open(FilesPage);
		await screen.findByRole('list', { name: 'Files in docs' }, { timeout: 4000 });
		expect(listProjectFiles).toHaveBeenCalledWith(expect.anything(), mine.id, 'docs', '');
	});

	it('opens a file from the deep link by its path from the root, with its folder\'s Back link', async () => {
		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response('hi', { status: 206, headers: { 'Content-Range': 'bytes 0-1/2' } }));
		vi.stubGlobal('fetch', fetchMock);
		at('research', '?file=docs%2Fa%20b%2Fn.txt', 'files');
		open(FilesPage);
		expect(await screen.findByTitle('Rendered n.txt')).toBeTruthy();
		expect(screen.getByRole('link', { name: 'Back to docs/a b' }).getAttribute('href')).toBe('/projects/research/files?path=docs%2Fa%20b&org=default');
		expect(String(fetchMock.mock.calls[0][0])).toBe(`/api/v1/projects/${mine.id}/files/content?path=docs%2Fa%20b%2Fn.txt`);
		vi.unstubAllGlobals();
	});

	it('offers no Files entry, and lists no files, to a caller without ProjectFiles: Read', async () => {
		vi.mocked(getMe).mockResolvedValue(as('Provider Manager', 'org:o-default'));
		at('research', '', 'files');
		open(FilesPage);
		await waitFor(() => expect(getMe).toHaveBeenCalled());
		expect((await screen.findByText(/do not have permission to view the files/)).textContent).toBeTruthy();
		expect(listProjectFiles).not.toHaveBeenCalled();
		expect(within(screen.getByRole('navigation', { name: 'Project sections' })).queryByRole('link', { name: 'Files' })).toBeNull();
	});

	it('offers the Files entry for a role bound in the organization, and not when /me failed', async () => {
		asAdmin();
		open();
		const menu = await screen.findByRole('navigation', { name: 'Project sections' });
		expect(await within(menu).findByRole('link', { name: 'Files' })).toBeTruthy();
		cleanup();
		vi.mocked(getMe).mockRejectedValue(new ApiError(500, 'GET', undefined));
		open();
		await screen.findByRole('region', { name: 'Active sessions' }, { timeout: 4000 });
		expect(screen.queryByRole('link', { name: 'Files' })).toBeNull();
	});
});

describe('the Workflows page (IMM-3036, IMM-3310)', () => {
	it('is shown to a Contributor and opens the Run list and the runs', async () => {
		at('research', '', 'workflows');
		open(WorkflowsPage);
		await screen.findByRole('heading', { name: 'Research' });
		expect(await screen.findByRole('button', { name: /^Run Issue flow/ })).toBeTruthy();
		expect(await screen.findByText('No runs yet.')).toBeTruthy();
		expect(within(await screen.findByRole('navigation', { name: 'Project sections' })).getByRole('link', { name: 'Workflows' }).getAttribute('href')).toBe('/projects/research/workflows?org=default');
	});

	it('is not offered to a Workflow Manager, who holds neither right in the project', async () => {
		vi.mocked(getMe).mockResolvedValue(as('Workflow Manager', `org:${defaultOrg.id}`));
		at('research', '', 'workflows');
		open(WorkflowsPage);
		await screen.findByRole('heading', { name: 'Research' });
		expect(await screen.findByText(/do not have permission to view the workflows/)).toBeTruthy();
		expect(screen.queryByRole('button', { name: /^Run / })).toBeNull();
		expect(screen.queryByRole('link', { name: 'Workflows' })).toBeNull();
	});
});

describe('the Run form’s Permission mode on the Workflows page (IMM-3242)', () => {
	const modeSelect = async () => {
		at('research', '', 'workflows');
		open(WorkflowsPage);
		await fireEvent.click(await screen.findByRole('button', { name: /^Run Issue flow/ }));
		return (await screen.findByLabelText('Permission mode')) as HTMLSelectElement;
	};
	const disabled = (s: HTMLSelectElement) => [...s.options].filter((o) => o.disabled).map((o) => o.value);

	afterEach(async () => {
		const actual = (await vi.importActual('$lib/api')) as typeof import('$lib/api');
		vi.mocked(projectAccess).mockImplementation(actual.projectAccess);
	});

	it('offers Auto and Auto-accept edits to a Contributor, who holds PermissionRules: Create', async () => {
		const actual = (await vi.importActual('$lib/api')) as typeof import('$lib/api');
		vi.mocked(projectAccess).mockImplementation((me) => ({ ...actual.projectAccess(me), canReadPermissionRules: () => false }));
		expect(disabled(await modeSelect())).toEqual([]);
	});

	it('disables Auto and Auto-accept edits without PermissionRules: Create', async () => {
		const actual = (await vi.importActual('$lib/api')) as typeof import('$lib/api');
		vi.mocked(projectAccess).mockImplementation((me) => ({ ...actual.projectAccess(me), canReadPermissionRules: () => false, canCreatePermissionRules: () => false }));
		const select = await modeSelect();
		expect(disabled(select)).toEqual(['accept_edits', 'auto']);
		expect(select.querySelector('option[value="auto"]')?.textContent).toBe('Auto (Needs the right to add always-allow rules)');
	});
});


describe('a load overtaken by another (IMM-3310)', () => {
	const deferred = <T,>() => {
		let resolve!: (v: T) => void;
		const promise = new Promise<T>((r) => (resolve = r));
		return { promise, resolve };
	};

	it('drops the answer of a load the person switched organization away from', async () => {
		const first = deferred<Project[]>();
		vi.mocked(listProjects).mockReset().mockReturnValueOnce(first.promise).mockResolvedValue([theirs, mine, acmeOnly]);
		open();
		await waitFor(() => expect(listProjects).toHaveBeenCalledTimes(1));
		orgSelection.select(acme.id);
		expect(await screen.findByRole('heading', { name: 'Acme research' })).toBeTruthy();
		// The first load settles late, with the default organization's project: it must not replace what is on screen.
		first.resolve([theirs, mine, acmeOnly]);
		await new Promise((r) => setTimeout(r, 30));
		expect(screen.getByRole('heading', { name: 'Acme research' })).toBeTruthy();
		expect(screen.queryByRole('heading', { name: 'Research' })).toBeNull();
	});

	it('keeps the page mounted through a reload for another organization, so unsaved edits survive', async () => {
		open();
		expect(await screen.findByRole('heading', { name: 'Research' })).toBeTruthy();
		const pending = deferred<Project[]>();
		vi.mocked(listProjects).mockReset().mockReturnValue(pending.promise);
		orgSelection.select(acme.id);
		await waitFor(() => expect(listProjects).toHaveBeenCalled());
		expect(screen.queryByText('Loading the project…')).toBeNull();
		expect(screen.getByRole('heading', { name: 'Research' })).toBeTruthy();
		pending.resolve([theirs, mine, acmeOnly]);
		expect(await screen.findByRole('heading', { name: 'Acme research' })).toBeTruthy();
	});
});

describe('the header links are touch targets (IMM-3310)', () => {
	it('gives the Edit project link and the bar edit button 44px (read from the source: no layout engine here)', () => {
		const css = layoutSource.slice(layoutSource.indexOf('<style>'));
		const block = (sel: string) => css.slice(css.indexOf(sel), css.indexOf('}', css.indexOf(sel)));
		expect(block('.lede a {')).toContain('min-height: var(--touch, 44px)');
		expect(block('.bar-edit {')).toContain('min-width: var(--touch, 44px)');
		expect(block('.bar-edit {')).toContain('min-height: var(--touch, 44px)');
	});
});

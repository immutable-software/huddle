import ProjectFiles from './ProjectFiles.svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { listFilesVolumes } from '$lib/api/storage';
import { goto } from '$app/navigation';
import { ApiError, listProjectFiles, type ProjectFileEntry } from '$lib/api';

// The Files tab (IMM-2429): listing and folders, and every state.

vi.mock('$lib/api', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api')>();
	return { ...original, listProjectFiles: vi.fn() };
});
// The volume list (IMM-3315) is not under test here: the project files volume alone, so no call goes through fetch.
vi.mock('$lib/api/storage', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api/storage')>();
	return { ...original, listFilesVolumes: vi.fn().mockResolvedValue([{ name: 'files', default: true, browsable: true, read_only: false, class: 'nfs', access_modes: ['ReadWriteMany'], size: '5Gi' }]) };
});
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
const gotoMock = vi.mocked(goto);
const listMock = vi.mocked(listProjectFiles);
const fetchMock = vi.fn<typeof fetch>();
vi.stubGlobal('fetch', fetchMock);

const slug = 'research';
const entry = (name: string, kind: ProjectFileEntry['kind'], size = 0): ProjectFileEntry => ({ name, kind, size, mod_time: '2026-11-19T10:00:00Z' });

function show(o: Record<string, unknown> = {}) {
	return render(ProjectFiles, { props: { projectID: 'p-1', slug, path: '', ...o } });
}

beforeEach(() => {
	vi.clearAllMocks();
});
afterEach(cleanup);

describe('the listing', () => {
	it('shows a loading status, then folders before files with their links', async () => {
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [entry('a.txt', 'file', 1536), entry('docs', 'dir')] });
		show();
		expect(screen.getByRole('status').textContent).toContain('Loading files');
		const list = await screen.findByRole('list', { name: 'Files' });
		const items = within(list).getAllByRole('listitem');
		expect(items).toHaveLength(2);
		// folder first
		const folder = within(items[0]).getByRole('link', { name: /docs/ });
		expect(folder.getAttribute('href')).toBe('/projects/research/files?path=docs');
		const file = within(items[1]).getByRole('link', { name: /^a\.txt/ });
		expect(file.getAttribute('href')).toBe('/projects/research/files?file=a.txt');
		expect(file.getAttribute('target')).toBeNull();
		expect(within(items[1]).getByRole('link', { name: 'Download a.txt' }).getAttribute('href')).toBe('/api/v1/projects/p-1/files/download?path=a.txt');
		expect(items[1].textContent).toContain('1.5 KB');
		expect(listMock.mock.calls[0][1]).toBe('p-1');
		expect(listMock.mock.calls[0][2]).toBe('');
	});

	it('lists a subfolder: the path is asked for, its entries are linked by full path, the organization is in the link with several', async () => {
		listMock.mockResolvedValue({ path: 'docs/a b', truncated: false, entries: [entry('x#.md', 'file', 10), entry('sub', 'dir')] });
		show({ path: '/docs/a b/' });
		const list = await screen.findByRole('list', { name: 'Files in docs/a b' });
		expect(listMock.mock.calls[0][2]).toBe('docs/a b');
		expect(within(list).getByRole('link', { name: /sub/ }).getAttribute('href')).toBe('/projects/research/files?path=docs%2Fa%20b%2Fsub');
		expect(within(list).getByRole('link', { name: /^x#\.md/ }).getAttribute('href')).toBe('/projects/research/files?path=docs%2Fa%20b&file=docs%2Fa%20b%2Fx%23.md');
	});

	it('does not link a symlink or other entry', async () => {
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [entry('ln', 'symlink'), entry('dev', 'other')] });
		show();
		const list = await screen.findByRole('list', { name: 'Files' });
		expect(within(list).queryAllByRole('link')).toHaveLength(0);
		expect(list.textContent).toContain('(symlink)');
	});

	it('says when the listing was cut short', async () => {
		listMock.mockResolvedValue({ path: '', truncated: true, entries: [entry('a', 'file')] });
		show();
		expect((await screen.findByText(/Only the first files are listed/)).getAttribute('role')).toBe('status');
	});
});

describe('links carry the organization (IMM-2779)', () => {
	it('puts org last in a folder link, and a file link', async () => {
		listMock.mockResolvedValue({ path: 'docs', truncated: false, entries: [entry('n.md', 'file'), entry('sub', 'dir')] });
		show({ path: 'docs', organization: 'acme' });
		const list = await screen.findByRole('list', { name: 'Files in docs' });
		expect(within(list).getByRole('link', { name: /sub/ }).getAttribute('href')).toBe('/projects/research/files?path=docs%2Fsub&org=acme');
		expect(within(list).getByRole('link', { name: /^n\.md/ }).getAttribute('href')).toBe('/projects/research/files?path=docs&file=docs%2Fn.md&org=acme');
	});
});

describe('the viewer route', () => {
	it('a file param shows the viewer with a Back link to the folder, and does not list', async () => {
		fetchMock.mockResolvedValue(new Response('hello', { status: 206, headers: { 'Content-Range': 'bytes 0-4/5' } }));
		show({ path: 'docs', file: 'n.txt' });
		expect(await screen.findByTitle('Rendered n.txt')).toBeTruthy();
		expect(screen.getByRole('link', { name: 'Back to docs' }).getAttribute('href')).toBe('/projects/research/files?path=docs');
		expect(listMock).not.toHaveBeenCalled();
		expect(String(fetchMock.mock.calls[0][0])).toBe('/api/v1/projects/p-1/files/content?path=docs%2Fn.txt');
	});

	it('Back from a file at the root goes to all files', async () => {
		fetchMock.mockResolvedValue(new Response('x', { status: 200 }));
		show({ file: 'n.txt' });
		expect(screen.getByRole('link', { name: 'Back to all files' }).getAttribute('href')).toBe('/projects/research/files');
		await screen.findByTitle('Rendered n.txt');
	});

	it.each(['..', '.', 'a/../b', 'a/./b', '/'])('a file param with a dot segment or none (%s) shows the listing', async (bad) => {
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [] });
		show({ file: bad });
		await screen.findByText('No files yet.');
		expect(fetchMock).not.toHaveBeenCalled();
	});
});

describe('the breadcrumbs (IMM-3350)', () => {
	it('show on the project Files page: All files, then each folder linked, the current one plain', async () => {
		listMock.mockResolvedValue({ path: 'a/b', truncated: false, entries: [] });
		show({ path: 'a/b' });
		await screen.findByText('This folder is empty.');
		const nav = screen.getByRole('navigation', { name: 'Folder' });
		expect(within(nav).getByRole('link', { name: 'All files' }).getAttribute('href')).toBe('/projects/research/files');
		expect(within(nav).getByRole('link', { name: 'a' }).getAttribute('href')).toBe('/projects/research/files?path=a');
		expect(within(nav).queryByRole('link', { name: 'b' })).toBeNull();
		expect(within(nav).getByText('b').getAttribute('aria-current')).toBe('page');
	});

	it('at the root, All files is the current crumb', async () => {
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [] });
		show();
		await screen.findByText('No files yet.');
		const nav = screen.getByRole('navigation', { name: 'Folder' });
		expect(within(nav).queryAllByRole('link')).toHaveLength(0);
		expect(within(nav).getByText('All files').getAttribute('aria-current')).toBe('page');
	});

	it('are left out with chrome off (inside Home), where .. is the way up', async () => {
		listMock.mockResolvedValue({ path: 'a/b', truncated: false, entries: [] });
		show({ path: 'a/b', chrome: false });
		await screen.findByText('This folder is empty.');
		expect(screen.queryByRole('navigation', { name: 'Folder' })).toBeNull();
		expect(screen.queryByText('All files')).toBeNull();
		expect(screen.getByTestId('files-up')).toBeTruthy();
	});
});

describe('the page head (IMM-3348)', () => {
	it('has no released-workspace notice', async () => {
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [] });
		show();
		await screen.findByText('No files yet.');
		expect(screen.queryByText(/was released on/)).toBeNull();
	});
});

describe('the volume button (IMM-3348)', () => {
	const vols = [
		{ name: 'files', default: true, browsable: true, read_only: false, class: 'nfs', access_modes: ['ReadWriteMany'], size: '5Gi' },
		{ name: 'data', default: false, browsable: true, read_only: true, class: 'nfs', access_modes: ['ReadWriteMany'], size: '20Gi' }
	];
	beforeEach(() => {
		vi.mocked(listFilesVolumes).mockResolvedValue(vols as never);
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [] });
	});

	it('is a menu button labelled with the current volume, in the toolbar', async () => {
		show();
		const btn = await screen.findByRole('button', { name: 'Volume: files' });
		expect(btn.textContent).toBe('files');
		expect(btn.getAttribute('aria-haspopup')).toBe('menu');
		expect(btn.getAttribute('aria-expanded')).toBe('false');
		expect(within(screen.getByRole('toolbar', { name: 'Manage files' })).getByRole('button', { name: 'Volume: files' })).toBe(btn);
		expect(screen.queryByRole('combobox')).toBeNull();
	});

	it('shows the URL volume as the label', async () => {
		show({ volume: 'data' });
		expect((await screen.findByRole('button', { name: 'Volume: data' })).textContent).toBe('data');
	});

	it('lists every volume, switches on choosing one, and Escape closes', async () => {
		show();
		const btn = await screen.findByRole('button', { name: 'Volume: files' });
		await fireEvent.click(btn);
		expect(btn.getAttribute('aria-expanded')).toBe('true');
		const menu = screen.getByRole('menu', { name: 'Volumes' });
		expect(within(menu).getAllByRole('menuitemradio').map((i) => i.textContent)).toEqual(['files', 'data (read-only)']);
		await fireEvent.keyDown(menu, { key: 'Escape' });
		expect(screen.queryByRole('menu')).toBeNull();
		await fireEvent.click(btn);
		await fireEvent.click(screen.getByRole('menuitemradio', { name: /data/ }));
		expect(gotoMock).toHaveBeenCalledWith('/projects/research/files?volume=data', { noScroll: true });
		expect(screen.queryByRole('menu')).toBeNull();
	});
});

describe('following the path', () => {
	it('follows a changed path prop to the new folder', async () => {
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [entry('docs', 'dir')] });
		const { rerender } = show();
		await screen.findByRole('list', { name: 'Files' });
		listMock.mockResolvedValue({ path: 'docs', truncated: false, entries: [entry('n.md', 'file')] });
		await rerender({ projectID: 'p-1', slug, path: 'docs' });
		await screen.findByRole('list', { name: 'Files in docs' });
		expect(listMock.mock.calls.map((c) => c[2])).toEqual(['', 'docs']);
	});

	it('ignores a slow answer for a folder already left', async () => {
		let release!: (v: Awaited<ReturnType<typeof listProjectFiles>>) => void;
		listMock.mockImplementationOnce(() => new Promise((r) => (release = r)));
		const { rerender } = show();
		listMock.mockResolvedValue({ path: 'docs', truncated: false, entries: [entry('new.md', 'file')] });
		await rerender({ projectID: 'p-1', slug, path: 'docs' });
		await screen.findByText(/new\.md/);
		release({ path: '', truncated: false, entries: [entry('stale.md', 'file')] });
		// The stale answer's continuation would run within a few ticks; wait it out.
		await new Promise((r) => setTimeout(r, 30));
		expect(screen.queryByText(/stale\.md/)).toBeNull();
	});
});

describe('the other states', () => {
	it('503 is a calm "not available yet" status, not an alert', async () => {
		listMock.mockRejectedValue(new ApiError(503, 'GET files'));
		show();
		const msg = await screen.findByText('Files are not available yet.');
		expect(msg.getAttribute('role')).toBe('status');
		expect(screen.queryByRole('alert')).toBeNull();
	});

	it('404 says there is no such folder and links to the root', async () => {
		listMock.mockRejectedValue(new ApiError(404, 'GET files'));
		show({ path: 'gone' });
		expect((await screen.findByRole('alert')).textContent).toBe('There is no such folder.');
		expect(screen.getByRole('link', { name: 'Back to all files' }).getAttribute('href')).toBe('/projects/research/files');
	});

	it('403 says the caller has no access', async () => {
		listMock.mockRejectedValue(new ApiError(403, 'GET files'));
		show();
		expect((await screen.findByRole('alert')).textContent).toContain('do not have access');
	});

	it('another failure shows the problem text and Try again reads again', async () => {
		listMock.mockRejectedValueOnce(new ApiError(502, 'GET files', { title: 'Bad Gateway', detail: 'the files service failed' } as never));
		show();
		expect((await screen.findByRole('alert')).textContent).toBe('the files service failed');
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [entry('ok.txt', 'file')] });
		await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
		await screen.findByRole('list', { name: 'Files' });
		expect(listMock).toHaveBeenCalledTimes(2);
	});

	it('a failure with no problem body gets the generic text', async () => {
		listMock.mockRejectedValue(new Error('network'));
		show();
		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Could not load the files'));
	});
});

describe('the heading (IMM-2490)', () => {
	it('names the tab for a screen reader only: the tab bar shows it', async () => {
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [] });
		show();
		const h = await screen.findByRole('heading', { level: 1, name: 'Files' });
		expect(h.classList.contains('visually-hidden')).toBe(true);
	});
});

describe('the .. row (IMM-3350)', () => {
	it('is the first row inside a folder and links up one folder', async () => {
		listMock.mockResolvedValue({ path: 'docs/a', truncated: false, entries: [entry('sub', 'dir'), entry('x.md', 'file')] });
		show({ path: 'docs/a' });
		const list = await screen.findByRole('list', { name: 'Files in docs/a' });
		const items = within(list).getAllByRole('listitem');
		expect(items).toHaveLength(3);
		const up = within(items[0]).getByRole('link');
		expect(up.textContent).toContain('..');
		expect(up.textContent).toContain('(up to docs)');
		expect(up.getAttribute('href')).toBe('/projects/research/files?path=docs');
		// Not a selectable entry: no checkbox, and Select all counts only the real entries.
		expect(within(items[0]).queryByRole('checkbox')).toBeNull();
	});

	it('goes to the root from a top-level folder', async () => {
		listMock.mockResolvedValue({ path: 'docs', truncated: false, entries: [entry('x.md', 'file')] });
		show({ path: 'docs' });
		const list = await screen.findByRole('list', { name: 'Files in docs' });
		const up = within(list).getAllByRole('listitem')[0];
		expect(within(up).getByRole('link').getAttribute('href')).toBe('/projects/research/files');
		expect(up.textContent).toContain('(up to the top folder)');
	});

	it('is not shown at the volume root', async () => {
		listMock.mockResolvedValue({ path: '', truncated: false, entries: [entry('docs', 'dir')] });
		show();
		const list = await screen.findByRole('list', { name: 'Files' });
		expect(within(list).getAllByRole('listitem')).toHaveLength(1);
		expect(screen.queryByTestId('files-up')).toBeNull();
	});

	it('shows in an empty folder', async () => {
		listMock.mockResolvedValue({ path: 'a/b', truncated: false, entries: [] });
		show({ path: 'a/b' });
		await screen.findByText('This folder is empty.');
		expect(within(screen.getByTestId('files-up')).getByRole('link').getAttribute('href')).toBe('/projects/research/files?path=a');
	});

	it('keeps the volume and uses the caller links (a session Files tab)', async () => {
		listMock.mockResolvedValue({ path: 'a/b', truncated: false, entries: [entry('x', 'file')] });
		const hrefOf = (at: { path?: string; file?: string; volume?: string }) => `/s/1?tab=files&path=${at.path ?? ''}&volume=${at.volume ?? ''}`;
		show({ path: 'a/b', volume: 'scratch', hrefOf });
		await screen.findByRole('list', { name: 'Files in a/b' });
		expect(within(screen.getByTestId('files-up')).getByRole('link').getAttribute('href')).toBe('/s/1?tab=files&path=a&volume=scratch');
	});
});

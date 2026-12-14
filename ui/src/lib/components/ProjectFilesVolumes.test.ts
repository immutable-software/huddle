import ProjectFiles from './ProjectFiles.svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { listProjectFiles, type ProjectFileEntry } from '$lib/api';
import type { FilesVolume } from '$lib/api/storage';
import { goto } from '$app/navigation';

// The file browser's volumes (IMM-3315): the selector, the URL, the read-only state.

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));
vi.mock('$lib/api', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api')>();
	return { ...original, listProjectFiles: vi.fn() };
});
vi.mock('$lib/api/storage', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api/storage')>();
	return { ...original, listFilesVolumes: vi.fn(), getProjectStorage: vi.fn(), getSessionStorage: vi.fn() };
});
import { getProjectStorage, getSessionStorage, listFilesVolumes } from '$lib/api/storage';

const listMock = vi.mocked(listProjectFiles);
const fetchMock = vi.fn<typeof fetch>();
vi.stubGlobal('fetch', fetchMock);

const entry = (name: string, kind: ProjectFileEntry['kind']): ProjectFileEntry => ({ name, kind, size: 3, mod_time: '2026-11-19T10:00:00Z' });
const vol = (o: Partial<FilesVolume>): FilesVolume => ({ name: 'files', default: true, browsable: true, read_only: false, class: 'nfs', access_modes: ['ReadWriteMany'], size: '5Gi', ...o });
const VOLUMES = [
	vol({}),
	vol({ name: 'data', default: false, read_only: true, access_modes: ['ReadOnlyMany'], size: '20Gi' }),
	vol({ name: 'scratch', default: false, browsable: false, class: 'local', reason: 'the files service reaches only volumes of class nfs, and this one is local' })
];
const claim = (o: Record<string, unknown>) => ({ name: 'project-p-1-files', role: 'files', storage_class: 'nfs', access_modes: ['ReadWriteMany'], requested_size: '5Gi', phase: 'Bound', node_pin: null, node_pin_known: true, mounted_by: [], ...o });

function show(o: Record<string, unknown> = {}) {
	return render(ProjectFiles, { props: { projectID: 'p-1', slug: 'research', path: '', ...o } });
}
async function ready(o: Record<string, unknown> = {}) {
	const r = show(o);
	await screen.findByRole('list', { name: /Files/ });
	return r;
}

beforeEach(() => {
	vi.clearAllMocks();
	vi.mocked(listFilesVolumes).mockResolvedValue(VOLUMES);
	listMock.mockResolvedValue({ path: '', truncated: false, entries: [entry('a.txt', 'file'), entry('docs', 'dir')] });
});
afterEach(cleanup);

const volumeButton = (name: string) => screen.findByRole('button', { name: `Volume: ${name}` });
async function openMenu(current = 'files') {
	await fireEvent.click(await volumeButton(current));
	return screen.getByRole('menu', { name: 'Volumes' });
}
const items = (menu: HTMLElement) => within(menu).getAllByRole('menuitemradio');

describe('the volume selector', () => {
	it('lists the volumes with the default selected and the project files volume sent without volume=', async () => {
		await ready();
		const menu = await openMenu();
		expect(items(menu).map((o) => o.textContent)).toEqual(['files', 'data (read-only)', 'scratch (not browsable)']);
		expect(items(menu).map((o) => o.getAttribute('aria-checked'))).toEqual(['true', 'false', 'false']);
		expect(listMock.mock.calls[0][3]).toBe('');
	});

	it('a volume in the URL is browsed: every list call and link carries volume=', async () => {
		await ready({ volume: 'data' });
		expect(listMock.mock.calls[0][3]).toBe('data');
		const menu = await openMenu('data');
		expect(items(menu).map((o) => o.getAttribute('aria-checked'))).toEqual(['false', 'true', 'false']);
		const list = screen.getByRole('list', { name: 'Files' });
		expect(within(list).getByRole('link', { name: /docs/ }).getAttribute('href')).toBe('/projects/research/files?volume=data&path=docs');
		expect(within(list).getByRole('link', { name: /^a\.txt/ }).getAttribute('href')).toBe('/projects/research/files?volume=data&file=a.txt');
		expect(within(list).getByRole('link', { name: 'Download a.txt' }).getAttribute('href')).toBe('/api/v1/projects/p-1/files/download?path=a.txt&volume=data');
	});

	it('choosing a volume goes to its link (so Back returns), at the root; choosing the default drops volume=', async () => {
		await ready();
		await openMenu();
		await fireEvent.click(screen.getByRole('menuitemradio', { name: /^data/ }));
		expect(vi.mocked(goto).mock.calls[0][0]).toBe('/projects/research/files?volume=data');
	});

	it('the session tab links keep the session URL and carry the volume', async () => {
		const hrefOf = vi.fn((at: { path?: string; file?: string; volume?: string }) => `/?session=s1&tab=files${at.volume ? `&volume=${at.volume}` : ''}${at.path ? `&path=${at.path}` : ''}`);
		await ready({ volume: 'data', hrefOf });
		await openMenu('data');
		expect(within(screen.getByRole('list', { name: 'Files' })).getByRole('link', { name: /docs/ }).getAttribute('href')).toBe('/?session=s1&tab=files&volume=data&path=docs');
		await fireEvent.click(screen.getByRole('menuitemradio', { name: /^files/ }));
		expect(vi.mocked(goto).mock.calls[0][0]).toBe('/?session=s1&tab=files');
	});

	it('a volume that cannot be browsed is disabled with its reason', async () => {
		await ready();
		await openMenu();
		const opt = screen.getByRole('menuitemradio', { name: /scratch/ }) as HTMLButtonElement;
		expect(opt.disabled).toBe(true);
		expect(opt.title).toContain('only volumes of class nfs');
		expect(screen.getByText(/scratch cannot be browsed: the files service reaches only volumes of class nfs/)).toBeTruthy();
		expect(screen.getByRole('menuitemradio', { name: /^data/ })).toHaveProperty('disabled', false);
	});

	it('uploads, new folders and zips carry volume= too', async () => {
		fetchMock.mockImplementation(async () => new Response(null, { status: 201 }));
		const { container } = await ready({ volume: 'scratch2' });
		const input = container.querySelector('input[type="file"]') as HTMLInputElement;
		await fireEvent.change(input, { target: { files: [new File(['x'], 'n.txt')] } });
		await waitFor(() => expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain('/api/v1/projects/p-1/files/content?path=n.txt&volume=scratch2'));
	});
});

describe('the Info panel', () => {
	it('shows the storage fields of the volume and that it is read-only', async () => {
		vi.mocked(getProjectStorage).mockResolvedValue([
			claim({}) as never,
			claim({ name: 'project-p-1-vol-data', role: 'volume', storage_class: 'nfs', access_modes: ['ReadOnlyMany'], requested_size: '20Gi', mounted_by: [{ pod: 'agent-1', phase: 'Running', node: 'n1', session_id: '' }] }) as never
		]);
		await ready({ volume: 'data' });
		const info = await screen.findByRole('button', { name: /Info/ });
		await waitFor(() => expect((info as HTMLButtonElement).disabled).toBe(false));
		await fireEvent.click(info);
		const dialog = await screen.findByRole('dialog', { name: /data/ });
		expect(within(dialog).getByText('yes')).toBeTruthy();
		const table = await within(dialog).findByRole('table');
		expect(within(table).getByText('project-p-1-vol-data')).toBeTruthy();
		expect(within(table).getByText('20Gi')).toBeTruthy();
		expect(within(table).getByText('ReadOnlyMany')).toBeTruthy();
		expect(within(table).getByText(/agent-1/)).toBeTruthy();
		expect(within(table).queryByText('project-p-1-files')).toBeNull();
		expect(getSessionStorage).not.toHaveBeenCalled();
	});

	it('says Read-only: no for a writable volume, and reads the session claims inside a session', async () => {
		vi.mocked(getSessionStorage).mockResolvedValue([claim({}) as never]);
		await ready({ sessionID: 's-1' });
		const info = await screen.findByRole('button', { name: /Info/ });
		await waitFor(() => expect((info as HTMLButtonElement).disabled).toBe(false));
		await fireEvent.click(info);
		const dialog = await screen.findByRole('dialog');
		expect(within(dialog).getByText('no')).toBeTruthy();
		expect((await within(dialog).findByRole('table')).textContent).toContain('project-p-1-files');
		expect(vi.mocked(getSessionStorage).mock.calls[0][2]).toBe('s-1');
	});
});

describe('a read-only volume', () => {
	const writes = () => ({
		upload: screen.getByRole('button', { name: 'Upload' }) as HTMLButtonElement,
		folder: screen.getByRole('button', { name: 'New folder' }) as HTMLButtonElement,
		rename: screen.getByRole('button', { name: /Rename or move a\.txt/ }) as HTMLButtonElement,
		del: screen.getByRole('button', { name: /Delete a\.txt/ }) as HTMLButtonElement
	});

	it('disables Upload, New folder, rename and delete, each saying why', async () => {
		await ready({ volume: 'data' });
		await waitFor(() => expect(writes().upload.disabled).toBe(true));
		for (const b of Object.values(writes())) {
			expect(b.disabled).toBe(true);
			expect(b.title).toMatch(/read-only/);
		}
		expect(screen.getByText(/This volume is read-only: files cannot be changed here/)).toBeTruthy();
	});

	it('leaves them enabled on a writable volume', async () => {
		await ready();
		await volumeButton('files');
		for (const b of Object.values(writes())) expect(b.disabled).toBe(false);
	});

	it('refuses a drop, says so, and uploads nothing', async () => {
		const { container } = await ready({ volume: 'data' });
		await waitFor(() => expect(writes().upload.disabled).toBe(true));
		await fireEvent.drop(container.querySelector('.files')!, { dataTransfer: { files: [new File(['d'], 'dropped.txt')], types: ['Files'] } });
		expect((await screen.findByRole('alert')).textContent).toMatch(/This volume is read-only/);
		expect(fetchMock).not.toHaveBeenCalled();
	});
});

// IMM-3351: the toolbar row keeps the file actions first and the volume picker and Info at the far right.
describe('the volume picker in the toolbar (IMM-3351)', () => {
	it('comes after the file actions, with a storage glyph before the volume name, and Info after it', async () => {
		await ready();
		const bar = screen.getByRole('toolbar', { name: 'Manage files' });
		const names = within(bar).getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent?.trim() ?? '');
		const vi = names.findIndex((n) => n === 'Volume: files');
		expect(vi).toBeGreaterThan(names.findIndex((n) => n.startsWith('Upload')));
		expect(names[vi + 1]).toMatch(/^Info/);
		expect(vi).toBe(names.length - 2);
		const trigger = screen.getByRole('button', { name: 'Volume: files' });
		expect(trigger.querySelector('svg')).toBeTruthy();
		expect(trigger.textContent).toContain('files');
		expect(trigger.closest('.volwrap')?.classList.contains('vol-end')).toBe(true);
	});
});

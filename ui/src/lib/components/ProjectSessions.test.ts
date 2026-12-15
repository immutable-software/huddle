import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, cleanup, within } from '@testing-library/svelte';
import source from './ProjectSessions.svelte?raw';
import tableSource from './settings/SettingsTable.svelte?raw';
import ProjectSessions from './ProjectSessions.svelte';
import { getMe, listSessionPage, listUsers, resumeSession, dismissSession, setSessionHidden, setSessionArchived, ApiError, type Session, type Me, type Project } from '$lib/api';
import { goto } from '$app/navigation';
import { projectPageHref } from '$lib/routing';

const PID = '11111111-1111-4111-8111-111111111111';
vi.mock('$app/navigation', () => ({ goto: vi.fn(), beforeNavigate: vi.fn() }));
vi.mock('$lib/api', async (importOriginal) => ({
	...((await importOriginal()) as Record<string, unknown>),
	getMe: vi.fn(),
	listSessionPage: vi.fn(),
	listUsers: vi.fn(),
	resumeSession: vi.fn(),
	dismissSession: vi.fn(),
	setSessionHidden: vi.fn(),
	setSessionArchived: vi.fn()
}));

const ORG = '22222222-2222-4222-8222-222222222222';
const project = { id: PID, name: 'Research', slug: 'research', organization_slug: 'default', organization_id: ORG } as Project;
const as = (role: string, domain = PID): Me => ({ id: 'u', roles: [{ role, domain }] }) as unknown as Me;
const conv = (id: string, status: string, title: string, extra: Partial<Session> = {}): Session =>
	({ id, status, title, project_id: PID, created_by: 'u', created_at: '2026-11-20T10:00:00Z', updated_at: '2026-11-21T10:00:00Z', ...extra }) as Session;
const A = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa';
const B = 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb';
const C = 'cccccccc-cccc-4ccc-8ccc-cccccccccccc';

function setUrl(search: string) {
	window.history.replaceState({}, '', `/projects/research/sessions${search}`);
}
const rowOf = (title: string | RegExp) => screen.getByRole('link', { name: title }).closest('tr') as HTMLElement;

beforeEach(() => {
	cleanup();
	setUrl('');
	vi.useFakeTimers({ toFake: ['Date'], now: Date.parse('2026-11-21T12:00:00Z') });
	vi.mocked(goto).mockReset();
	vi.mocked(getMe).mockReset().mockResolvedValue(as('Contributor'));
	vi.mocked(listUsers).mockReset().mockResolvedValue([]);
	vi.mocked(listSessionPage).mockReset();
	vi.mocked(resumeSession).mockReset();
	vi.mocked(dismissSession).mockReset();
	vi.mocked(setSessionHidden).mockReset().mockResolvedValue(undefined);
	vi.mocked(setSessionArchived).mockReset().mockResolvedValue(undefined);
});

describe('project sessions table (IMM-3331)', () => {
	it('builds the project page path from the slug', () => {
		expect(projectPageHref(project)).toBe('/projects/research/sessions?org=default');
	});

	it('is one table with a header row of columns, a row per session and no Active/Closed lists', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({
			sessions: [conv(A, 'idle', 'Alpha', { branch: 'feat/a', participant_ids: ['u', 'v', 'w'] }), conv(B, 'stopped', 'Beta')]
		});
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Alpha' });
		const table = screen.getByRole('table', { name: 'Sessions' });
		const heads = within(table).getAllByRole('columnheader').map((h) => h.textContent?.trim());
		expect(heads).toEqual(['Title', 'Status', 'Owner', 'Participants', 'Branch / PR', 'Last activity', 'Created', 'Actions']);
		for (const h of within(table).getAllByRole('columnheader')) expect(h.getAttribute('scope')).toBe('col');
		expect(screen.queryByRole('region', { name: /sessions$/ })).toBeNull();
		expect(within(rowOf('Alpha')).getByText('idle')).toBeTruthy();
		expect(rowOf('Alpha').textContent).toContain('feat/a');
		expect(within(rowOf('Alpha')).getByText('3')).toBeTruthy();
		// A closed session is in the same table, with its status.
		expect(within(rowOf('Beta')).getByText('stopped')).toBeTruthy();
		expect(listSessionPage).toHaveBeenCalledWith(undefined, PID, { limit: 25 });
	});

	it('keeps every row on one line: cells do not wrap and truncate with the full text in a title', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'idle', 'A very long title '.repeat(10))] });
		const { container } = render(ProjectSessions, { project });
		await screen.findByRole('table', { name: 'Sessions' });
		const link = await screen.findByRole('link', { name: /A very long title/ });
		expect(link.getAttribute('title')).toContain('A very long title');
		expect(link.closest('.cell')).not.toBeNull();
		const css = source;
		const cell = css.match(/\.cell\s*\{([^}]*)\}/)![1];
		expect(cell).toContain('white-space: nowrap');
		expect(cell).toContain('text-overflow: ellipsis');
		expect(cell).toContain('overflow: hidden');
		expect(container.querySelectorAll('tbody tr').length).toBe(1);
	});

	it('scrolls the table sideways inside its box at a phone width, never the page (the shared SettingsTable)', () => {
		const css = tableSource.match(/\n\t\.settings-scroll\s*\{([^}]*)\}\n\n\t\.settings-row/)![1];
		expect(css).toContain('overflow-x: auto');
		expect(tableSource.match(/\.settings-table\s*\{([^}]*)\}/)![1]).toContain('min-width: 0');
	});

	it('finds a closed session with the Status filter, asks the API and puts it in the URL', async () => {
		vi.mocked(listSessionPage).mockResolvedValueOnce({ sessions: [conv(A, 'idle', 'Alpha')] });
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Alpha' });
		vi.mocked(listSessionPage).mockResolvedValueOnce({ sessions: [conv(B, 'stopped', 'Old one')] });
		await fireEvent.click(screen.getByRole('checkbox', { name: 'stopped' }));
		await screen.findByRole('link', { name: 'Old one' });
		expect(listSessionPage).toHaveBeenLastCalledWith(undefined, PID, { limit: 25, statuses: ['stopped'] });
		expect(vi.mocked(goto).mock.lastCall?.[0]).toBe('/projects/research/sessions?status=stopped');
		expect(screen.queryByRole('link', { name: 'Alpha' })).toBeNull();
	});

	it('filters by owner and by title or branch text, and Clear drops them all', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'idle', 'Alpha', { created_by: 'user:sam' })] });
		vi.mocked(listUsers).mockResolvedValue([{ subject: 'user:sam', name: 'Sam' } as never]);
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Alpha' });
		await screen.findByRole('option', { name: 'Sam' });
		await fireEvent.change(screen.getByLabelText('Filter by owner'), { target: { value: 'user:sam' } });
		await waitFor(() => expect(listSessionPage).toHaveBeenLastCalledWith(undefined, PID, { limit: 25, owner: 'user:sam' }));
		const q = screen.getByLabelText('Filter by title or branch') as HTMLInputElement;
		await fireEvent.input(q, { target: { value: ' billing ' } });
		await fireEvent.change(q);
		await waitFor(() => expect(listSessionPage).toHaveBeenLastCalledWith(undefined, PID, { limit: 25, owner: 'user:sam', q: 'billing' }));
		expect(vi.mocked(goto).mock.lastCall?.[0]).toBe('/projects/research/sessions?owner=user%3Asam&q=billing');
		await fireEvent.click(screen.getByRole('button', { name: 'Clear' }));
		await waitFor(() => expect(listSessionPage).toHaveBeenLastCalledWith(undefined, PID, { limit: 25 }));
		expect(vi.mocked(goto).mock.lastCall?.[0]).toBe('/projects/research/sessions');
	});

	it('starts from the filters and the page in the URL', async () => {
		setUrl('?status=stopped,failed&owner=u&q=x&cursor=abc&org=default');
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(B, 'stopped', 'Beta')] });
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Beta' });
		expect(listSessionPage).toHaveBeenCalledWith(undefined, PID, { limit: 25, cursor: 'abc', statuses: ['stopped', 'failed'], owner: 'u', q: 'x' });
		expect((screen.getByRole('checkbox', { name: 'stopped' }) as HTMLInputElement).checked).toBe(true);
		expect((screen.getByLabelText('Filter by title or branch') as HTMLInputElement).value).toBe('x');
	});

	it('pages with the API cursor: Next sends it, Previous goes back, and the cursor is in the URL', async () => {
		vi.mocked(listSessionPage)
			.mockResolvedValueOnce({ sessions: [conv(A, 'idle', 'Alpha')], next_cursor: 'c1' })
			.mockResolvedValueOnce({ sessions: [conv(B, 'idle', 'Beta')] })
			.mockResolvedValueOnce({ sessions: [conv(A, 'idle', 'Alpha')], next_cursor: 'c1' });
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Alpha' });
		expect((screen.getByRole('button', { name: 'Previous' }) as HTMLButtonElement).disabled).toBe(true);
		await fireEvent.click(screen.getByRole('button', { name: 'Next' }));
		await screen.findByRole('link', { name: 'Beta' });
		expect(listSessionPage).toHaveBeenLastCalledWith(undefined, PID, { limit: 25, cursor: 'c1' });
		expect(vi.mocked(goto).mock.lastCall?.[0]).toBe('/projects/research/sessions?cursor=c1');
		expect((screen.getByRole('button', { name: 'Next' }) as HTMLButtonElement).disabled).toBe(true);
		await fireEvent.click(screen.getByRole('button', { name: 'Previous' }));
		await screen.findByRole('link', { name: 'Alpha' });
		expect(listSessionPage).toHaveBeenLastCalledWith(undefined, PID, { limit: 25 });
	});

	it('says so when there are none, when no row matches the filters, and when the sessions cannot be read', async () => {
		vi.mocked(listSessionPage).mockResolvedValueOnce({ sessions: [] });
		render(ProjectSessions, { project });
		await screen.findByText('This project has no sessions yet.');
		vi.mocked(listSessionPage).mockResolvedValueOnce({ sessions: [] });
		await fireEvent.click(screen.getByRole('checkbox', { name: 'failed' }));
		await screen.findByText('No sessions match these filters.');
		cleanup();
		vi.mocked(listSessionPage).mockRejectedValue(new ApiError(404, 'GET', { status: 404, title: 'x' } as never));
		render(ProjectSessions, { project });
		expect((await screen.findByRole('alert')).textContent).toContain('No such project');
	});
});

describe('opening, resuming and dismissing', () => {
	it('opening an active session goes to the Sessions page with it selected', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'running', 'Alpha')] });
		render(ProjectSessions, { project });
		await fireEvent.click(await screen.findByRole('link', { name: 'Alpha' }));
		await waitFor(() => expect(goto).toHaveBeenCalledWith(`/?session=${A}`));
		expect(resumeSession).not.toHaveBeenCalled();
	});

	it('resumes a stopped session, then opens it', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(B, 'stopped', 'Beta')] });
		let resumed = false;
		vi.mocked(resumeSession).mockImplementation(async () => ((resumed = true), {} as never));
		vi.mocked(goto).mockImplementation(async () => {
			if (String(vi.mocked(goto).mock.lastCall?.[0]).startsWith('/?session')) expect(resumed).toBe(true);
		});
		render(ProjectSessions, { project });
		await fireEvent.click(await screen.findByRole('link', { name: 'Beta' }));
		await waitFor(() => expect(goto).toHaveBeenCalledWith(`/?session=${B}`));
		expect(resumeSession).toHaveBeenCalledWith(expect.anything(), PID, B);
	});

	it('a refused resume (409) says why on its row and stays on the page', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(B, 'stopped', 'Beta')] });
		vi.mocked(resumeSession).mockRejectedValue(new ApiError(409, 'POST', { status: 409, title: 'x', detail: 'no' } as never));
		render(ProjectSessions, { project });
		await fireEvent.click(await screen.findByRole('link', { name: 'Beta' }));
		expect((await screen.findByRole('alert')).textContent).toBeTruthy();
		expect(goto).not.toHaveBeenCalledWith(`/?session=${B}`);
	});

	it('does not resume for a reader without AgentMessages: Create, and says why', async () => {
		vi.mocked(getMe).mockResolvedValue(as('Reader'));
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'idle', 'Alpha'), conv(B, 'stopped', 'Beta')] });
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Alpha' });
		await waitFor(() => expect(screen.getByRole('link', { name: /Beta/ }).getAttribute('aria-disabled')).toBe('true'));
		expect(screen.getByRole('link', { name: /Beta/ }).getAttribute('title')).toContain('you cannot resume');
		await fireEvent.click(screen.getByRole('link', { name: /Beta/ }));
		expect(resumeSession).not.toHaveBeenCalled();
	});

	it('says why a failed session failed, and Dismiss marks it handled; a caller who cannot stop gets no button', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(C, 'failed', 'Gamma', { summary: { end_reason: 'out_of_memory' } as never })] });
		vi.mocked(dismissSession).mockResolvedValue({} as never);
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Gamma' });
		expect(within(rowOf('Gamma')).getByText('Failed: out of memory')).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Dismiss Gamma' }));
		await waitFor(() => expect(dismissSession).toHaveBeenCalledWith(expect.anything(), PID, C));
		await waitFor(() => expect(screen.queryByRole('button', { name: 'Dismiss Gamma' })).toBeNull());
		cleanup();
		vi.mocked(getMe).mockResolvedValue(as('Reader'));
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Gamma' });
		expect(screen.queryByRole('button', { name: /Dismiss/ })).toBeNull();
	});

	it('says Starting for a session whose harness has not connected, and flags an idle one whose last turn failed', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({
			sessions: [conv(A, 'running', 'Alpha', { starting: true }), conv(B, 'idle', 'Beta', { last_turn_failed: true } as never)]
		});
		render(ProjectSessions, { project });
		await screen.findByRole('link', { name: 'Alpha' });
		expect(within(rowOf('Alpha')).getByText('Starting')).toBeTruthy();
		expect(within(rowOf('Beta')).getByText(/idle/).textContent).not.toBe('idle');
	});

	it('offers New session, with the project preselected, only to who may start one', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [] });
		render(ProjectSessions, { project });
		expect((await screen.findByRole('link', { name: 'New session' })).getAttribute('href')).toContain(PID);
		cleanup();
		vi.mocked(getMe).mockResolvedValue(as('Reader'));
		render(ProjectSessions, { project });
		await screen.findByText('This project has no sessions yet.');
		await waitFor(() => expect(screen.queryByRole('link', { name: 'New session' })).toBeNull());
	});
});

// IMM-3327: Hide and Archive replace Delete on a row; Show hidden and Show archived read the list again.
describe('hide and archive in the project sessions list (IMM-3327)', () => {
	it('has no Delete; Hide removes the row and calls the hide route, and Undo brings it back', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'idle', 'Alpha'), conv(B, 'idle', 'Beta')] });
		render(ProjectSessions, { project });
		await screen.findByText('Alpha');
		expect(screen.queryByRole('button', { name: /Delete/ })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Hide Alpha' }));
		expect(screen.queryByText('Alpha')).toBeNull();
		await waitFor(() => expect(setSessionHidden).toHaveBeenCalledWith(expect.anything(), PID, A, true));
		await fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));
		await waitFor(() => expect(setSessionHidden).toHaveBeenLastCalledWith(expect.anything(), PID, A, false));
		await screen.findByText('Alpha');
	});

	it('puts the row back with a message when the hide fails', async () => {
		vi.mocked(setSessionHidden).mockRejectedValue(new Error('offline'));
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'idle', 'Alpha')] });
		render(ProjectSessions, { project });
		await fireEvent.click(await screen.findByRole('button', { name: 'Hide Alpha' }));
		expect((await screen.findByRole('alert')).textContent).toMatch(/Could not change Alpha/);
		expect(screen.getByText('Alpha')).toBeTruthy();
	});

	it('offers Archive only to a Project Manager, after a confirm', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'idle', 'Alpha')] });
		render(ProjectSessions, { project });
		await screen.findByText('Alpha');
		expect(screen.queryByRole('button', { name: 'Archive Alpha' })).toBeNull();
		cleanup();
		vi.mocked(getMe).mockResolvedValue(as('Project Manager'));
		render(ProjectSessions, { project });
		await fireEvent.click(await screen.findByRole('button', { name: 'Archive Alpha' }));
		const dialog = within(await screen.findByRole('alertdialog'));
		expect(dialog.getByText(/Archive for everyone in the project\?/)).toBeTruthy();
		expect(setSessionArchived).not.toHaveBeenCalled();
		await fireEvent.click(dialog.getByRole('button', { name: 'Archive' }));
		await waitFor(() => expect(setSessionArchived).toHaveBeenCalledWith(expect.anything(), PID, A, true));
		expect(screen.queryByText('Alpha')).toBeNull();
	});

	it('Show hidden and Show archived read the list with hidden and archived, mark the rows and offer Unhide and Unarchive', async () => {
		vi.mocked(getMe).mockResolvedValue(as('Project Manager'));
		vi.mocked(listSessionPage).mockResolvedValueOnce({ sessions: [conv(A, 'idle', 'Alpha')] });
		render(ProjectSessions, { project });
		await screen.findByText('Alpha');
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'idle', 'Alpha'), { ...conv(B, 'idle', 'Beta'), hidden: true } as never, { ...conv(C, 'idle', 'Gamma'), archived: true } as never] });
		await fireEvent.click(screen.getByRole('checkbox', { name: 'Show hidden' }));
		await fireEvent.click(screen.getByRole('checkbox', { name: 'Show archived' }));
		await waitFor(() => expect(listSessionPage).toHaveBeenLastCalledWith(undefined, PID, { limit: 25, hidden: true, archived: true }));
		await screen.findByText('Beta');
		expect(screen.getAllByTestId('row-flag').map((f) => f.textContent)).toEqual(['Hidden', 'Archived']);
		await fireEvent.click(screen.getByRole('button', { name: 'Unhide Beta' }));
		await waitFor(() => expect(setSessionHidden).toHaveBeenCalledWith(expect.anything(), PID, B, false));
		await fireEvent.click(screen.getByRole('button', { name: 'Unarchive Gamma' }));
		await waitFor(() => expect(setSessionArchived).toHaveBeenCalledWith(expect.anything(), PID, C, false));
	});

	it('keeps Dismiss for a failed session', async () => {
		vi.mocked(listSessionPage).mockResolvedValue({ sessions: [conv(A, 'failed', 'Broken')] });
		render(ProjectSessions, { project });
		expect(await screen.findByRole('button', { name: 'Dismiss Broken' })).toBeTruthy();
	});
});

import { tick } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { ApiError } from '$lib/api';
import { goto } from '$app/navigation';
import { page } from '$app/state';
import { parseListFilters } from '$lib/sessionFilters';
import { SessionSelection } from '$lib/sessionSelection.svelte';
import { sessionViewOptions } from '$lib/sessionViewOptions.svelte';
import { newSessionAsk } from '$lib/sessionsStore.svelte';
import { registerGoTo } from '$lib/goTo';
import { workflowRunsRegistry } from '$lib/api/workflowRuns';
import SessionsPaneHeader from './SessionsPaneHeader.svelte';
import headerSource from './SessionsPaneHeader.svelte?raw';
import { SessionLabels } from '$lib/sessionLabels.svelte';
import { fakeLabelsApi } from '$lib/testing/labelsFixtures';
import { sessionRow } from '$lib/testing/sessionFixtures';

// The + button of the sessions pane (IMM-3172): a menu with New session and Run workflow for a person who may run
// workflows in some project, the plain New session link for everyone else.
vi.mock('$app/state', () => ({ page: { url: new URL('https://huddle.test/') } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn(async () => {}) }));
vi.mock('$lib/api/workflowRuns', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, workflowRunsRegistry: vi.fn() };
});

const runnable = [{ id: 'p-1', name: 'Web', slug: 'web', organization_slug: 'acme' }];
const wf = { id: 'w-1', name: 'Issue flow', inputs: [{ name: 'issue', label: 'Issue id', required: true, description: '' }] };
const runs = { workflows: vi.fn(), start: vi.fn() };

beforeEach(() => {
	vi.clearAllMocks();
	newSessionAsk.pending = false;
	runs.workflows.mockResolvedValue([wf]);
	vi.mocked(workflowRunsRegistry).mockReturnValue(runs as never);
});
afterEach(cleanup);

const show = (o: Record<string, unknown> = {}) =>
	render(SessionsPaneHeader, {
		props: {
			filters: parseListFilters(new URLSearchParams()),
			sort: 'recent',
			rows: [],
			shown: [],
			orgs: [],
			projects: [],
			multiOrg: false,
			selection: new SessionSelection(),
			perms: {},
			...o
		} as never
	});

describe('the + button', () => {
	it('is the plain New session link for someone who cannot run workflows', () => {
		show();
		const link = screen.getByRole('link', { name: 'New session' });
		expect(link.getAttribute('href')).toBe('/?new=1');
		expect(screen.queryByRole('button', { name: 'New' })).toBeNull();
	});

	it('is a menu with New session and Run workflow for someone who can', async () => {
		show({ runnable });
		const plus = screen.getByRole('button', { name: 'New' });
		expect(plus.getAttribute('aria-haspopup')).toBe('menu');
		await fireEvent.click(plus);
		const menu = screen.getByRole('menu', { name: 'New' });
		const items = within(menu).getAllByRole('menuitem');
		expect(items.map((i) => i.textContent)).toEqual(['New session', 'Run workflow']);
		expect(within(menu).getByRole('menuitem', { name: 'New session' }).getAttribute('href')).toBe('/?new=1');
		await fireEvent.click(items[0]);
		expect(newSessionAsk.pending).toBe(true);
		expect(screen.queryByRole('menu', { name: 'New' })).toBeNull();
	});

	it('Run workflow lists the project’s workflows, and starting a run opens its page', async () => {
		runs.start.mockResolvedValue({ id: 'r-9', status: 'pending' });
		show({ runnable });
		await fireEvent.click(screen.getByRole('button', { name: 'New' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Run workflow' }));
		await waitFor(() => expect(runs.workflows).toHaveBeenCalled());
		expect(workflowRunsRegistry).toHaveBeenCalledWith('p-1');
		await fireEvent.click(await screen.findByRole('button', { name: 'Issue flow' }));
		const form = await screen.findByRole('alertdialog');
		await fireEvent.input(within(form).getByLabelText(/Issue id/), { target: { value: 'IMM-7' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Start run' }));
		await waitFor(() => expect(runs.start).toHaveBeenCalledWith('w-1', { issue: 'IMM-7' }));
		await waitFor(() => expect(goto).toHaveBeenCalledWith('/?run=r-9&run_project=p-1'));
		expect(goto).not.toHaveBeenCalledWith(expect.stringContaining('/projects/'));
	});

	it('starting a run from a session page shows the run in the dashboard, not Settings', async () => {
		(page as { url: URL }).url = new URL('https://huddle.test/?session=s-1&label=l-1');
		runs.start.mockResolvedValue({ id: 'r-9', status: 'pending' });
		show({ runnable });
		await fireEvent.click(screen.getByRole('button', { name: 'New' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Run workflow' }));
		await fireEvent.click(await screen.findByRole('button', { name: 'Issue flow' }));
		const form = await screen.findByRole('alertdialog');
		await fireEvent.input(within(form).getByLabelText(/Issue id/), { target: { value: 'IMM-7' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Start run' }));
		await waitFor(() => expect(goto).toHaveBeenCalledWith('/?run=r-9&run_project=p-1&label=l-1'));
		expect(goto).toHaveBeenCalledTimes(1);
		(page as { url: URL }).url = new URL('https://huddle.test/');
	});

	it('asks for the project only when there are several', async () => {
		show({ runnable: [...runnable, { id: 'p-2', name: 'Docs', slug: 'docs', organization_slug: 'acme' }] });
		await fireEvent.click(screen.getByRole('button', { name: 'New' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Run workflow' }));
		await fireEvent.change(await screen.findByLabelText('Project'), { target: { value: 'p-2' } });
		await waitFor(() => expect(workflowRunsRegistry).toHaveBeenCalledWith('p-2'));
	});

	it('starts on the page’s project filter when it is a runnable project', async () => {
		show({
			filters: { ...parseListFilters(new URLSearchParams()), project: 'p-2' },
			projects: [{ id: 'p-2', name: 'Docs', slug: 'docs', organization_id: 'o-1', organization_slug: 'acme' }],
			runnable: [...runnable, { id: 'p-2', name: 'Docs', slug: 'docs', organization_slug: 'acme' }]
		});
		await fireEvent.click(screen.getByRole('button', { name: 'New' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Run workflow' }));
		await waitFor(() => expect(workflowRunsRegistry).toHaveBeenCalledWith('p-2'));
		expect(workflowRunsRegistry).not.toHaveBeenCalledWith('p-1');
	});

	it('keeps a refused start (422) in the form as an alert and goes nowhere', async () => {
		runs.start.mockRejectedValue(new ApiError(422, 'POST x', { type: 'about:blank', detail: 'workflow cannot start' }));
		show({ runnable });
		await fireEvent.click(screen.getByRole('button', { name: 'New' }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Run workflow' }));
		await fireEvent.click(await screen.findByRole('button', { name: 'Issue flow' }));
		const form = await screen.findByRole('alertdialog');
		await fireEvent.input(within(form).getByLabelText(/Issue id/), { target: { value: 'IMM-7' } });
		await fireEvent.click(within(form).getByRole('button', { name: 'Start run' }));
		expect(await within(form).findByRole('alert')).toBeTruthy();
		expect(goto).not.toHaveBeenCalled();
	});

	it('Escape closes the menu and returns focus to +', async () => {
		show({ runnable });
		const plus = screen.getByRole('button', { name: 'New' });
		await fireEvent.click(plus);
		await fireEvent.keyDown(screen.getByRole('menu', { name: 'New' }), { key: 'Escape' });
		expect(screen.queryByRole('menu', { name: 'New' })).toBeNull();
		await waitFor(() => expect(document.activeElement).toBe(plus));
	});

	it('cancelling the run form returns focus to +', async () => {
		show({ runnable });
		const plus = screen.getByRole('button', { name: 'New' });
		await fireEvent.click(plus);
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Run workflow' }));
		await fireEvent.click(await screen.findByRole('button', { name: 'Issue flow' }));
		await fireEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }));
		await waitFor(() => expect(document.activeElement).toBe(plus));
	});
});

// IMM-3306: one row with search, Filter, Sort, New, Settings and the avatar; focusing the search widens it.
describe('the header row', () => {
	const me = { id: 'u-1', email: 'a@b.test', name: 'Ada', roles: [] };
	const tools = () => screen.getByTestId('header-tools');

	it('renders search, Filter, Sort, New, Settings and the avatar in one row', () => {
		show({ me, settingsHref: '/settings' });
		const bar = screen.getByTestId('sessions-pane-header').querySelector('.bar') as HTMLElement;
		expect(within(bar).getByRole('searchbox')).toBeTruthy();
		for (const name of ['Filters', 'View options']) expect(within(bar).getByRole('button', { name })).toBeTruthy();
		expect(within(bar).getByRole('link', { name: 'New session' })).toBeTruthy();
		expect(within(bar).getByRole('link', { name: 'Settings' }).getAttribute('href')).toBe('/settings');
		expect(within(bar).getByRole('button', { name: /account|ada/i })).toBeTruthy();
	});

	// IMM-3497: the tools keep their priority order, and a narrow pane crops them instead of wrapping.
	it('orders the tools by priority, since a narrow pane crops from the right: New, Go to, bell, Filters, View options, Settings, avatar', () => {
		show({ me, settingsHref: '/settings' });
		const row = Array.from(tools().querySelectorAll('a[aria-label], button[aria-label]')).map((e) => e.getAttribute('aria-label') ?? '');
		const names = row.filter((n) => !n.startsWith('Clear'));
		expect(names.map((n) => n.replace(/^Notifications.*/, 'Notifications').replace(/^Filters.*/, 'Filters'))).toEqual(['New session', 'Go to...', 'Notifications', 'Filters', 'View options', 'Settings', 'Account menu']);
	});

	it('keeps the header row on one line and clips what does not fit, with the search giving way first', () => {
		const rule = (sel: string) => {
			const at = headerSource.indexOf(`\t${sel} {`);
			expect(at).toBeGreaterThan(-1);
			return headerSource.slice(at, headerSource.indexOf('}', at));
		};
		const bar = rule('.bar');
		expect(bar).toContain('flex-wrap: nowrap');
		expect(bar).toMatch(/clip-path:\s*inset\(/);
		expect(bar).toContain('min-width: 0');
		expect(rule('.search')).toContain('min-width: 0');
		expect(rule('.tools')).toContain('flex: none');
	});

	it('has Go to... between + and the gear, with the compass glyph, and it opens the switcher (IMM-3325)', async () => {
		show({ me, settingsHref: '/settings' });
		const bar = screen.getByTestId('sessions-pane-header').querySelector('.bar') as HTMLElement;
		const goTo = within(bar).getByRole('button', { name: 'Go to...' });
		const plus = within(bar).getByRole('link', { name: 'New session' });
		const gear = within(bar).getByRole('link', { name: 'Settings' });
		expect(plus.compareDocumentPosition(goTo) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(goTo.compareDocumentPosition(gear) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		// Not the magnifier the search field uses.
		expect(goTo.querySelector('svg')!.innerHTML).not.toContain('cx="11"');
		expect(goTo.getAttribute('aria-keyshortcuts')).toMatch(/\+K$/);
		const opened = vi.fn();
		const stop = registerGoTo(opened);
		await fireEvent.click(goTo);
		expect(opened).toHaveBeenCalledTimes(1);
		stop();
	});

	it('focusing the search widens it and hides the buttons; blur and Escape bring them back', async () => {
		show({ me });
		const bar = screen.getByTestId('sessions-pane-header').querySelector('.bar') as HTMLElement;
		const box = screen.getByRole('searchbox');
		expect(bar.classList.contains('searching')).toBe(false);
		await fireEvent.focus(box);
		expect(bar.classList.contains('searching')).toBe(true);
		expect(tools()).toBeTruthy();
		await fireEvent.blur(box);
		expect(bar.classList.contains('searching')).toBe(false);
		box.focus();
		await tick();
		expect(bar.classList.contains('searching')).toBe(true);
		await fireEvent.keyDown(box, { key: 'Escape' });
		await tick();
		expect(document.activeElement).not.toBe(box);
		expect(bar.classList.contains('searching')).toBe(false);
	});

	it('the cancel button clears, blurs and collapses the search (IMM-3614)', async () => {
		show({ me });
		const bar = screen.getByTestId('sessions-pane-header').querySelector('.bar') as HTMLElement;
		const box = screen.getByRole('searchbox') as HTMLInputElement;
		expect(screen.queryByRole('button', { name: 'Cancel search' })).toBeNull();
		box.focus();
		await tick();
		await fireEvent.input(box, { target: { value: 'abc' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Cancel search' }));
		await tick();
		expect(box.value).toBe('');
		expect(document.activeElement).not.toBe(box);
		expect(bar.classList.contains('searching')).toBe(false);
		expect(screen.queryByRole('button', { name: 'Cancel search' })).toBeNull();
	});

	it('Escape clears the query too (IMM-3614)', async () => {
		show({ me });
		const box = screen.getByRole('searchbox') as HTMLInputElement;
		box.focus();
		await fireEvent.input(box, { target: { value: 'abc' } });
		await fireEvent.keyDown(box, { key: 'Escape' });
		await tick();
		expect(box.value).toBe('');
		expect(document.activeElement).not.toBe(box);
	});

	it('each button runs the same handler as before', async () => {
		show({ me });
		await fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
		expect(screen.getByRole('group', { name: 'Filters' })).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'View options' }));
		expect(screen.getByRole('menu', { name: 'View options' })).toBeTruthy();
		await fireEvent.click(screen.getByRole('link', { name: 'New session' }));
		expect(newSessionAsk.pending).toBe(true);
		await fireEvent.click(screen.getByRole('button', { name: /account|ada/i }));
		expect(screen.getByTestId('avatar-panel')).toBeTruthy();
	});

	// IMM-3130: Group by date is a checkbox in the View options menu, off by default, and a click turns it on and off.
	it('toggles Group by date from the View options menu', async () => {
		sessionViewOptions.reset();
		show({ me });
		await fireEvent.click(screen.getByRole('button', { name: 'View options' }));
		const item = screen.getByRole('menuitemcheckbox', { name: 'Group by date' });
		expect(item.getAttribute('aria-checked')).toBe('false');
		await fireEvent.click(item);
		expect(screen.getByRole('menuitemcheckbox', { name: 'Group by date' }).getAttribute('aria-checked')).toBe('true');
		expect(sessionViewOptions.groupByDate()).toBe(true);
		await fireEvent.click(screen.getByRole('menuitemcheckbox', { name: 'Group by date' }));
		expect(sessionViewOptions.groupByDate()).toBe(false);
		sessionViewOptions.reset();
	});
});

// IMM-3302: the label filter lives under the Filter button, with the other filters, in the address.
describe('the label filter', () => {
	afterEach(() => {
		(page as { url: URL }).url = new URL('https://huddle.test/');
	});
	const rows = [
		{ id: 'a', project: { id: 'p-1', name: 'Web', slug: 'web' }, organization: { id: 'o-1', name: 'Acme', slug: 'acme' } },
		{ id: 'b', project: { id: 'p-2', name: 'Site', slug: 'site' }, organization: { id: 'o-1', name: 'Acme', slug: 'acme' } }
	];
	const labelsOf = async (projects: Record<string, { id: string; name: string; color: string }[]>) => {
		const store = new SessionLabels({
			api: fakeLabelsApi({ list: vi.fn(async (p: string) => (projects[p] ?? []).map((l) => ({ ...l, project_id: p }))) })
		});
		await store.sync(rows as never);
		return store;
	};
	const bug = { id: 'l-1', name: 'bug', color: 'red' };
	const idea = { id: 'l-2', name: 'idea', color: 'blue' };

	it('is under the Filter button, listing the labels of the visible projects with their project when several have some', async () => {
		const labels = await labelsOf({ 'p-1': [bug], 'p-2': [idea], 'p-9': [{ id: 'l-9', name: 'elsewhere', color: 'gray' }] });
		show({ rows, labels });
		expect(screen.queryByTestId('label-filter')).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
		const group = within(screen.getByTestId('label-filter'));
		expect(group.getAllByRole('checkbox').map((c) => c.parentElement?.textContent?.trim())).toEqual(['bug Web', 'idea Site']);
	});

	it('writes the ticked labels to the address, and shows them ticked and counted from it', async () => {
		const labels = await labelsOf({ 'p-1': [bug], 'p-2': [idea] });
		const view = show({ rows, labels });
		await fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
		await fireEvent.click(screen.getByRole('checkbox', { name: /bug/ }));
		expect(goto).toHaveBeenCalledWith('/?label=l-1', expect.anything());
		(page as { url: URL }).url = new URL('https://huddle.test/?label=l-1');
		await view.rerender({ filters: parseListFilters(new URLSearchParams('label=l-1')) } as never);
		expect((screen.getByRole('checkbox', { name: /bug/ }) as HTMLInputElement).checked).toBe(true);
		expect(screen.getByRole('button', { name: 'Filters, 1 active' })).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
		expect(goto).toHaveBeenLastCalledWith('/', expect.anything());
		(page as { url: URL }).url = new URL('https://huddle.test/');
	});

	it('is not there when no listed project has a label', async () => {
		show({ rows, labels: await labelsOf({}) });
		await fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
		expect(screen.queryByTestId('label-filter')).toBeNull();
	});
});

// IMM-3327: Show hidden and Show archived bring hidden and archived rows back, through the address like the other filters.
describe('the hidden and archived filters', () => {
	afterEach(() => {
		(page as { url: URL }).url = new URL('https://huddle.test/');
	});

	it('are under the Filter button, write hidden and archived to the address and count as filters', async () => {
		const view = show();
		await fireEvent.click(screen.getByRole('button', { name: 'Filters' }));
		const group = within(screen.getByTestId('show-filter'));
		await fireEvent.click(group.getByRole('checkbox', { name: 'Show hidden' }));
		expect(goto).toHaveBeenCalledWith('/?hidden=1', expect.anything());
		(page as { url: URL }).url = new URL('https://huddle.test/?hidden=1');
		await view.rerender({ filters: parseListFilters(new URLSearchParams('hidden=1')) } as never);
		expect((group.getByRole('checkbox', { name: 'Show hidden' }) as HTMLInputElement).checked).toBe(true);
		expect(screen.getByRole('button', { name: 'Filters, 1 active' })).toBeTruthy();
		await fireEvent.click(group.getByRole('checkbox', { name: 'Show archived' }));
		expect(goto).toHaveBeenLastCalledWith('/?hidden=1&archived=1', expect.anything());
		await fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
		expect(goto).toHaveBeenLastCalledWith('/', expect.anything());
	});
});

describe('the holding pods chip (IMM-3640)', () => {
	const held = (id: string) => ({ ...sessionRow({ id, status: 'idle', state: 'idle' }), harness_live: true });
	it('is absent with no idle session holding a pod', () => {
		show({ rows: [sessionRow({ id: 'a', status: 'idle', state: 'idle' })] });
		expect(screen.queryByTestId('holding-chip')).toBeNull();
	});

	it('says how many hold pods and, pressed, filters the list to them through the URL', async () => {
		show({ rows: [held('a'), held('b'), sessionRow({ id: 'c', status: 'idle', state: 'idle' })] });
		const chip = screen.getByTestId('holding-chip');
		expect(chip.textContent?.trim()).toBe('2 holding pods');
		expect(chip.getAttribute('aria-pressed')).toBe('false');
		await fireEvent.click(chip);
		expect(goto).toHaveBeenCalledWith('/?pods=1', expect.anything());
	});

	it('says "1 holding pod" in the singular', () => {
		show({ rows: [held('a')] });
		expect(screen.getByTestId('holding-chip').textContent?.trim()).toBe('1 holding pod');
	});
});

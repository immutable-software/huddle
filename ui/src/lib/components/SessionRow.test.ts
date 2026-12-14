import { describe, it, expect, afterEach, vi } from 'vitest';
import { cleanup, render, screen, fireEvent } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';

import { userDirectory } from '$lib/userDirectory.svelte';
import SessionRow from './SessionRow.svelte';
import WorkflowRunRow from './WorkflowRunRow.svelte';

const snip = (text: string) => createRawSnippet(() => ({ render: () => `<span>${text}</span>` }));
const base = { name: 'Fix the avatar', href: '/?session=s1' };
afterEach(cleanup);

describe('SessionRow (IMM-3305)', () => {
	it('shows the name and the last message on one truncated line', () => {
		render(SessionRow, { ...base, lastMessage: 'Please look at the PR', participants: ['u-1'] });
		expect(screen.getByText('Fix the avatar')).toBeTruthy();
		const last = screen.getByTestId('row-last-message');
		expect(last.textContent).toBe('Please look at the PR');
		expect(last.getAttribute('title')).toBe('Please look at the PR');
	});

	it('leaves the last message line out when there is none', () => {
		render(SessionRow, base);
		expect(screen.queryByTestId('row-last-message')).toBeNull();
	});

	it('stacks avatars for several participants and shows one for a single person', () => {
		const { unmount } = render(SessionRow, { ...base, participants: ['u-1'] });
		expect(screen.getAllByTestId('row-avatar')).toHaveLength(1);
		unmount();
		render(SessionRow, { ...base, participants: ['u-1', 'u-2', 'u-3', 'u-4', 'u-5'] });
		expect(screen.getAllByTestId('row-avatar')).toHaveLength(3);
		expect(screen.getByTestId('row-avatar-more').textContent).toBe('+2');
	});

	it('opens the session on a click and has no > button on desktop', async () => {
		const onopen = vi.fn((e: MouseEvent) => e.preventDefault());
		render(SessionRow, { ...base, onopen });
		await fireEvent.click(screen.getByRole('link', { name: /Fix the avatar/ }));
		expect(onopen).toHaveBeenCalledOnce();
		expect(screen.queryByTestId('row-open')).toBeNull();
	});

	it('on a phone shows a > mark inside the row link, not a second link, and no chips', async () => {
		const onopen = vi.fn((e: MouseEvent) => e.preventDefault());
		render(SessionRow, { ...base, mobile: true, onopen, chips: snip('PR 233'), actions: snip('Pin') });
		const row = screen.getByRole('link', { name: /Fix the avatar/ });
		expect(row.getAttribute('href')).toBe('/?session=s1');
		expect(screen.getAllByRole('link')).toHaveLength(1);
		const mark = screen.getByTestId('row-open');
		expect(mark.getAttribute('aria-hidden')).toBe('true');
		expect(row.contains(mark)).toBe(true);
		await fireEvent.click(mark);
		expect(onopen).toHaveBeenCalledOnce();
		expect(screen.queryByTestId('row-chips')).toBeNull();
		expect(screen.queryByTestId('row-actions')).toBeNull();
	});

	it('renders the chips and actions slots on desktop', () => {
		render(SessionRow, { ...base, chips: snip('PR 233'), actions: snip('Pin') });
		expect(screen.getByTestId('row-chips').textContent).toBe('PR 233');
		expect(screen.getByTestId('row-actions').textContent).toBe('Pin');
	});
});

describe('WorkflowRunRow (IMM-3305)', () => {
	it('shows the name, step and state, and toggles the steps region on a row click', async () => {
		render(WorkflowRunRow, { name: 'Workflow X', step: 'Load the data', href: '/run', state: snip('running'), steps: snip('step list') });
		expect(screen.getByText('Workflow X')).toBeTruthy();
		expect(screen.getByTestId('run-step').textContent).toBe('Load the data');
		expect(screen.getByTestId('run-state').textContent).toBe('running');
		expect(screen.queryByTestId('run-steps')).toBeNull();
		const toggle = screen.getByRole('button', { name: /Workflow X/ });
		await fireEvent.click(toggle);
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		expect(screen.getByTestId('run-steps').textContent).toBe('step list');
		await fireEvent.click(toggle);
		expect(screen.queryByTestId('run-steps')).toBeNull();
	});

	it('opens the run from the > link without toggling', async () => {
		const onopen = vi.fn((e: MouseEvent) => e.preventDefault());
		render(WorkflowRunRow, { name: 'Workflow X', href: '/run', onopen });
		expect(screen.getByRole('link', { name: 'Open run Workflow X' }).getAttribute('href')).toBe('/run');
		await fireEvent.click(screen.getByTestId('run-open'));
		expect(onopen).toHaveBeenCalledOnce();
		expect(screen.queryByTestId('run-steps')).toBeNull();
	});
});

describe('SessionRow avatar pictures (IMM-3374)', () => {
	const ada = { subject: 'u-1', name: 'Ada Lovelace', avatar: 'https://example.com/ada.png' };
	const grace = { subject: 'u-2', name: 'Grace Hopper' };

	afterEach(() => userDirectory.clear());

	it('shows the picture when there is one and initials when there is not', async () => {
		vi.spyOn(userDirectory, 'user').mockImplementation((s) => [ada, grace].find((u) => u.subject === s) as never);
		render(SessionRow, { ...base, participants: ['u-1', 'u-2'] });
		const [first, second] = screen.getAllByTestId('row-avatar');
		const img = first.querySelector('img');
		expect(img?.getAttribute('src')).toBe(ada.avatar);
		expect(first.textContent?.trim()).toBe('');
		expect(second.querySelector('img')).toBeNull();
		expect(second.textContent?.trim()).toBe('GH');
		vi.restoreAllMocks();
	});

	it('falls back to initials when the picture fails to load', async () => {
		vi.spyOn(userDirectory, 'user').mockImplementation((s) => (s === 'u-1' ? (ada as never) : undefined));
		render(SessionRow, { ...base, participants: ['u-1'] });
		const row = screen.getByTestId('row-avatar');
		await fireEvent.error(row.querySelector('img')!);
		expect(row.querySelector('img')).toBeNull();
		expect(row.textContent?.trim()).toBe('AL');
		vi.restoreAllMocks();
	});
});

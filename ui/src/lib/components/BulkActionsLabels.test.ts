import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import BulkActions from './BulkActions.svelte';
import { SessionLabels } from '$lib/sessionLabels.svelte';
import { fakeLabelsApi, label } from '$lib/testing/labelsFixtures';

// IMM-3302: Add label among the bulk actions on the selected sessions.
afterEach(cleanup);

const row = (id: string, project = 'p-1') => ({ id, title: `S ${id}`, status: 'idle', project: { id: project, name: project, slug: project }, organization: { id: 'o-1', name: 'Acme', slug: 'acme' } }) as never;
const bug = label();

async function show(rows: unknown[], perms: Record<string, unknown>, withStore = true) {
	const api = fakeLabelsApi({ list: vi.fn(async () => [bug]) });
	const labels = new SessionLabels({ api, readSessions: vi.fn(async () => ({ sessions: [] })) });
	await labels.sync([{ id: 'a', project: { id: 'p-1' } }]);
	render(BulkActions, { rows: rows as never, perms, ...(withStore ? { labels } : {}) });
	await fireEvent.click(screen.getByRole('button', { name: 'Actions' }));
	return { api };
}

describe('Add label', () => {
	it('picks a label and calls the bulk route with the selected ids', async () => {
		const { api } = await show([row('a'), row('b')], { canLabel: () => true });
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Add label' }));
		await fireEvent.click(await screen.findByRole('button', { name: /^bug/ }));
		await waitFor(() => expect(api.attachMany).toHaveBeenCalledWith('p-1', 'l-1', ['a', 'b']));
		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
	});

	it('labels only the sessions of the project the caller may label', async () => {
		const { api } = await show([row('a', 'p-1'), row('b', 'p-2')], { canLabel: (p: string) => p === 'p-1' });
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Add label' }));
		await fireEvent.click(await screen.findByRole('button', { name: /^bug/ }));
		await waitFor(() => expect(api.attachMany).toHaveBeenCalledWith('p-1', 'l-1', ['a']));
	});

	it('is disabled with a reason for sessions of several projects, and opens nothing', async () => {
		await show([row('a', 'p-1'), row('b', 'p-2')], { canLabel: () => true });
		const item = screen.getByRole('menuitem', { name: /Add label/ });
		expect(item.getAttribute('aria-disabled')).toBe('true');
		expect(item.getAttribute('title')).toMatch(/one project/);
		await fireEvent.click(item);
		expect(screen.queryByRole('alertdialog')).toBeNull();
	});

	it('is not offered without the right to label, or without the labels store', async () => {
		await show([row('a')], { canLabel: () => false });
		expect(screen.queryByRole('menuitem', { name: /Add label/ })).toBeNull();
		cleanup();
		await show([row('a')], { canLabel: () => true }, false);
		expect(screen.queryByRole('menuitem', { name: /Add label/ })).toBeNull();
	});
});

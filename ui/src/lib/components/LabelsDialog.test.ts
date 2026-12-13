import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import LabelsDialog from './LabelsDialog.svelte';
import { SessionLabels } from '$lib/sessionLabels.svelte';
import { fakeLabelsApi, label, refused } from '$lib/testing/labelsFixtures';

// IMM-3302: the label picker, for one session and for the selected ones.
afterEach(cleanup);

const bug = label();
const idea = label({ id: 'l-2', name: 'idea', color: 'blue' });
const row = (id: string, labels?: { id: string; name: string; color: string }[]) => ({ id, project: { id: 'p-1' }, labels });

async function open(o: { rows?: ReturnType<typeof row>[]; bulk?: boolean; canManage?: boolean; api?: ReturnType<typeof fakeLabelsApi> } = {}) {
	const api = o.api ?? fakeLabelsApi({ list: vi.fn(async () => [bug, idea]) });
	const store = new SessionLabels({ api, readSessions: vi.fn(async () => ({ sessions: (o.rows ?? [row('a')]) as never })) });
	await store.sync(o.rows ?? [row('a')]);
	const onclose = vi.fn();
	render(LabelsDialog, { store, rows: o.rows ?? [row('a')], projectID: 'p-1', bulk: o.bulk ?? false, canManage: o.canManage ?? false, onclose });
	return { api, store, onclose };
}

describe('labels of one session', () => {
	it('lists the project labels as checkboxes, ticked for the ones the session has', async () => {
		await open({ rows: [row('a', [{ id: 'l-2', name: 'idea', color: 'blue' }])] });
		expect((screen.getByRole('checkbox', { name: /bug/ }) as HTMLInputElement).checked).toBe(false);
		expect((screen.getByRole('checkbox', { name: /idea/ }) as HTMLInputElement).checked).toBe(true);
	});

	it('puts a label on the session when ticked, and takes it off when unticked', async () => {
		const { api } = await open();
		await fireEvent.click(screen.getByRole('checkbox', { name: /bug/ }));
		await waitFor(() => expect(api.attach).toHaveBeenCalledWith('p-1', 'l-1', 'a'));
		await waitFor(() => expect((screen.getByRole('checkbox', { name: /bug/ }) as HTMLInputElement).checked).toBe(true));
		await fireEvent.click(screen.getByRole('checkbox', { name: /bug/ }));
		await waitFor(() => expect(api.detach).toHaveBeenCalledWith('p-1', 'l-1', 'a'));
	});

	it('puts the tick back and says why when the server refuses', async () => {
		const api = fakeLabelsApi({ list: vi.fn(async () => [bug]), attach: vi.fn(async () => Promise.reject(refused())) });
		await open({ api });
		await fireEvent.click(screen.getByRole('checkbox', { name: /bug/ }));
		expect((await screen.findByRole('alert')).textContent).toMatch(/may not add the label bug/);
		expect((screen.getByRole('checkbox', { name: /bug/ }) as HTMLInputElement).checked).toBe(false);
	});

	it('narrows the list with the search', async () => {
		await open();
		await fireEvent.input(screen.getByRole('searchbox', { name: 'Search labels' }), { target: { value: 'ID' } });
		expect(screen.queryByRole('checkbox', { name: /bug/ })).toBeNull();
		expect(screen.getByRole('checkbox', { name: /idea/ })).toBeTruthy();
	});
});

describe('adding a label to the selected sessions', () => {
	it('calls the bulk route with the selected ids and closes', async () => {
		const { api, onclose } = await open({ rows: [row('a'), row('b'), row('c')], bulk: true });
		await fireEvent.click(screen.getByRole('button', { name: /bug/ }));
		await waitFor(() => expect(api.attachMany).toHaveBeenCalledWith('p-1', 'l-1', ['a', 'b', 'c']));
		await waitFor(() => expect(onclose).toHaveBeenCalled());
	});

	it('stays open with the reason when the call fails', async () => {
		const api = fakeLabelsApi({ list: vi.fn(async () => [bug]), attachMany: vi.fn(async () => Promise.reject(refused(404))) });
		const { onclose } = await open({ rows: [row('a'), row('b')], bulk: true, api });
		await fireEvent.click(screen.getByRole('button', { name: /bug/ }));
		expect(await screen.findByRole('alert')).toBeTruthy();
		expect(onclose).not.toHaveBeenCalled();
	});
});

describe('making and managing labels', () => {
	it('creates a label with a colour and then puts it on the session', async () => {
		const { api } = await open({ canManage: true });
		await fireEvent.click(screen.getByRole('button', { name: 'New label...' }));
		await fireEvent.input(screen.getByRole('textbox', { name: 'New label name' }), { target: { value: ' spike ' } });
		await fireEvent.click(within(screen.getByRole('radiogroup', { name: 'New label colour' })).getByRole('radio', { name: 'teal' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Create' }));
		await waitFor(() => expect(api.create).toHaveBeenCalledWith('p-1', { name: 'spike', color: 'teal' }));
		await waitFor(() => expect(api.attach).toHaveBeenCalledWith('p-1', 'l-new', 'a'));
		expect((await screen.findByRole('checkbox', { name: /spike/ }) as HTMLInputElement).checked).toBe(true);
	});

	it('creates a label and adds it to all the selected sessions', async () => {
		const { api } = await open({ rows: [row('a'), row('b')], bulk: true, canManage: true });
		await fireEvent.click(screen.getByRole('button', { name: 'New label...' }));
		await fireEvent.input(screen.getByRole('textbox', { name: 'New label name' }), { target: { value: 'spike' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Create' }));
		await waitFor(() => expect(api.attachMany).toHaveBeenCalledWith('p-1', 'l-new', ['a', 'b']));
	});

	it('renames, recolours and deletes a label (after a confirm)', async () => {
		const { api } = await open({ canManage: true });
		await fireEvent.click(screen.getByRole('button', { name: 'Edit label bug' }));
		await fireEvent.input(screen.getByRole('textbox', { name: 'Label name' }), { target: { value: 'defect' } });
		await fireEvent.click(within(screen.getByRole('radiogroup', { name: 'Label colour' })).getByRole('radio', { name: 'green' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		await waitFor(() => expect(api.patch).toHaveBeenCalledWith('p-1', 'l-1', { name: 'defect', color: 'green' }));
		await fireEvent.click(await screen.findByRole('button', { name: 'Edit label defect' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
		expect(api.remove).not.toHaveBeenCalled();
		await fireEvent.click(screen.getByRole('button', { name: 'Confirm delete' }));
		await waitFor(() => expect(api.remove).toHaveBeenCalledWith('p-1', 'l-1'));
	});

	it('offers no New label, Edit or Delete without the right to manage', async () => {
		await open({ canManage: false });
		expect(screen.queryByRole('button', { name: 'New label...' })).toBeNull();
		expect(screen.queryByRole('button', { name: /^Edit label/ })).toBeNull();
	});

	it('says so when a name is taken', async () => {
		const api = fakeLabelsApi({ list: vi.fn(async () => [bug]), create: vi.fn(async () => Promise.reject(refused(409))) });
		await open({ canManage: true, api });
		await fireEvent.click(screen.getByRole('button', { name: 'New label...' }));
		await fireEvent.input(screen.getByRole('textbox', { name: 'New label name' }), { target: { value: 'bug' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Create' }));
		expect((await screen.findByRole('alert')).textContent).toBe('A label called bug exists already.');
	});
});

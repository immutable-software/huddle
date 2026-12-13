import { describe, expect, it, vi } from 'vitest';
import { SessionLabels } from './sessionLabels.svelte';
import { fakeLabelsApi, label, refused } from '$lib/testing/labelsFixtures';

// IMM-3302: the labels store of the sessions pane: what it reads, and the optimistic changes with their rollback.
const bug = label();
const row = (id: string, labels?: { id: string; name: string; color: string }[]) => ({ id, project: { id: 'p-1' }, labels });

describe('reading labels', () => {
	it('reads the catalogue of each project once, and takes the chips from the rows', async () => {
		const api = fakeLabelsApi({ list: vi.fn(async () => [bug]) });
		const store = new SessionLabels({ api });
		const a = row('a', [{ id: 'l-1', name: 'bug', color: 'red' }]);
		await store.sync([a, row('b')]);
		await store.sync([a, row('b'), row('c')]);
		expect(api.list).toHaveBeenCalledTimes(1);
		expect(store.projectLabels('p-1')).toEqual([bug]);
		expect(store.labelsOf(a).map((l) => l.name)).toEqual(['bug']);
		expect(store.labelsOf(row('b'))).toEqual([]);
		expect(store.all.map((l) => l.id)).toEqual(['l-1']);
	});

	it('reads a catalogue again on load', async () => {
		const api = fakeLabelsApi();
		const store = new SessionLabels({ api });
		await store.sync([row('a')]);
		await store.load('p-1');
		expect(api.list).toHaveBeenCalledTimes(2);
	});

	it('shows a change the server accepted until a refresh brings other labels', async () => {
		const store = new SessionLabels({ api: fakeLabelsApi() });
		await store.toggle(row('a'), bug, true);
		expect(store.labelsOf(row('a')).map((l) => l.id)).toEqual(['l-1']);
		expect(store.labelsOf(row('a', [{ id: 'l-2', name: 'idea', color: 'blue' }])).map((l) => l.id)).toEqual(['l-2']);
	});

	it('trusts the labels a row already carries', () => {
		const store = new SessionLabels({ api: fakeLabelsApi() });
		expect(store.labelsOf(row('a', [{ id: 'l-9', name: 'x', color: 'blue' }])).map((l) => l.id)).toEqual(['l-9']);
	});
});

describe('one session', () => {
	it('attaches with PUT at once and keeps the label', async () => {
		const api = fakeLabelsApi();
		const store = new SessionLabels({ api });
		const done = store.toggle(row('a'), bug, true);
		expect(store.labelsOf(row('a')).map((l) => l.id)).toEqual(['l-1']);
		expect(await done).toBe(true);
		expect(api.attach).toHaveBeenCalledWith('p-1', 'l-1', 'a');
		expect(store.labelsOf(row('a')).map((l) => l.id)).toEqual(['l-1']);
	});

	it('detaches with DELETE', async () => {
		const api = fakeLabelsApi();
		const store = new SessionLabels({ api });
		const r = row('a', [{ id: 'l-1', name: 'bug', color: 'red' }]);
		expect(await store.toggle(r, bug, false)).toBe(true);
		expect(api.detach).toHaveBeenCalledWith('p-1', 'l-1', 'a');
		expect(store.labelsOf(r)).toEqual([]);
	});

	it('rolls an attach back and says why when the server refuses', async () => {
		const store = new SessionLabels({ api: fakeLabelsApi({ attach: vi.fn(async () => Promise.reject(refused())) }) });
		expect(await store.toggle(row('a'), bug, true)).toBe(false);
		expect(store.labelsOf(row('a'))).toEqual([]);
		expect(store.notice).toBe('You may not add the label bug here.');
	});

	it('rolls a detach back', async () => {
		const store = new SessionLabels({ api: fakeLabelsApi({ detach: vi.fn(async () => Promise.reject(new Error('offline'))) }) });
		const r = row('a', [{ id: 'l-1', name: 'bug', color: 'red' }]);
		expect(await store.toggle(r, bug, false)).toBe(false);
		expect(store.labelsOf(r).map((l) => l.id)).toEqual(['l-1']);
		expect(store.notice).toMatch(/cannot be reached/);
	});
});

describe('several sessions', () => {
	it('calls the bulk route once with the ids', async () => {
		const api = fakeLabelsApi();
		const store = new SessionLabels({ api });
		expect(await store.attachMany([row('a'), row('b')], bug)).toBe(2);
		expect(api.attachMany).toHaveBeenCalledWith('p-1', 'l-1', ['a', 'b']);
		expect(store.labelsOf(row('b')).map((l) => l.id)).toEqual(['l-1']);
	});

	it('splits past 200 into calls of 200', async () => {
		const api = fakeLabelsApi();
		const store = new SessionLabels({ api });
		const rows = Array.from({ length: 450 }, (_, i) => row(`s${i}`));
		expect(await store.attachMany(rows, bug)).toBe(450);
		expect(api.attachMany.mock.calls.map((c) => c[2].length)).toEqual([200, 200, 50]);
	});

	it('puts every row back when the call fails', async () => {
		const store = new SessionLabels({ api: fakeLabelsApi({ attachMany: vi.fn(async () => Promise.reject(refused(404))) }) });
		expect(await store.attachMany([row('a'), row('b')], bug)).toBe(0);
		expect(store.labelsOf(row('a'))).toEqual([]);
		expect(store.labelsOf(row('b'))).toEqual([]);
		expect(store.notice).not.toBe('');
	});
});

describe('the labels themselves', () => {
	it('creates, renames and deletes, and the chips follow', async () => {
		const api = fakeLabelsApi();
		const store = new SessionLabels({ api });
		const made = await store.create('p-1', ' idea ', 'teal');
		expect(api.create).toHaveBeenCalledWith('p-1', { name: 'idea', color: 'teal' });
		expect(store.projectLabels('p-1').map((l) => l.name)).toEqual(['idea']);
		const r = row('a');
		await store.toggle(r, made!, true);
		expect(await store.update('p-1', made!, { name: 'ideas' })).toBe(true);
		expect(store.labelsOf(r).map((l) => l.name)).toEqual(['ideas']);
		expect(await store.remove('p-1', { ...made!, name: 'ideas' })).toBe(true);
		expect(store.labelsOf(r)).toEqual([]);
		expect(store.projectLabels('p-1')).toEqual([]);
	});

	it('says a taken name is taken', async () => {
		const store = new SessionLabels({ api: fakeLabelsApi({ create: vi.fn(async () => Promise.reject(refused(409))) }) });
		expect(await store.create('p-1', 'bug', 'red')).toBeNull();
		expect(store.notice).toBe('A label called bug exists already.');
	});
});

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import SessionsList from './SessionsList.svelte';
import type { SessionsController } from '$lib/sessionsController.svelte';
import { SessionLabels } from '$lib/sessionLabels.svelte';
import { sessionRow } from '$lib/testing/sessionFixtures';
import { fakeLabelsApi, label } from '$lib/testing/labelsFixtures';

// IMM-3302: label chips in the row's chip stack, and the Labels... action of a row.
afterEach(cleanup);

const controller = { rows: [], loaded: true, capped: false, error: null, joiningIDs: [], declineIDs: [], invitationErrors: {} } as unknown as SessionsController;
const props = (rows: ReturnType<typeof sessionRow>[], o: Record<string, unknown> = {}) => ({ controller, rows, loaded: true, invites: [], onjoined: () => {}, ...o });
const li = (id: string) => document.querySelector(`li[data-id="${id}"]`) as HTMLElement;
const bug = label();

async function store(on: Record<string, { id: string; name: string; color: string }[]> = {}) {
	const api = fakeLabelsApi({ list: vi.fn(async () => [bug]) });
	const s = new SessionLabels({ api, readSessions: vi.fn(async () => ({ sessions: Object.entries(on).map(([id, labels]) => ({ id, labels })) as never })) });
	await s.sync([{ id: 'a', project: { id: 'p-1' } }, { id: 'b', project: { id: 'p-1' } }]);
	return { api, s };
}

describe('label chips in the row chip stack', () => {
	it('shows the labels the store read, beside the branch chip, with the colour of their tone', async () => {
		const { s } = await store({ a: [{ id: 'l-1', name: 'bug', color: 'red' }] });
		render(SessionsList, props([sessionRow({ id: 'a', branch: 'feat/x' }), sessionRow({ id: 'b' })], { labels: s }));
		const chips = li('a').querySelectorAll('[data-testid="row-chip-stack"] .item');
		expect([...chips].map((c) => c.getAttribute('data-kind'))).toEqual(['branch', 'label']);
		const chip = li('a').querySelector('[data-testid="label-chip"]')!;
		expect(chip.textContent).toBe('bug');
		expect(chip.getAttribute('data-tone')).toBe('red');
		expect(li('b').querySelector('[data-testid="row-chip-stack"]')).toBeNull();
	});

	it('shows the labels a row carries itself when there is no store', () => {
		render(SessionsList, props([sessionRow({ id: 'a', labels: [{ id: 'l-9', name: 'idea', color: 'blue' }] })]));
		expect(li('a').querySelector('[data-testid="label-chip"]')!.textContent).toBe('idea');
	});

	it('keeps exactly one link named after the session', async () => {
		const { s } = await store({ a: [{ id: 'l-1', name: 'bug', color: 'red' }] });
		render(SessionsList, props([sessionRow({ id: 'a', title: 'Fix it' })], { labels: s }));
		expect(screen.getAllByRole('link', { name: /Fix it/ })).toHaveLength(1);
	});
});

describe('Labels... on a row', () => {
	const menu = async () => {
		await fireEvent.contextMenu(screen.getByRole('link', { name: /A session/ }), { clientX: 10, clientY: 10 });
	};

	it('opens the picker, where ticking a label attaches it and the chip appears', async () => {
		const { api, s } = await store();
		render(SessionsList, props([sessionRow({ id: 'a' })], { labels: s, canLabel: () => true }));
		await menu();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Labels...' }));
		await fireEvent.click(await screen.findByRole('checkbox', { name: /bug/ }));
		await waitFor(() => expect(api.attach).toHaveBeenCalledWith('p-1', 'l-1', 'a'));
		await waitFor(() => expect(li('a').querySelector('[data-testid="label-chip"]')?.textContent).toBe('bug'));
	});

	it('is not offered where the caller may not label, nor without the store', async () => {
		const { s } = await store();
		render(SessionsList, props([sessionRow({ id: 'a' })], { labels: s, canLabel: () => false }));
		await menu();
		expect(screen.queryByRole('menuitem', { name: 'Labels...' })).toBeNull();
		cleanup();
		render(SessionsList, props([sessionRow({ id: 'a' })], { canLabel: () => true }));
		await menu();
		expect(screen.queryByRole('menuitem', { name: 'Labels...' })).toBeNull();
	});
});

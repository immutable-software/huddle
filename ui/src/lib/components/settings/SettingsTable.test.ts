import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/svelte';
import { createRawSnippet, tick } from 'svelte';
import SettingsTable, { type SettingsColumn } from './SettingsTable.svelte';

type Item = { id: string; name: string; size: number };
const items: Item[] = [
	{ id: 'a', name: 'Beta', size: 2 },
	{ id: 'b', name: 'Alpha', size: 3 },
	{ id: 'c', name: 'Gamma', size: 1 }
];
const key = (i: Item) => i.id;
const row = createRawSnippet((i: () => Item) => ({ render: () => `<span class="name">${i().name}</span>` }));
const actions = createRawSnippet((i: () => Item) => ({ render: () => `<button type="button">Remove ${i().name}</button>` }));
const columns: SettingsColumn<Item>[] = [
	{ key: 'name', label: 'Name', compare: (a, b) => a.name.localeCompare(b.name) },
	{ key: 'size', label: 'Size' }
];
const cell = createRawSnippet((i: () => Item, c: () => SettingsColumn<Item>) => ({
	render: () => `<span>${c().key === 'name' ? i().name : i().size}</span>`
}));

describe('SettingsTable (IMM-3390)', () => {
	it('lists each item as a row with its actions at the end, in the given order', () => {
		render(SettingsTable<Item>, { label: 'Things', items, key, row, actions, empty: 'None' });
		const list = screen.getByRole('list', { name: 'Things' });
		const rows = within(list).getAllByRole('listitem');
		expect(rows.map((r) => r.querySelector('.name')?.textContent)).toEqual(['Beta', 'Alpha', 'Gamma']);
		const last = rows[0].lastElementChild as HTMLElement;
		expect(last.classList.contains('settings-row-actions')).toBe(true);
		expect(within(last).getByRole('button', { name: 'Remove Beta' })).toBeTruthy();
	});

	it('shows the empty line in place of the rows', () => {
		render(SettingsTable<Item>, { label: 'Things', items: [], key, row, empty: 'No things yet.' });
		expect(screen.queryByRole('list')).toBeNull();
		expect(screen.getByText('No things yet.').classList.contains('settings-empty')).toBe(true);
	});

	it('accepts a snippet as the empty state', () => {
		const empty = createRawSnippet(() => ({ render: () => '<span>Nothing. <a href="/x">Add one</a></span>' }));
		render(SettingsTable<Item>, { label: 'Things', items: [], key, row, empty });
		expect(screen.getByRole('link', { name: 'Add one' })).toBeTruthy();
	});

	it('shows a load error in place of the rows', () => {
		render(SettingsTable<Item>, { label: 'Things', items, key, row, empty: 'None', error: 'Could not load.' });
		expect(screen.getByRole('alert').textContent).toBe('Could not load.');
		expect(screen.queryByRole('list')).toBeNull();
	});

	it('shows a row action error above the rows and focuses it', async () => {
		render(SettingsTable<Item>, { label: 'Things', items, key, row, empty: 'None', actionError: 'Refused.' });
		await tick();
		await tick();
		const alert = screen.getByRole('alert');
		expect(alert.textContent).toBe('Refused.');
		expect(document.activeElement).toBe(alert);
		expect(screen.getByRole('list', { name: 'Things' })).toBeTruthy();
		expect(alert.compareDocumentPosition(screen.getByRole('list')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	});

	it('is a table with columns, and sorts a column with a comparator from its header', async () => {
		render(SettingsTable<Item>, { label: 'Things', items, key, columns, cell, actions, empty: 'None' });
		const table = screen.getByRole('table', { name: 'Things' });
		const names = () => within(table).getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell')[0].textContent);
		expect(names()).toEqual(['Beta', 'Alpha', 'Gamma']);
		const headers = within(table).getAllByRole('columnheader');
		expect(headers[0].getAttribute('aria-sort')).toBe('none');
		expect(headers[1].hasAttribute('aria-sort')).toBe(false);
		expect(within(headers[1]).queryByRole('button')).toBeNull();
		await fireEvent.click(within(headers[0]).getByRole('button', { name: 'Name' }));
		expect(headers[0].getAttribute('aria-sort')).toBe('ascending');
		expect(names()).toEqual(['Alpha', 'Beta', 'Gamma']);
		await fireEvent.click(within(headers[0]).getByRole('button', { name: 'Name' }));
		expect(headers[0].getAttribute('aria-sort')).toBe('descending');
		expect(names()).toEqual(['Gamma', 'Beta', 'Alpha']);
		// The actions are the last cell of each row (Gamma is first, sorted descending).
		const first = within(table).getAllByRole('row')[1];
		const cells = within(first).getAllByRole('cell');
		expect(within(cells[cells.length - 1]).getByRole('button', { name: 'Remove Gamma' })).toBeTruthy();
	});

	it('hands the sort to onsort and keeps the order it is given', async () => {
		const onsort = vi.fn();
		render(SettingsTable<Item>, { label: 'Things', items, key, columns, cell, empty: 'None', onsort });
		const table = screen.getByRole('table', { name: 'Things' });
		await fireEvent.click(within(table).getByRole('button', { name: 'Name' }));
		expect(onsort).toHaveBeenCalledWith('name', 'ascending');
		const names = within(table).getAllByRole('row').slice(1).map((r) => within(r).getAllByRole('cell')[0].textContent);
		expect(names).toEqual(['Beta', 'Alpha', 'Gamma']);
	});

	it('shows a detail row under an open item, in table mode', () => {
		const detail = createRawSnippet((i: () => Item) => ({ render: () => `<p>Details of ${i().name}</p>` }));
		render(SettingsTable<Item>, {
			label: 'Things',
			items,
			key,
			columns,
			cell,
			actions,
			empty: 'None',
			detail,
			detailOpen: (i: Item) => i.id === 'b',
			detailId: (i: Item) => `detail-${i.id}`
		});
		const table = screen.getByRole('table', { name: 'Things' });
		expect(within(table).getAllByText(/^Details of/)).toHaveLength(1);
		const row = document.getElementById('detail-b') as HTMLElement;
		expect(row.previousElementSibling?.textContent).toContain('Alpha');
		expect(row.querySelector('td')?.getAttribute('colspan')).toBe('3');
	});
});

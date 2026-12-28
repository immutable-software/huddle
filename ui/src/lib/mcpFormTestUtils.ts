import { expect } from 'vitest';
import { fireEvent, screen, waitFor, within } from '@testing-library/svelte';

/** Opens the header dialog by Add header (or by a row's Edit header) and returns it. */
export async function openHeaderDialog(scope: HTMLElement | Document, which: 'add' | string = 'add') {
	const s = scope instanceof Document ? screen : within(scope);
	await fireEvent.click(which === 'add' ? s.getByRole('button', { name: 'Add header' }) : s.getByRole('button', { name: `Edit header ${which}` }));
	return screen.findByRole('alertdialog');
}

/** Fills the open header dialog; `secret` flips its Secret toggle first (the value field changes meaning). */
export async function fillHeaderDialog(dialog: HTMLElement, f: { name?: string; value?: string; secret?: boolean }) {
	const d = within(dialog);
	if (f.secret !== undefined && (d.getByRole('button', { name: 'Secret' }).getAttribute('aria-pressed') === 'true') !== f.secret) {
		await fireEvent.click(d.getByRole('button', { name: 'Secret' }));
	}
	if (f.name !== undefined) await fireEvent.input(d.getByLabelText('Name'), { target: { value: f.name } });
	if (f.value !== undefined) await fireEvent.input(d.getByLabelText(/^(Value|Secret name)$/), { target: { value: f.value } });
}

export async function saveHeaderDialog(dialog: HTMLElement) {
	await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
	await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
}

/** Adds one header through the dialog. */
export async function addHeader(scope: HTMLElement | Document, f: { name: string; value?: string; secret?: boolean }) {
	const dialog = await openHeaderDialog(scope, 'add');
	await fillHeaderDialog(dialog, f);
	await saveHeaderDialog(dialog);
}

/** Opens a server row's ⋯ menu (IMM-3631) and returns it. */
export async function openRowMenu(row: HTMLElement) {
	const more = within(row).getByRole('button', { name: /^Actions for / });
	if (more.getAttribute('aria-expanded') !== 'true') await fireEvent.click(more);
	return within(row).findByRole('menu');
}

/** The labels of a server row's ⋯ menu items, closing the menu again. */
export async function menuLabels(row: HTMLElement): Promise<string[]> {
	const menu = await openRowMenu(row);
	const labels = within(menu).getAllByRole('menuitem').map((i) => i.textContent?.replace(/^\S\s?/, '').trim() ?? '');
	await fireEvent.keyDown(menu, { key: 'Escape' });
	return labels;
}

/** Opens a server row's ⋯ menu and picks the item `name` (a string is the exact label, minus its glyph). */
export async function pickMenu(row: HTMLElement, name: string | RegExp) {
	const menu = await openRowMenu(row);
	const items = within(menu).getAllByRole('menuitem');
	const hit = items.find((i) => {
		const t = (i.textContent ?? '').replace(/^[^A-Za-z]+/, '').trim();
		return typeof name === 'string' ? t === name : name.test(t);
	});
	if (!hit) throw new Error(`no menu item ${String(name)} (have ${items.map((i) => i.textContent?.trim()).join(', ')})`);
	await fireEvent.click(hit);
}

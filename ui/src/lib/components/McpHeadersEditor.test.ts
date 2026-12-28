import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import McpHeadersEditor from './McpHeadersEditor.svelte';
import McpOAuthSwitch from './McpOAuthSwitch.svelte';
import { fillHeaderDialog, openHeaderDialog, saveHeaderDialog } from '$lib/mcpFormTestUtils';
import type { McpHeaderRow } from '$lib/mcpHeaders';

afterEach(cleanup);

const rows = (): McpHeaderRow[] => [
	{ name: 'X-Key', value: '', secret: true, stored: true },
	{ name: 'X-Tenant', value: 'acme', secret: false, stored: false }
];

describe('McpHeadersEditor rows (IMM-3625)', () => {
	it('is one row per header: truncated name and value, dots for a secret, Secret and trash buttons', () => {
		const { container } = render(McpHeadersEditor, { rows: rows(), idPrefix: 't' });
		const hrows = container.querySelectorAll('.hrow');
		expect(hrows).toHaveLength(2);
		expect(hrows[0].querySelector('.hvalue')?.textContent).toBe('••••••••');
		expect(hrows[1].querySelector('.hvalue')?.textContent).toBe('acme');
		expect(screen.getByRole('button', { name: 'Secret X-Key' }).getAttribute('aria-pressed')).toBe('true');
		expect(screen.getByRole('button', { name: 'Secret X-Tenant' }).getAttribute('aria-pressed')).toBe('false');
		expect(screen.getByRole('button', { name: 'Remove header X-Tenant' })).toBeTruthy();
		expect(screen.queryByText('Delete')).toBeNull();
	});

	it('the Secret toggle flips a row, and the trash button removes it', async () => {
		render(McpHeadersEditor, { rows: rows(), idPrefix: 't' });
		await fireEvent.click(screen.getByRole('button', { name: 'Secret X-Tenant' }));
		expect(screen.getByRole('button', { name: 'Secret X-Tenant' }).getAttribute('aria-pressed')).toBe('true');
		await fireEvent.click(screen.getByRole('button', { name: 'Remove header X-Key' }));
		expect(screen.queryByRole('button', { name: 'Edit header X-Key' })).toBeNull();
	});

	it('Add header opens an empty dialog; Save adds a row', async () => {
		render(McpHeadersEditor, { rows: [], idPrefix: 't' });
		const dialog = await openHeaderDialog(document);
		expect((within(dialog).getByLabelText('Name') as HTMLInputElement).value).toBe('');
		await fillHeaderDialog(dialog, { name: 'X-New', value: 'v' });
		await saveHeaderDialog(dialog);
		expect(screen.getByRole('button', { name: 'Edit header X-New' })).toBeTruthy();
	});

	it('Cancel and Escape change nothing, and focus returns to the row', async () => {
		render(McpHeadersEditor, { rows: rows(), idPrefix: 't' });
		const row = screen.getByRole('button', { name: 'Edit header X-Tenant' });
		row.focus();
		let dialog = await openHeaderDialog(document, 'X-Tenant');
		expect((within(dialog).getByLabelText('Value') as HTMLInputElement).value).toBe('acme');
		await fillHeaderDialog(dialog, { name: 'Changed', value: 'zzz' });
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
		expect(screen.getByRole('button', { name: 'Edit header X-Tenant' })).toBeTruthy();
		expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit header X-Tenant' }));
		dialog = await openHeaderDialog(document, 'X-Tenant');
		await fireEvent.keyDown(dialog, { key: 'Escape' });
		await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
		expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit header X-Tenant' }));
	});

	it('editing a row saves its new value; the dialog refuses a bad or repeated name', async () => {
		render(McpHeadersEditor, { rows: rows(), idPrefix: 't' });
		const dialog = await openHeaderDialog(document, 'X-Tenant');
		await fillHeaderDialog(dialog, { name: 'x-key' });
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
		expect(within(dialog).getByRole('alert').textContent).toContain('listed twice');
		await fillHeaderDialog(dialog, { name: 'bad name' });
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
		expect(within(dialog).getByRole('alert').textContent).toMatch(/header name/);
		await fillHeaderDialog(dialog, { name: 'X-Tenant', value: 'other' });
		await saveHeaderDialog(dialog);
		expect(screen.getByRole('button', { name: 'Edit header X-Tenant' }).textContent).toContain('other');
	});
});

describe('McpOAuthSwitch', () => {
	it('is a switch with aria-checked that reports the change', async () => {
		let on = true;
		const { rerender } = render(McpOAuthSwitch, { checked: on, onchange: (v: boolean) => (on = v) });
		const sw = screen.getByRole('switch', { name: 'OAuth' });
		expect(sw.getAttribute('aria-checked')).toBe('true');
		await fireEvent.click(sw);
		expect(on).toBe(false);
		await rerender({ checked: false, onchange: (v: boolean) => (on = v) });
		expect(screen.getByRole('switch', { name: 'OAuth' }).getAttribute('aria-checked')).toBe('false');
	});
});

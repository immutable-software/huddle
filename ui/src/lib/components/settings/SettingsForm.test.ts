import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, within } from '@testing-library/svelte';
import { createRawSnippet, tick } from 'svelte';
import SettingsForm from './SettingsForm.svelte';
import SettingsField from './SettingsField.svelte';
import SettingsAction from './SettingsAction.svelte';

const children = createRawSnippet(() => ({ render: () => '<div><label for="f-name">Name</label><input id="f-name" /></div>' }));

describe('SettingsForm (IMM-3390)', () => {
	it('submits without a page load and puts Save then Cancel at the bottom, each with its glyph', async () => {
		const onsubmit = vi.fn();
		const oncancel = vi.fn();
		render(SettingsForm, { label: 'Thing', onsubmit, oncancel, children });
		const form = screen.getByRole('form', { name: 'Thing' });
		const buttons = within(form).getAllByRole('button');
		expect(buttons.map((b) => b.textContent)).toEqual(['✓Save', '✕Cancel']);
		expect(buttons[0].getAttribute('type')).toBe('submit');
		expect(buttons[0].classList.contains('primary')).toBe(true);
		expect(within(form).getByRole('button', { name: 'Save' })).toBe(buttons[0]);
		// The buttons come after the fields.
		const input = within(form).getByRole('textbox');
		expect(input.compareDocumentPosition(buttons[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		const ev = new Event('submit', { cancelable: true, bubbles: true });
		form.dispatchEvent(ev);
		expect(ev.defaultPrevented).toBe(true);
		expect(onsubmit).toHaveBeenCalledOnce();
		await fireEvent.click(buttons[1]);
		expect(oncancel).toHaveBeenCalledOnce();
	});

	it('has no Cancel without oncancel, and shows the busy label disabled', () => {
		render(SettingsForm, { label: 'Thing', onsubmit: () => {}, children, busy: true, submitLabel: 'Add', submitGlyph: 'add' });
		const form = screen.getByRole('form', { name: 'Thing' });
		const buttons = within(form).getAllByRole('button') as HTMLButtonElement[];
		expect(buttons).toHaveLength(1);
		expect(buttons[0].textContent).toBe('✓Saving…'.replace('✓', '+'));
		expect(buttons[0].disabled).toBe(true);
	});

	it('focuses the form error above the buttons, and shows a notice', async () => {
		render(SettingsForm, { label: 'Thing', onsubmit: () => {}, children, error: 'Refused.', notice: 'Saved.' });
		await tick();
		await tick();
		const alert = screen.getByRole('alert');
		expect(document.activeElement).toBe(alert);
		expect(screen.getByRole('status').textContent).toBe('Saved.');
		const save = screen.getByRole('button', { name: 'Save' });
		expect(alert.compareDocumentPosition(save) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	});

	it('ties the form to its error with aria-describedby (IMM-3393)', () => {
		render(SettingsForm, { label: 'Thing', onsubmit: () => {}, children, error: 'Refused.' });
		expect(screen.getByRole('form', { name: 'Thing' }).getAttribute('aria-describedby')).toBe(screen.getByRole('alert').id);
	});

	it('sets destructive actions apart, after the button row', () => {
		const danger = createRawSnippet(() => ({ render: () => '<button type="button" class="button danger">Delete</button>' }));
		const extra = createRawSnippet(() => ({ render: () => '<button type="button" class="button">Test</button>' }));
		render(SettingsForm, { label: 'Thing', onsubmit: () => {}, oncancel: () => {}, children, danger, extra });
		const del = screen.getByRole('button', { name: 'Delete' });
		expect(del.parentElement?.classList.contains('settings-form-danger')).toBe(true);
		const row = screen.getByRole('button', { name: 'Save' }).parentElement as HTMLElement;
		expect(within(row).getAllByRole('button').map((b) => b.textContent)).toEqual(['✓Save', '✕Cancel', 'Test']);
		expect(row.compareDocumentPosition(del) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	});
});

describe('SettingsField (IMM-3390)', () => {
	const control = createRawSnippet((d: () => string | undefined) => ({
		render: () => `<input id="f-email" ${d() ? `aria-describedby="${d()}"` : ''} />`
	}));

	it('puts the label above, help under, and the error at the field, described by both', () => {
		render(SettingsField, { id: 'f-email', label: 'Email', help: 'The Google address.', error: 'Not an address.', children: control });
		const input = screen.getByLabelText('Email');
		expect(input.id).toBe('f-email');
		expect(input.getAttribute('aria-describedby')).toBe('f-email-help f-email-error');
		const help = document.getElementById('f-email-help') as HTMLElement;
		const err = document.getElementById('f-email-error') as HTMLElement;
		expect(help.textContent?.trim()).toBe('The Google address.');
		expect(err.textContent).toBe('Not an address.');
		expect(err.getAttribute('role')).toBe('alert');
		const label = screen.getByText('Email');
		expect(label.compareDocumentPosition(input) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(input.compareDocumentPosition(help) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		expect(help.compareDocumentPosition(err) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	});

	it('describes nothing without help or error', () => {
		render(SettingsField, { id: 'f-email', label: 'Email', children: control });
		expect(screen.getByLabelText('Email').hasAttribute('aria-describedby')).toBe(false);
		expect(screen.queryByRole('alert')).toBeNull();
	});
});

describe('SettingsAction (IMM-3390)', () => {
	it('shows its glyph before the label and keeps the label (or aria-label) as the name', async () => {
		const onclick = vi.fn();
		render(SettingsAction, { glyph: 'remove', label: 'Remove', variant: 'danger', ariaLabel: 'Remove Ada', onclick });
		const b = screen.getByRole('button', { name: 'Remove Ada' });
		expect(b.textContent).toBe('−Remove');
		expect(b.classList.contains('danger')).toBe(true);
		expect(b.getAttribute('type')).toBe('button');
		await fireEvent.click(b);
		expect(onclick).toHaveBeenCalledOnce();
	});
});

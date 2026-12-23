import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, cleanup } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';
import ConfirmDialog from './ConfirmDialog.svelte';

const children = createRawSnippet(() => ({ render: () => '<p>Body <a href="#x">link</a> <input aria-label="Type" /></p>' }));
const base = { title: 'Remove?', confirmLabel: 'Remove', busyLabel: 'Removing', oncancel: () => {}, onconfirm: () => {}, children };

describe('ConfirmDialog (IMM-2787)', () => {
	it('sends focus to restoreFocus when the opener is gone', () => {
		const opener = document.createElement('button');
		document.body.append(opener);
		opener.focus();
		const fallback = document.createElement('button');
		document.body.append(fallback);
		const { unmount } = render(ConfirmDialog, { ...base, restoreFocus: () => fallback });
		opener.remove();
		unmount();
		expect(document.activeElement).toBe(fallback);
		fallback.remove();
	});

	it('wraps Tab across inputs and links too, not only buttons', () => {
		render(ConfirmDialog, base);
		const dialog = screen.getByRole('alertdialog');
		screen.getByRole('button', { name: 'Remove' }).focus();
		fireEvent.keyDown(dialog, { key: 'Tab' });
		expect(document.activeElement).toBe(screen.getByRole('link', { name: 'link' }));
		screen.getByRole('link', { name: 'link' }).focus();
		fireEvent.keyDown(dialog, { key: 'Tab', shiftKey: true });
		expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Remove' }));
	});

	it('honours danger, confirmDisabled, hideConfirm and cancelLabel', () => {
		render(ConfirmDialog, { ...base, danger: false, confirmDisabled: true, cancelLabel: 'Keep' });
		const remove = screen.getByRole('button', { name: 'Remove' }) as HTMLButtonElement;
		expect(remove.disabled).toBe(true);
		expect(remove.classList.contains('danger')).toBe(false);
		expect(screen.getByRole('button', { name: 'Keep' })).toBeTruthy();
		cleanup();
		render(ConfirmDialog, { ...base, hideConfirm: true });
		expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull();
	});

	// IMM-3560: the + New menu's run form is declared inside the sessions header's clipped row. A fixed backdrop left
	// there is trapped in the row's stacking context: the sessions and runs lists painted over the form on a phone.
	it('moves its backdrop to the body while open, whatever it was declared inside, and takes it away on close', () => {
		const host = document.createElement('div');
		host.style.clipPath = 'inset(-100vmax 0 -100vmax 0)';
		const after = document.createElement('ul');
		document.body.append(host, after);
		const { unmount } = render(ConfirmDialog, { target: host, props: base });
		const backdrop = screen.getByRole('alertdialog').parentElement!;
		expect(backdrop.parentElement).toBe(document.body);
		expect(host.contains(backdrop)).toBe(false);
		// The page behind, the list after the host included, is inert; the dialog is not.
		expect(host.hasAttribute('inert')).toBe(true);
		expect(after.hasAttribute('inert')).toBe(true);
		expect(backdrop.hasAttribute('inert')).toBe(false);
		unmount();
		expect(backdrop.isConnected).toBe(false);
		expect(host.hasAttribute('inert')).toBe(false);
		host.remove();
		after.remove();
	});

	it('closes an open top-layer popover when it opens, so nothing draws above it', () => {
		const pop = document.createElement('div');
		pop.setAttribute('popover', 'manual');
		const closed = document.createElement('div');
		closed.setAttribute('popover', 'manual');
		// happy-dom has no popover API: stand in for an open one and a closed one.
		const hide = vi.fn();
		const hideClosed = vi.fn();
		Object.assign(pop, { hidePopover: hide, matches: (q: string) => q === ':popover-open' });
		Object.assign(closed, { hidePopover: hideClosed, matches: () => false });
		document.body.append(pop, closed);
		render(ConfirmDialog, base);
		expect(hide).toHaveBeenCalledTimes(1);
		expect(hideClosed).not.toHaveBeenCalled();
		pop.remove();
		closed.remove();
	});
});

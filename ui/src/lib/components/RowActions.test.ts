import { describe, it, expect, afterEach, vi } from 'vitest';
import { cleanup, render, screen, fireEvent } from '@testing-library/svelte';
import { createRawSnippet } from 'svelte';

import Harness from '$lib/testing/RowActionsHarness.svelte';
import RunRowHarness from '$lib/testing/WorkflowRunRowActionsHarness.svelte';
import RowActions from './RowActions.svelte';
import WorkflowRunRow from './WorkflowRunRow.svelte';
import type { RowAction } from './rowActions';

// IMM-3128: the hover toolbar of a row, and the chips making room for it.
afterEach(cleanup);

const acts = (run = vi.fn()): RowAction[] => [
	{ id: 'pin', label: 'Pin', icon: 'M0 0', toolbar: true, run },
	{ id: 'delete', label: 'Delete', icon: 'M0 0', toolbar: true, danger: true, run },
	{ id: 'copy-link', label: 'Copy link', run }
];

describe('RowActions (IMM-3128)', () => {
	it('is hidden at rest and shown on row hover and on focus within, and hides again on leave', async () => {
		const actions = acts();
		const { container } = render(Harness, { list: actions });
		const bar = () => screen.getByTestId('row-toolbar');
		expect(bar().getAttribute('data-shown')).toBe('false');
		const r = container.querySelector('[data-testid="session-row"]') as HTMLElement;
		await fireEvent.pointerEnter(r, { pointerType: 'mouse' });
		expect(bar().getAttribute('data-shown')).toBe('true');
		await fireEvent.pointerLeave(r, { pointerType: 'mouse' });
		expect(bar().getAttribute('data-shown')).toBe('false');
		await fireEvent.focusIn(screen.getByRole('link', { name: /Fix the avatar/ }));
		expect(bar().getAttribute('data-shown')).toBe('true');
	});

	it('hides after a mouse click and pointer leave (IMM-3328)', async () => {
		const { container } = render(Harness, { list: acts() });
		const bar = () => screen.getByTestId('row-toolbar');
		const r = container.querySelector('[data-testid="session-row"]') as HTMLElement;
		await fireEvent.pointerEnter(r, { pointerType: 'mouse' });
		const link = screen.getByRole('link', { name: /Fix the avatar/ });
		await fireEvent.pointerDown(link, { pointerType: 'mouse' });
		link.focus();
		await fireEvent.focusIn(link);
		await fireEvent.pointerLeave(r, { pointerType: 'mouse' });
		expect(bar().getAttribute('data-shown')).toBe('false');
	});

	it('keeps the toolbar for keyboard focus inside the row, and hides once focus leaves', async () => {
		const { container } = render(Harness, { list: acts() });
		const bar = () => screen.getByTestId('row-toolbar');
		const r = container.querySelector('[data-testid="session-row"]') as HTMLElement;
		const link = screen.getByRole('link', { name: /Fix the avatar/ });
		await fireEvent.keyDown(link, { key: 'Tab' });
		link.focus();
		await fireEvent.focusIn(link);
		expect(bar().getAttribute('data-shown')).toBe('true');
		await fireEvent.pointerLeave(r, { pointerType: 'mouse' });
		expect(bar().getAttribute('data-shown')).toBe('true');
		await fireEvent.focusOut(link, { relatedTarget: document.body });
		link.blur();
		expect(bar().getAttribute('data-shown')).toBe('false');
	});

	it('hides a workflow run row\'s toolbar after a mouse click and pointer leave (IMM-3328)', async () => {
		const { container } = render(RunRowHarness, { list: acts() });
		const r = container.querySelector('[data-testid="workflow-run-row"]') as HTMLElement;
		const toggle = container.querySelector('.toggle') as HTMLButtonElement;
		await fireEvent.pointerEnter(r, { pointerType: 'mouse' });
		expect(screen.getByTestId('row-toolbar').getAttribute('data-shown')).toBe('true');
		await fireEvent.pointerDown(toggle, { pointerType: 'mouse' });
		toggle.focus();
		await fireEvent.focusIn(toggle);
		await fireEvent.pointerLeave(r, { pointerType: 'mouse' });
		expect(screen.getByTestId('row-toolbar').getAttribute('data-shown')).toBe('false');
	});

	it('shows only the toolbar entries, as named buttons, each calling its handler', async () => {
		const run = vi.fn();
		render(RowActions, { actions: acts(run), label: 'Fix the avatar' });
		expect(screen.getByRole('group', { name: 'Actions for Fix the avatar' })).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Copy link' })).toBeNull();
		await fireEvent.click(screen.getByRole('button', { name: 'Pin' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
		expect(run).toHaveBeenCalledTimes(2);
	});

	it('renders nothing on a phone', () => {
		render(RowActions, { actions: acts(), mobile: true });
		expect(screen.queryByTestId('row-toolbar')).toBeNull();
	});

	it('does not show for a touch pointer', async () => {
		const { container } = render(Harness, { list: acts() });
		await fireEvent.pointerEnter(container.querySelector('[data-testid="session-row"]')!, { pointerType: 'touch' });
		expect(screen.getByTestId('row-toolbar').getAttribute('data-shown')).toBe('false');
	});

	it('moves the chip stack left while the row is hovered, without fanning it, and back on leave', async () => {
		const { container } = render(Harness, { list: acts(), offset: true });
		const stack = () => screen.getByTestId('row-chip-stack');
		expect(stack().getAttribute('data-shifted')).toBe('false');
		const r = container.querySelector('[data-testid="session-row"]') as HTMLElement;
		await fireEvent.pointerEnter(r, { pointerType: 'mouse' });
		expect(stack().getAttribute('data-shifted')).toBe('true');
		expect(stack().classList.contains('shifted')).toBe(true);
		// Only hovering the chips themselves fans them out (IMM-3477).
		expect(stack().getAttribute('data-fanned')).toBe('false');
		await fireEvent.pointerLeave(r, { pointerType: 'mouse' });
		expect(stack().getAttribute('data-shifted')).toBe('false');
	});

	it('does not shift the chips when the row has no toolbar', async () => {
		const { container } = render(Harness, { list: acts(), offset: false });
		await fireEvent.pointerEnter(container.querySelector('[data-testid="session-row"]')!, { pointerType: 'mouse' });
		expect(screen.getByTestId('row-chip-stack').getAttribute('data-shifted')).toBe('false');
	});

	it('keeps a workflow row\'s state icon and > link visible beside the actions', async () => {
		render(WorkflowRunRow, {
			name: 'Workflow X',
			href: '/runs/r1',
			state: createRawSnippet(() => ({ render: () => '<span data-testid="stub-state">running</span>' })),
			actions: createRawSnippet(() => ({ render: () => '<span data-testid="stub-bar">bar</span>' }))
		});
		expect(screen.getByTestId('run-state')).toBeTruthy();
		expect(screen.getByTestId('run-open')).toBeTruthy();
		expect(screen.getByTestId('row-actions')).toBeTruthy();
	});

	it('has a More button that opens the menu with the other actions, and keeps focus handling (IMM-3338)', async () => {
		const run = vi.fn();
		const list: RowAction[] = [
			{ id: 'pin', label: 'Pin', icon: 'M0 0', toolbar: true, run },
			{ id: 'open', label: 'Open in new tab', run },
			{ id: 'rename', label: 'Rename', run }
		];
		render(Harness, { list });
		const bar = screen.getByTestId('row-toolbar');
		expect([...bar.querySelectorAll('button')].map((b) => b.getAttribute('data-testid'))).toEqual(['row-action-pin', 'row-action-more']);
		const more = screen.getByRole('button', { name: 'More actions for Fix the avatar' });
		expect(more.getAttribute('aria-haspopup')).toBe('menu');
		expect(more.getAttribute('aria-expanded')).toBe('false');
		more.focus();
		await fireEvent.keyDown(more, { key: 'ArrowDown' });
		await new Promise((r) => setTimeout(r, 0));
		expect(more.getAttribute('aria-expanded')).toBe('true');
		expect(screen.getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['Pin', 'Open in new tab', 'Rename']);
		expect(document.activeElement).toBe(screen.getAllByRole('menuitem')[0]);
		await fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
		expect(screen.queryByTestId('row-menu')).toBeNull();
		expect(more.getAttribute('aria-expanded')).toBe('false');
		expect(document.activeElement).toBe(more);
		await fireEvent.click(more);
		await new Promise((r) => setTimeout(r, 0));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Rename' }));
		expect(run).toHaveBeenCalledTimes(1);
		expect(screen.queryByTestId('row-menu')).toBeNull();
	});

	it('has no More button when every action is on the toolbar', () => {
		render(Harness, { list: [{ id: 'pin', label: 'Pin', icon: 'M0 0', toolbar: true, run: vi.fn() }] });
		expect(screen.queryByTestId('row-action-more')).toBeNull();
	});
});

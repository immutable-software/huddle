import { describe, it, expect, afterEach, beforeEach, vi } from 'vitest';
import { cleanup, render, screen, fireEvent } from '@testing-library/svelte';

import Harness from '$lib/testing/RowActionsHarness.svelte';
import type { RowAction } from './rowActions';

// IMM-3128: the row's context menu.
afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

const acts = (run = vi.fn()): RowAction[] => [
	{ id: 'open', label: 'Open in new tab', toolbar: true, run },
	{ id: 'rename', label: 'Rename', toolbar: true, run },
	{ id: 'copy-link', label: 'Copy link', run }
];
const link = () => screen.getByRole('link', { name: /Fix the avatar/ });
const menu = () => screen.queryByTestId('row-menu');
const items = () => screen.getAllByRole('menuitem');
const flush = () => new Promise((r) => setTimeout(r, 0));

describe('RowMenu (IMM-3128)', () => {
	beforeEach(() => {
		// jsdom has no popover API; the helper guards for that.
	});

	it('opens on a right-click with the actions, at the pointer', async () => {
		render(Harness, { list: acts() });
		expect(menu()).toBeNull();
		await fireEvent.contextMenu(link(), { clientX: 30, clientY: 40 });
		await flush();
		expect(menu()).toBeTruthy();
		expect(screen.getByRole('menu', { name: 'Actions for Fix the avatar' })).toBeTruthy();
		expect(items().map((i) => i.textContent)).toEqual(['Open in new tab', 'Rename', 'Copy link']);
		expect(menu()!.style.getPropertyValue('left')).toBe('30px');
		expect(menu()!.style.getPropertyValue('top')).toBe('40px');
	});

	it('clamps the menu into the viewport', async () => {
		render(Harness, { list: acts() });
		await fireEvent.contextMenu(link(), { clientX: 99999, clientY: 99999 });
		await flush();
		// jsdom measures every box as 0 x 0, so the far corner clamps to the window less the margin.
		expect(menu()!.style.getPropertyValue('left')).toBe(`${window.innerWidth - 8}px`);
		expect(menu()!.style.getPropertyValue('top')).toBe(`${window.innerHeight - 8}px`);
	});

	it('runs the chosen action and closes', async () => {
		const run = vi.fn();
		render(Harness, { list: acts(run) });
		await fireEvent.contextMenu(link(), { clientX: 5, clientY: 5 });
		await flush();
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Rename' }));
		expect(run).toHaveBeenCalledOnce();
		expect(menu()).toBeNull();
	});

	it('opens on a long press without opening the row, and not on a short tap', async () => {
		vi.useFakeTimers();
		const onopen = vi.fn((e: MouseEvent) => e.preventDefault());
		render(Harness, { list: acts(), onopen });
		await fireEvent.pointerDown(link(), { pointerType: 'touch', clientX: 20, clientY: 20 });
		vi.advanceTimersByTime(200);
		await fireEvent.pointerUp(link(), { pointerType: 'touch' });
		vi.advanceTimersByTime(600);
		expect(menu()).toBeNull();

		await fireEvent.pointerDown(link(), { pointerType: 'touch', clientX: 20, clientY: 20 });
		await vi.advanceTimersByTimeAsync(550);
		expect(menu()).toBeTruthy();
		await fireEvent.pointerUp(link(), { pointerType: 'touch' });
		await fireEvent.click(link());
		expect(onopen).not.toHaveBeenCalled();
	});

	it('does not open when the finger moves away during the press', async () => {
		vi.useFakeTimers();
		render(Harness, { list: acts() });
		await fireEvent.pointerDown(link(), { pointerType: 'touch', clientX: 20, clientY: 20 });
		await fireEvent.pointerMove(link(), { pointerType: 'touch', clientX: 80, clientY: 20 });
		await vi.advanceTimersByTimeAsync(700);
		expect(menu()).toBeNull();
	});

	it('does not long-press with a mouse', async () => {
		vi.useFakeTimers();
		render(Harness, { list: acts() });
		await fireEvent.pointerDown(link(), { pointerType: 'mouse', clientX: 20, clientY: 20 });
		await vi.advanceTimersByTimeAsync(700);
		expect(menu()).toBeNull();
	});

	it('opens on Shift+F10 and on the Menu key from the focused row, with focus on the first item', async () => {
		render(Harness, { list: acts() });
		link().focus();
		await fireEvent.keyDown(link(), { key: 'F10', shiftKey: true });
		await flush();
		expect(menu()).toBeTruthy();
		expect(document.activeElement).toBe(items()[0]);
		await fireEvent.keyDown(menu()!, { key: 'Escape' });
		expect(menu()).toBeNull();
		await fireEvent.keyDown(link(), { key: 'ContextMenu' });
		await flush();
		expect(menu()).toBeTruthy();
	});

	it('ignores plain F10', async () => {
		render(Harness, { list: acts() });
		link().focus();
		await fireEvent.keyDown(link(), { key: 'F10' });
		await flush();
		expect(menu()).toBeNull();
	});

	it('moves with the arrow keys, Home and End, and wraps', async () => {
		render(Harness, { list: acts() });
		link().focus();
		await fireEvent.keyDown(link(), { key: 'ContextMenu' });
		await flush();
		const [a, b, c] = items();
		expect(document.activeElement).toBe(a);
		await fireEvent.keyDown(a, { key: 'ArrowDown' });
		expect(document.activeElement).toBe(b);
		await fireEvent.keyDown(b, { key: 'End' });
		expect(document.activeElement).toBe(c);
		await fireEvent.keyDown(c, { key: 'ArrowDown' });
		expect(document.activeElement).toBe(a);
		await fireEvent.keyDown(a, { key: 'ArrowUp' });
		expect(document.activeElement).toBe(c);
		await fireEvent.keyDown(c, { key: 'Home' });
		expect(document.activeElement).toBe(a);
	});

	it('closes on Esc and returns focus to the row', async () => {
		render(Harness, { list: acts() });
		link().focus();
		await fireEvent.keyDown(link(), { key: 'F10', shiftKey: true });
		await flush();
		await fireEvent.keyDown(items()[1], { key: 'Escape' });
		expect(menu()).toBeNull();
		expect(document.activeElement).toBe(link());
	});

	it('has no menu when there are no actions', async () => {
		render(Harness, { list: [] });
		await fireEvent.contextMenu(link(), { clientX: 5, clientY: 5 });
		await flush();
		expect(menu()).toBeNull();
	});
});

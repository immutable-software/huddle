import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import type { Session } from '$lib/api';
import { SessionController } from './sessionController.svelte';
import { newConv } from './sessionState';
import FollowUpBox from './FollowUpBox.svelte';

vi.mock('$lib/api', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api')>();
	return { ...original, setSessionPermissionMode: vi.fn() };
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

// IMM-3314: the phone composer. Unfocused it shows attach, the chevron, the context ring, the permission mode and the model;
// focus on the field (or its attach button) folds the ring, mode and model, and the field takes the width. happy-dom does no
// layout, so the folding is pinned as the class the composer carries; the transition itself is checked by eye (unverified here).

function phone(extra: Record<string, unknown> = {}) {
	const ctrl = new SessionController('p');
	ctrl.session = newConv({
		id: 'c-1',
		title: 'My session',
		status: 'idle',
		provider_name: 'Kit',
		model: 'opus-5-5',
		permission_mode: 'auto',
		updated_at: '2026-01-01T00:00:00Z',
		context: { used_tokens: 610, window_tokens: 1000, fraction: 0.61 },
		...extra
	} as unknown as Session);
	ctrl.session.view = { roots: [{ id: 'a', name: 'Main', state: 'AGENT_STATE_WAITING', children: [] }], lost: false } as never;
	render(FollowUpBox, { ctrl, s: ctrl.session, compact: true, onfilters: vi.fn(), oncontext: vi.fn() });
	return { ctrl, composer: screen.getByTestId('composer'), field: screen.getByRole('textbox', { name: 'Follow-up' }) };
}

describe('the phone composer, unfocused (IMM-3314)', () => {
	it('shows attach, the chevron, the context ring with its value, and no model (the model and shield are in the panel, IMM-3377)', () => {
		const { ctrl } = phone();
		expect(screen.getByRole('button', { name: 'Attach files' })).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Options' })).toBeNull();
		expect(screen.getByTestId('composer-details-toggle')).toBeTruthy();
		const row = screen.getByTestId('composer-row-tools');
		expect(within(row).getByTestId('context-button').textContent).toContain('61%');
		expect(within(row).queryByRole('button', { name: /Permission mode/ })).toBeNull();
		expect(within(row).queryByTestId('change-model')).toBeNull();
		expect(screen.getByTestId('composer').classList.contains('focused')).toBe(false);
		ctrl.destroy();
	});
});

describe('focus on the phone composer (IMM-3314)', () => {
	it('folds the ring, mode and model when the field takes focus, and keeps attach', async () => {
		const { ctrl, composer, field } = phone();
		await fireEvent.focusIn(field);
		expect(composer.classList.contains('focused')).toBe(true);
		expect(screen.getByRole('button', { name: 'Attach files' })).toBeTruthy();
		ctrl.destroy();
	});

	it('keeps the focused state when focus moves from the field to its attach button and back', async () => {
		const { ctrl, composer, field } = phone();
		const attach = screen.getByRole('button', { name: 'Attach files' });
		await fireEvent.focusIn(field);
		await fireEvent.focusOut(field, { relatedTarget: attach });
		await fireEvent.focusIn(attach);
		expect(composer.classList.contains('focused')).toBe(true);
		await fireEvent.focusOut(attach, { relatedTarget: field });
		await fireEvent.focusIn(field);
		expect(composer.classList.contains('focused')).toBe(true);
		ctrl.destroy();
	});

	it('restores the unfocused state when focus leaves the composer', async () => {
		const { ctrl, composer, field } = phone();
		await fireEvent.focusIn(field);
		await fireEvent.focusOut(field, { relatedTarget: document.body });
		expect(composer.classList.contains('focused')).toBe(false);
		ctrl.destroy();
	});

	it('does not fold when focus lands on the chevron, which is reached unfocused', async () => {
		const { ctrl, composer } = phone();
		const gear = screen.getByTestId('composer-details-toggle');
		await fireEvent.focusIn(gear);
		expect(composer.classList.contains('focused')).toBe(false);
		ctrl.destroy();
	});

	it('keeps the same field node across focus changes, so the keyboard stays up', async () => {
		const { ctrl, composer, field } = phone();
		await fireEvent.focusIn(field);
		await fireEvent.focusOut(field, { relatedTarget: document.body });
		await fireEvent.focusIn(field);
		expect(screen.getByRole('textbox', { name: 'Follow-up' })).toBe(field);
		expect(composer.classList.contains('focused')).toBe(true);
		ctrl.destroy();
	});
});

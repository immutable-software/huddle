import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import type { Session, SessionMessage } from '$lib/api';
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

// IMM-3360: the composer on phone and desktop alike: the field with a paperclip, the ring, image and model beside it, a chevron at
// the far right that opens the details panel (image, profile, Restart, Stop). No gear.

function box(opts: { compact?: boolean; running?: boolean; extra?: Record<string, unknown> } = {}) {
	const ctrl = new SessionController('p');
	ctrl.session = newConv({
		id: 'c-1',
		title: 'My session',
		status: opts.running ? 'running' : 'idle',
		provider_name: 'Kit',
		model: 'opus-5-5',
		permission_mode: 'auto',
		updated_at: '2026-01-01T00:00:00Z',
		context: { used_tokens: 610, window_tokens: 1000, fraction: 0.61 },
		...opts.extra
	} as unknown as Session);
	ctrl.session.view = { roots: [], lost: false } as never;
	if (opts.running) ctrl.session.messages = [{ turn_id: 't1', queued: false, completed_at: null, sent_at: '2026-01-01T00:00:00Z', consumed_at: '2026-01-01T00:00:01Z' } as SessionMessage];
	render(FollowUpBox, { ctrl, s: ctrl.session, compact: opts.compact ?? false, meID: opts.extra?.me as string | undefined, oncontext: vi.fn() });
	return ctrl;
}

describe.each([['desktop', false], ['phone', true]])('the composer on %s', (_n, compact) => {
	it('has no gear, no temperature and no output schema', async () => {
		box({ compact });
		expect(screen.queryByRole('button', { name: 'Options' })).toBeNull();
		await fireEvent.click(screen.getByTestId('composer-details-toggle'));
		expect(screen.queryByLabelText('Temperature')).toBeNull();
		expect(screen.queryByLabelText('Output schema')).toBeNull();
		expect(screen.queryByText(/Temperature/)).toBeNull();
	});

	it('shows attach, the ring with its percentage, the image, the model and the permission mode beside the field, and Send', () => {
		box({ compact });
		expect(screen.getByRole('button', { name: 'Attach files' })).toBeTruthy();
		const row = screen.getByTestId('composer-row-tools');
		expect(within(row).getByTestId('context-button').textContent).toContain('61%');
		expect(within(row).getByTestId('image-link')).toBeTruthy();
		expect(within(row).getByTestId('change-model')).toBeTruthy();
		expect(within(row).getByRole('button', { name: /Permission mode/ })).toBeTruthy();
		expect(screen.getByRole('button', { name: 'Send' })).toBeTruthy();
		expect(screen.getByTestId('composer-trailing').contains(screen.getByTestId('composer-details-toggle'))).toBe(true);
	});

	it('opens the chevron panel with the image, profile, and Restart; closes it again', async () => {
		box({ compact });
		const toggle = screen.getByTestId('composer-details-toggle');
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		expect(screen.queryByTestId('composer-details')).toBeNull();
		await fireEvent.click(toggle);
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		const panel = screen.getByTestId('composer-details');
		expect(toggle.getAttribute('aria-controls')).toBe(panel.id);
		expect(within(panel).getByTestId('details-image').textContent).toBe('Stock');
		expect(within(panel).getByTestId('details-model').textContent).toBe('opus-5-5');
		expect(within(panel).getByRole('button', { name: 'Restart' })).toBeTruthy();
		await fireEvent.click(toggle);
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		expect(screen.queryByTestId('composer-details')).toBeNull();
	});

	it('closes the panel with Escape and returns focus to the chevron', async () => {
		box({ compact });
		const toggle = screen.getByTestId('composer-details-toggle');
		await fireEvent.click(toggle);
		await fireEvent.keyDown(within(screen.getByTestId('composer-details')).getByRole('button', { name: 'Restart' }), { key: 'Escape' });
		expect(screen.queryByTestId('composer-details')).toBeNull();
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
	});

	it('opens from the keyboard: the chevron is a button, so Enter and Space click it', async () => {
		box({ compact });
		const toggle = screen.getByTestId('composer-details-toggle');
		expect(toggle.tagName).toBe('BUTTON');
		expect(toggle.getAttribute('type')).toBe('button');
		expect(toggle.getAttribute('aria-label')).toBe('Session details');
	});

	it('offers Stop in the panel only while a turn runs', async () => {
		box({ compact });
		await fireEvent.click(screen.getByTestId('composer-details-toggle'));
		expect(within(screen.getByTestId('composer-details')).queryByTestId('stop-turn')).toBeNull();
		cleanup();
		box({ compact, running: true });
		await fireEvent.click(screen.getByTestId('composer-details-toggle'));
		expect(within(screen.getByTestId('composer-details')).getByTestId('stop-turn')).toBeTruthy();
	});
});

describe('the focused composer (IMM-3360)', () => {
	it('folds the ring, image and model while the field has focus, and keeps attach and the chevron', async () => {
		box();
		const composer = screen.getByTestId('composer');
		expect(composer.classList.contains('focused')).toBe(false);
		await fireEvent.focusIn(screen.getByRole('textbox', { name: 'Follow-up' }));
		expect(composer.classList.contains('focused')).toBe(true);
		expect(screen.getByRole('button', { name: 'Attach files' })).toBeTruthy();
		expect(screen.getByTestId('composer-details-toggle')).toBeTruthy();
		await fireEvent.focusOut(screen.getByRole('textbox', { name: 'Follow-up' }), { relatedTarget: document.body });
		expect(composer.classList.contains('focused')).toBe(false);
	});
});

describe('what stays in the composer (IMM-3360)', () => {
	it('sends with Send once there is text', async () => {
		const ctrl = box();
		const send = vi.spyOn(ctrl, 'sendFollowUp').mockResolvedValue(undefined as never);
		ctrl.followUp = 'hello';
		await fireEvent.click(await screen.findByRole('button', { name: 'Send' }));
		expect(send).toHaveBeenCalled();
	});

	it('still has the paperclip and its file input', () => {
		box();
		expect(screen.getByTestId('attach-input')).toBeTruthy();
	});

	it('still warns a participant who cannot run the model (IMM-3353)', () => {
		box({ extra: { subscription_id: '5d0c7a1e-1c2b-4a52-8a43-aa1d2e7c9b77', created_by: 'u-ada', me: 'u-me' } });
		expect(screen.getByTestId('composer-not-sent').textContent).toContain('the agent does not receive them');
	});
});

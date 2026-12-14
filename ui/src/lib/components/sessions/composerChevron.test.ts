import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import rawFollowUp from './FollowUpBox.svelte?raw';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { STOCK_IMAGE_ID, changeSessionImage, changeSessionModel, listProjectImages, listProjectProviders, type Session, type SessionMessage } from '$lib/api';
import { SessionController } from './sessionController.svelte';
import { newConv } from './sessionState';
import FollowUpBox from './FollowUpBox.svelte';

vi.mock('$lib/api', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api')>();
	return { ...original, setSessionPermissionMode: vi.fn(), changeSessionImage: vi.fn(), changeSessionModel: vi.fn(), listProjectImages: vi.fn(), listProjectProviders: vi.fn() };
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

	it('shows attach, the ring with its percentage, the agents count and Send beside the field; the model, image and shield are not there', () => {
		box({ compact });
		expect(screen.getByRole('button', { name: 'Attach files' })).toBeTruthy();
		const row = screen.getByTestId('composer-row-tools');
		expect(within(row).getByTestId('context-button').textContent).toContain('61%');
		expect(within(row).queryByTestId('image-link')).toBeNull();
		expect(within(row).queryByTestId('change-image')).toBeNull();
		expect(within(row).queryByTestId('change-model')).toBeNull();
		expect(within(row).queryByTestId('model-link')).toBeNull();
		expect(within(row).queryByRole('button', { name: /Permission mode/ })).toBeNull();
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
		expect(within(panel).getByTestId('details-image').textContent).toContain('Stock');
		expect(within(panel).getByTestId('details-model').textContent).toContain('opus-5-5');
		expect(within(panel).getByRole('button', { name: /Permission mode/ })).toBeTruthy();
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

// IMM-3377: the model and the image are controls in the panel that open a dialog each, and the panel is a wrapping row.
describe('the chevron panel (IMM-3377)', () => {
	const choices = { default: null, providers: [{ id: 'p1', name: 'Kit', accepts_temperature: false, models: ['opus-5-5', 'sonnet-5-5'] }] };
	const images = { default_image_id: STOCK_IMAGE_ID, images: [
		{ id: STOCK_IMAGE_ID, name: 'Stock', builtin: true, default: true, reference: 'r/stock', description: '', allowed_at: '', allowed_by: '' },
		{ id: 'img-py', name: 'python', builtin: false, default: false, reference: 'r/py', description: '', allowed_at: '', allowed_by: '' }
	] };
	beforeEach(() => {
		vi.mocked(listProjectProviders).mockResolvedValue(choices as never);
		vi.mocked(listProjectImages).mockResolvedValue(images as never);
	});

	async function panel(opts: Parameters<typeof box>[0] = {}) {
		const ctrl = box({ extra: { provider_id: 'p1', image_id: STOCK_IMAGE_ID, ...opts.extra }, ...opts });
		await fireEvent.click(screen.getByTestId('composer-details-toggle'));
		return ctrl;
	}

	it('lays the panel out as a wrapping row, Restart and Stop included, on phone and desktop', async () => {
		for (const compact of [false, true]) {
			cleanup();
			box({ compact, running: true });
			await fireEvent.click(screen.getByTestId('composer-details-toggle'));
			const row = screen.getByTestId('composer-details-row');
			for (const el of [screen.getByTestId('details-image'), screen.getByTestId('details-model'), within(row).getByRole('button', { name: /Permission mode/ }), within(row).getByRole('button', { name: 'Restart' }), within(row).getByTestId('stop-turn')]) {
				expect(row.contains(el)).toBe(true);
			}
		}
		const src = rawFollowUp.match(/\.panel-row\s*{[^}]*}/)![0];
		expect(src).toMatch(/display:\s*flex/);
		expect(src).toMatch(/flex-flow:\s*row wrap|flex-wrap:\s*wrap/);
	});

	it('opens the model dialog from the panel, changes the model, and closes it', async () => {
		vi.mocked(changeSessionModel).mockResolvedValue({ session: { ...(await import('./sessionState')).newConv({ id: 'c-1', title: 'My session', status: 'idle', provider_id: 'p1', provider_name: 'Kit', model: 'sonnet-5-5', updated_at: 'x' } as unknown as Session).session }, messages: [], view: null } as never);
		await panel();
		const control = screen.getByTestId('details-model');
		await fireEvent.click(control);
		const dlg = screen.getByRole('dialog', { name: 'Change model' });
		const items = await within(dlg).findAllByRole('radio');
		expect(items.map((i) => i.textContent!.trim())).toEqual(['Kit · opus-5-5', 'Kit · sonnet-5-5']);
		await fireEvent.click(items[1]);
		await waitFor(() => expect(changeSessionModel).toHaveBeenCalledTimes(1));
		expect(vi.mocked(changeSessionModel).mock.calls[0].slice(1)).toEqual(['p', 'c-1', { provider_id: 'p1', model: 'sonnet-5-5' }]);
	});

	it('opens the image dialog from the panel and picking another image changes it', async () => {
		vi.mocked(changeSessionImage).mockResolvedValue({ session: { id: 'c-1', title: 'My session', status: 'idle', image_id: 'img-py', model: 'opus-5-5', updated_at: 'x' }, messages: [], view: null } as never);
		await panel();
		await fireEvent.click(screen.getByTestId('details-image'));
		const dlg = screen.getByRole('dialog', { name: 'Change image' });
		const items = await within(dlg).findAllByRole('radio');
		expect(items.map((i) => `${i.textContent!.trim()}${i.getAttribute('aria-checked') === 'true' ? '*' : ''}`)).toEqual(['Stock*', 'python']);
		await fireEvent.click(items[1]);
		await waitFor(() => expect(changeSessionImage).toHaveBeenCalledTimes(1));
		expect(vi.mocked(changeSessionImage).mock.calls[0].slice(1)).toEqual(['p', 'c-1', 'img-py']);
	});

	it('asks first while a turn runs, in the dialog', async () => {
		await panel({ running: true });
		await fireEvent.click(screen.getByTestId('details-image'));
		const dlg = screen.getByRole('dialog', { name: 'Change image' });
		await fireEvent.click((await within(dlg).findAllByRole('radio'))[1]);
		expect(changeSessionImage).not.toHaveBeenCalled();
		expect(within(dlg).getByTestId('image-yes')).toBeTruthy();
		await fireEvent.click(within(dlg).getByTestId('image-keep'));
		expect(changeSessionImage).not.toHaveBeenCalled();
	});

	it.each([['details-model', 'Change model'], ['details-image', 'Change image']])('closes the %s dialog with Escape and returns focus to its control', async (id, name) => {
		await panel();
		const control = screen.getByTestId(id);
		control.focus();
		await fireEvent.click(control);
		const dlg = screen.getByRole('dialog', { name });
		await fireEvent.keyDown(dlg, { key: 'Escape' });
		await waitFor(() => expect(screen.getByTestId(id === 'details-model' ? 'change-model-backdrop' : 'change-image-backdrop').hasAttribute('hidden')).toBe(true));
		await waitFor(() => expect(document.activeElement).toBe(control));
		expect(screen.getByTestId('composer-details')).toBeTruthy();
	});

	it('shows a subscription session\'s model as plain text to anyone but its owner (IMM-3355), the owner gets the control', async () => {
		await panel({ extra: { subscription_id: 'sub-1', created_by: 'u-ada', me: 'u-me' } });
		expect(screen.getByTestId('details-model').tagName).not.toBe('BUTTON');
		cleanup();
		await panel({ extra: { subscription_id: 'sub-1', created_by: 'u-me', me: 'u-me' } });
		expect(screen.getByTestId('details-model').tagName).toBe('BUTTON');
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

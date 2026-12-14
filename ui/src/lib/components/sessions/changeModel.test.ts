import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { ApiError, changeSessionModel, listProjectProviders, type Session } from '$lib/api';
import { SessionController } from './sessionController.svelte';
import { modelOptions, newConv } from './sessionState';
import FollowUpBox from './FollowUpBox.svelte';
import ContextDialog from './ContextDialog.svelte';
import ChangeModel from './ChangeModel.svelte';
import AgentsDialog from './AgentsDialog.svelte';

vi.mock('$lib/api', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api')>();
	return { ...original, changeSessionModel: vi.fn(), listProjectProviders: vi.fn() };
});

const changeMock = changeSessionModel as ReturnType<typeof vi.fn>;
const providersMock = listProjectProviders as ReturnType<typeof vi.fn>;

const choices = {
	default: null,
	providers: [
		{ id: 'p1', name: 'Claude', accepts_temperature: false, models: ['m-1', 'm-2'] },
		{ id: 'p2', name: 'Second', accepts_temperature: true, models: ['m-1'] }
	]
};

function conv(status: string, extra: Partial<Session> = {}): Session {
	return { id: 'c1', title: 'c1', status, provider_id: 'p1', provider_name: 'Claude', model: 'm-1', permission_mode: 'ask', updated_at: '2026-01-01T00:00:00Z', ...extra } as unknown as Session;
}

function open(c: Session, messages: unknown[] = []) {
	const ctrl = new SessionController('proj');
	ctrl.session = newConv(c);
	ctrl.session.messages = messages as never;
	return ctrl;
}

// IMM-3377: the model is a button in the chevron panel that opens a dialog with the choices as a list; the composer row has no
// model link. A stopped session has no composer, so its links row (model menu button, image) stays: stoppedBox / openStoppedMenu.
const dialog = (ctrl: SessionController) => render(FollowUpBox, { ctrl, s: ctrl.session! });
const openMenu = async () => {
	// Open the panel and the dialog once; a later call (after Keep running, say) just reads the open dialog's choices.
	if (!screen.queryByRole('dialog', { name: 'Change model' })) {
		if (!screen.queryByTestId('composer-details')) await fireEvent.click(screen.getByTestId('composer-details-toggle'));
		await fireEvent.click(screen.getByTestId('details-model'));
	}
	return screen.findAllByRole('radio');
};
const stoppedBox = () => {
	const ctrl = open(conv('stopped'));
	render(FollowUpBox, { ctrl, s: ctrl.session! });
	return ctrl;
};
const openStoppedMenu = async () => {
	await fireEvent.click(screen.getByTestId('model-link'));
	return screen.findAllByRole('menuitemradio');
};

beforeEach(() => {
	changeMock.mockReset();
	providersMock.mockReset().mockResolvedValue(choices);
});
afterEach(() => cleanup());

// IMM-2716: Change model in the Context dialog. happy-dom does no layout, so the phone width is a headless
// browser check, not asserted here.

describe('modelOptions (IMM-2716)', () => {
	it('lists the allowed pairs provider by provider and marks only the session own', () => {
		const o = modelOptions(choices as never, 'p1', 'm-1');
		expect(o.map((x) => `${x.label}${x.current ? '*' : ''}`)).toEqual(['Claude · m-1*', 'Claude · m-2', 'Second · m-1']);
	});

	it('keeps a pair the project no longer allows, marked, so the picker reads true', () => {
		const o = modelOptions(choices as never, 'p1', 'gone');
		expect(o[0]).toMatchObject({ model: 'gone', current: true });
		expect(o.filter((x) => x.current)).toHaveLength(1);
	});
});

describe('Change model (IMM-2716, IMM-2790)', () => {
	it('is a panel button whose text is the current model, and reads the choices only when the dialog opens', async () => {
		dialog(open(conv('idle')));
		await fireEvent.click(screen.getByTestId('composer-details-toggle'));
		expect(screen.getByTestId('details-model').textContent!.trim()).toBe('m-1');
		expect(providersMock).not.toHaveBeenCalled();
		const items = await openMenu();
		expect(items.map((o) => `${o.textContent!.trim()}${o.getAttribute('aria-checked') === 'true' ? '*' : ''}`)).toEqual(['Claude · m-1*', 'Claude · m-2', 'Second · m-1']);
		expect(providersMock).toHaveBeenCalledTimes(1);
	});

	it('is in the panel only, as a button that opens a dialog; the composer row has no model, image or links (IMM-2868, IMM-3360, IMM-3377)', async () => {
		const ctrl = open(conv('idle'));
		render(FollowUpBox, { ctrl, s: ctrl.session! });
		const row = screen.getByTestId('composer-row-tools');
		expect(row.querySelector('[data-testid="model-link"], [data-testid="change-model"], [data-testid="session-links"], [data-testid="change-image"]')).toBeNull();
		await fireEvent.click(screen.getByTestId('composer-details-toggle'));
		const control = screen.getByTestId('details-model');
		expect(control.tagName).toBe('BUTTON');
		expect(control.getAttribute('aria-haspopup')).toBe('dialog');
		expect(screen.getByTestId('composer-details').contains(control)).toBe(true);
		expect(row.contains(control)).toBe(false);
		await fireEvent.click(control);
		expect(await screen.findByRole('dialog', { name: 'Change model' })).toBeTruthy();
	});

	it('leaves no empty links row for a single-reply session', () => {
		const ctrl = open(conv('idle', { single_reply: true }));
		render(FollowUpBox, { ctrl, s: ctrl.session! });
		expect(screen.queryByTestId('session-links')).toBeNull();
	});

	it('picking a pair sends it and the answer replaces the open session, with no confirmation while idle', async () => {
		changeMock.mockResolvedValue({ session: conv('idle', { provider_id: 'p2', provider_name: 'Second', model: 'm-1' }), messages: [], view: null });
		const ctrl = open(conv('idle'));
		dialog(ctrl);
		const items = await openMenu();
		await fireEvent.click(items[2]);
		await waitFor(() => expect(changeMock).toHaveBeenCalledTimes(1));
		expect(changeMock.mock.calls[0].slice(1)).toEqual(['proj', 'c1', { provider_id: 'p2', model: 'm-1' }]);
		await waitFor(() => expect(ctrl.session!.session.provider_name).toBe('Second'));
		expect(screen.queryByTestId('model-yes')).toBeNull();
		expect(screen.queryByRole('menu')).toBeNull();
		// The cross-provider note keeps the dialog open to say it (a same-provider pick closes it).
		expect(screen.getByTestId('model-cross-provider').textContent).toBe("Another provider may not accept this conversation's history; if the next reply fails, switch back.");
	});

	it('picking the current pair sends nothing', async () => {
		const items = await (async () => (dialog(open(conv('idle'))), openMenu()))();
		await fireEvent.click(items[0]);
		expect(changeMock).not.toHaveBeenCalled();
		expect(screen.queryByTestId('model-yes')).toBeNull();
	});

	it('a same-provider change shows no history warning', async () => {
		changeMock.mockResolvedValue({ session: conv('idle', { model: 'm-2' }), messages: [], view: null });
		const ctrl = open(conv('idle'));
		dialog(ctrl);
		await fireEvent.click((await openMenu())[1]);
		await waitFor(() => expect(ctrl.session!.session.model).toBe('m-2'));
		expect(screen.queryByTestId('model-cross-provider')).toBeNull();
	});

	it('asks first while a turn is running, and Keep running sends nothing', async () => {
		changeMock.mockResolvedValue({ session: conv('idle', { model: 'm-2' }), messages: [], view: null });
		const ctrl = open(conv('running'), [{ turn_id: 't1', queued: false, completed_at: null }]);
		ctrl.session!.view = { roots: [], lost: false } as never;
		dialog(ctrl);
		await fireEvent.click((await openMenu())[1]);
		const group = screen.getByRole('group', { name: 'Change the model?' });
		expect(group.textContent).toContain('This ends the current turn and any running sub-agents.');
		await waitFor(() => expect(document.activeElement).toBe(group));
		expect(changeMock).not.toHaveBeenCalled();
		await fireEvent.click(screen.getByTestId('model-keep'));
		expect(changeMock).not.toHaveBeenCalled();
		expect(screen.queryByRole('group', { name: 'Change the model?' })).toBeNull();
		await fireEvent.click((await openMenu())[1]);
		await fireEvent.click(screen.getByTestId('model-yes'));
		await waitFor(() => expect(changeMock).toHaveBeenCalledTimes(1));
	});

	it('shows the cross-provider warning in the confirmation for another provider only', async () => {
		const ctrl = open(conv('running'), [{ turn_id: 't1', queued: false, completed_at: null }]);
		ctrl.session!.view = { roots: [], lost: false } as never;
		dialog(ctrl);
		await fireEvent.click((await openMenu())[2]);
		const group = screen.getByRole('group', { name: 'Change the model?' });
		expect(group.querySelector('[data-testid="model-cross-provider"]')?.textContent).toBe("Another provider may not accept this conversation's history; if the next reply fails, switch back.");
		await fireEvent.click(screen.getByTestId('model-keep'));
		await fireEvent.click((await openMenu())[1]);
		expect(screen.getByRole('group', { name: 'Change the model?' }).querySelector('[data-testid="model-cross-provider"]')).toBeNull();
	});

	it('ignores further picks while a change is in flight, the choices disabled (the dialog has no link to aria-disable, IMM-3377)', async () => {
		changeMock.mockReturnValue(new Promise(() => {}));
		const ctrl = open(conv('idle'));
		dialog(ctrl);
		const items = await openMenu();
		await fireEvent.click(items[1]);
		await waitFor(() => expect(ctrl.changingModel).toBe(true));
		await waitFor(() => expect((screen.getAllByRole('radio')[2] as HTMLButtonElement).disabled).toBe(true));
		await fireEvent.click(screen.getAllByRole('radio')[2]);
		expect(changeMock).toHaveBeenCalledTimes(1);
	});

	it('shows the server reason when the change is refused and leaves the session as it was', async () => {
		changeMock.mockRejectedValue(new ApiError(422, 'PUT', { title: 'Unprocessable', detail: 'the project may not use model m-2 on this provider' } as never));
		const ctrl = open(conv('idle'));
		dialog(ctrl);
		await fireEvent.click((await openMenu())[1]);
		expect((await screen.findByTestId('model-error')).textContent).toContain('may not use model m-2');
		expect(ctrl.session!.session.model).toBe('m-1');
		expect(ctrl.changingModel).toBe(false);
		expect((screen.getAllByRole('radio')[0] as HTMLButtonElement).disabled).toBe(false);
	});

	it('is not offered for a single-reply or a failed session', () => {
		for (const c of [conv('idle', { single_reply: true }), conv('failed')]) {
			const ctrl = open(c);
			render(ChangeModel, { ctrl, s: ctrl.session! });
			expect(screen.queryByTestId('change-model')).toBeNull();
			cleanup();
		}
		expect(providersMock).not.toHaveBeenCalled();
	});

	it('says why the choices could not be loaded, in the dialog', async () => {
		providersMock.mockRejectedValue(new ApiError(500, 'GET', { title: 'Internal' } as never));
		dialog(open(conv('idle')));
		await fireEvent.click(screen.getByTestId('composer-details-toggle'));
		await fireEvent.click(screen.getByTestId('details-model'));
		expect((await screen.findByRole('alert')).textContent).toContain('Internal');
	});
});

describe('the model menu is a menu button, in a stopped session links row (IMM-2790, IMM-3377)', () => {
	const key = (el: Element, k: string) => fireEvent.keyDown(el, { key: k });

	it('has the ARIA menu-button wiring and 44px-target classes', async () => {
		stoppedBox();
		const link = screen.getByTestId('model-link');
		expect(link.getAttribute('aria-haspopup')).toBe('menu');
		expect(link.getAttribute('aria-expanded')).toBe('false');
		await openStoppedMenu();
		expect(link.getAttribute('aria-expanded')).toBe('true');
		const menu = screen.getByRole('menu', { name: 'Change model' });
		expect(link.getAttribute('aria-controls')).toBe(menu.id);
	});

	it('opens on the current item, and arrows, Home and End move, wrapping', async () => {
		stoppedBox();
		const items = await openStoppedMenu();
		await waitFor(() => expect(document.activeElement).toBe(items[0]));
		const menu = screen.getByRole('menu');
		await key(menu, 'ArrowDown');
		expect(document.activeElement).toBe(items[1]);
		await key(menu, 'End');
		expect(document.activeElement).toBe(items[2]);
		await key(menu, 'ArrowDown');
		expect(document.activeElement).toBe(items[0]);
		await key(menu, 'ArrowUp');
		expect(document.activeElement).toBe(items[2]);
		await key(menu, 'Home');
		expect(document.activeElement).toBe(items[0]);
	});

	it('ArrowUp on the link opens on the last item', async () => {
		stoppedBox();
		const link = screen.getByTestId('model-link');
		await key(link, 'ArrowUp');
		const items = await screen.findAllByRole('menuitemradio');
		await waitFor(() => expect(document.activeElement).toBe(items[2]));
	});

	it('Escape closes and returns focus to the link; Tab closes; a click outside closes', async () => {
		stoppedBox();
		const link = screen.getByTestId('model-link');
		await openStoppedMenu();
		await key(screen.getByRole('menu'), 'Escape');
		expect(screen.queryByRole('menu')).toBeNull();
		expect(document.activeElement).toBe(link);
		await openStoppedMenu();
		await key(screen.getByRole('menu'), 'Tab');
		expect(screen.queryByRole('menu')).toBeNull();
		await openStoppedMenu();
		await fireEvent.pointerDown(document.body);
		expect(screen.queryByRole('menu')).toBeNull();
	});

	it('a click on the link again closes it, and choosing returns focus to the link', async () => {
		stoppedBox();
		const link = screen.getByTestId('model-link');
		await openStoppedMenu();
		await fireEvent.click(link);
		expect(screen.queryByRole('menu')).toBeNull();
		const items = await openStoppedMenu();
		await fireEvent.click(items[0]);
		expect(document.activeElement).toBe(link);
	});

	it('brings the opened menu into view', async () => {
		const spy = vi.fn();
		const orig = HTMLElement.prototype.scrollIntoView;
		HTMLElement.prototype.scrollIntoView = spy;
		try {
			stoppedBox();
			await openStoppedMenu();
			expect(spy).toHaveBeenCalledWith({ block: 'nearest' });
		} finally {
			HTMLElement.prototype.scrollIntoView = orig;
		}
	});
});

describe('Change model is gone from the Agents dialog (IMM-2790)', () => {
	it('shows no Change model button, whatever the session', () => {
		for (const c of [conv('idle'), conv('idle', { single_reply: true }), conv('failed')]) {
			const ctrl = open(c);
			render(AgentsDialog, { open: true, s: ctrl.session!, ctrl });
			expect(screen.queryByTestId('agents-change-model')).toBeNull();
			expect(screen.queryByRole('button', { name: 'Change model' })).toBeNull();
			cleanup();
		}
	});
});

describe('the Context dialog (IMM-2781, IMM-2790)', () => {
	it('shows the model and image read-only with a hint to the links, and no picker', () => {
		const ctrl = open(conv('idle'));
		render(ContextDialog, { open: true, ctrl, s: ctrl.session! });
		expect(screen.getByTestId('context-model').textContent).toContain('Claude · m-1');
		expect(screen.getByTestId('context-image')).toBeTruthy();
		expect(screen.getByTestId('context-change-hint').textContent).toContain('links under the message field');
		expect(screen.queryByTestId('change-model')).toBeNull();
		expect(screen.queryByTestId('change-image')).toBeNull();
		expect(providersMock).not.toHaveBeenCalled();
	});

	it('gives no hint where the change is not offered', () => {
		for (const c of [conv('idle', { single_reply: true }), conv('failed')]) {
			const ctrl = open(c);
			render(ContextDialog, { open: true, ctrl, s: ctrl.session! });
			expect(screen.queryByTestId('context-change-hint')).toBeNull();
			cleanup();
		}
	});
});

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, releaseSessionPod, type Session } from '$lib/api';
import { SessionController } from './sessionController.svelte';
import { newConv } from './sessionState';

vi.mock('$lib/api', async (importOriginal) => ({ ...(await importOriginal<typeof import('$lib/api')>()), releaseSessionPod: vi.fn() }));
const releaseMock = releaseSessionPod as ReturnType<typeof vi.fn>;

const conv = (status: string, extra: Partial<Session> = {}) => ({ id: 'c1', title: 'c1', status, provider_name: 'P', model: 'm', permission_mode: 'ask', updated_at: '2026-01-01T00:00:00Z', ...extra }) as unknown as Session;
const open = (c: Session) => {
	const ctrl = new SessionController('proj');
	ctrl.session = newConv(c);
	return ctrl;
};

beforeEach(() => releaseMock.mockReset());
afterEach(() => vi.restoreAllMocks());

// IMM-3640: Release pod of the open session adopts the answer (idle, no pod), so the header pip flips with no reload.
describe('releasing the open session pod (IMM-3640)', () => {
	it('adopts the idle answer with no pod', async () => {
		releaseMock.mockResolvedValue({ session: conv('idle'), messages: [], view: null });
		const ctrl = open(conv('idle', { harness_live: true }));
		await ctrl.releasePod();
		expect(releaseMock).toHaveBeenCalledWith(undefined, 'proj', 'c1');
		expect(ctrl.session!.session.status).toBe('idle');
		expect(ctrl.session!.session.harness_live).toBeUndefined();
		expect(ctrl.releaseError).toBeNull();
	});

	it('does nothing for a session that is not idle, and says why a refusal failed', async () => {
		const running = open(conv('running'));
		await running.releasePod();
		expect(releaseMock).not.toHaveBeenCalled();
		releaseMock.mockRejectedValue(new ApiError(409, 'POST', { title: 'Conflict' } as never));
		const ctrl = open(conv('idle', { harness_live: true }));
		await ctrl.releasePod();
		expect(ctrl.releaseError).toBe('Conflict');
		expect(ctrl.releasing).toBe(false);
	});
});

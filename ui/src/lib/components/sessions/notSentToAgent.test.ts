import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { ApiError, getSession, listSessionEvents, listSessionPage, listProjectProviders, sendSessionMessage, type Session, type SessionMessage } from '$lib/api';
import { sessionStream } from '$lib/agentEvent';
import { userDirectory } from '$lib/userDirectory.svelte';
import SessionStream from '../SessionStream.svelte';
import FollowUpBox from './FollowUpBox.svelte';
import { SessionController } from './sessionController.svelte';
import { cannotRunModel, newConv, notSentNote, sendErrorText } from './sessionState';
import { messageField, typeMarkdown } from './editorTestKit';

// IMM-3353: a participant who may post but may not run the model sends to the chat, not to the agent.

vi.mock('$lib/api', async (importOriginal) => ({
	...(await importOriginal<typeof import('$lib/api')>()),
	listSessionPage: vi.fn(),
	listProjectProviders: vi.fn(),
	sendSessionMessage: vi.fn(),
	getSession: vi.fn(),
	listSessionEvents: vi.fn(),
	listUsers: vi.fn(async (_c: unknown, subjects: string[]) =>
		[
			{ subject: 'u-me', name: 'Me Myself' },
			{ subject: 'u-ada', name: 'Ada Lovelace' }
		].filter((u) => subjects.includes(u.subject))
	)
}));

const sendMock = sendSessionMessage as ReturnType<typeof vi.fn>;

function session(extra: Partial<Session> = {}): Session {
	return {
		id: 'c1',
		title: 'c1',
		status: 'idle',
		provider_name: 'Claude subscription',
		model: 'sonnet',
		created_by: 'u-ada',
		subscription_id: '5d0c7a1e-1c2b-4a52-8a43-aa1d2e7c9b77',
		updated_at: '2026-01-01T00:00:00Z',
		...extra
	} as unknown as Session;
}

const message = (n: number, extra: Partial<SessionMessage> = {}): SessionMessage =>
	({
		n,
		message: `message ${n}`,
		prompt_id: `p${n}`,
		turn_id: '',
		sent_at: '2026-12-14T00:00:00Z',
		completed_at: '2026-12-14T00:00:00Z',
		success: null,
		created_by: 'u-me',
		queued: false,
		consumed_at: null,
		fresh: false,
		...extra
	}) as unknown as SessionMessage;

const notSent = (n: number) => message(n, { agent_delivery: 'not_sent', agent_delivery_reason: 'subscription_owner_only' });

beforeEach(() => {
	userDirectory.clear();
	vi.mocked(listSessionPage).mockResolvedValue({ sessions: [], next_cursor: null } as never);
	vi.mocked(listProjectProviders).mockResolvedValue({ providers: [], default: null } as never);
	vi.mocked(getSession).mockResolvedValue({ session: session(), messages: [], view: null } as never);
	vi.mocked(listSessionEvents).mockResolvedValue({ events: [], next_after_seq: 0 } as never);
	sendMock.mockReset();
});
afterEach(cleanup);

describe('who can run the model (IMM-3353)', () => {
	it('is everyone but a participant of an unshared subscription session', () => {
		expect(cannotRunModel(session(), 'u-me')).toBe(true);
		expect(cannotRunModel(session(), 'u-ada')).toBe(false);
		expect(cannotRunModel(session({ subscription_shared: true }), 'u-me')).toBe(false);
		expect(cannotRunModel(session({ subscription_id: undefined }), 'u-me')).toBe(false);
		expect(cannotRunModel(session(), undefined)).toBe(false);
	});

	it('names the owner in the note', () => {
		expect(notSentNote('Ada Lovelace')).toBe("Not sent to the agent: only Ada Lovelace can run this session's model.");
	});
});

describe('a failed send says the server reason for a 403 (IMM-3353)', () => {
	it('shows the problem detail, not the generic permission line', () => {
		const e = new ApiError(403, 'POST x', { title: 'Forbidden', status: 403, detail: 'a project token cannot message a conversation on a Claude subscription' } as never);
		expect(sendErrorText(e, 'fallback')).toBe('a project token cannot message a conversation on a Claude subscription');
	});

	it('falls back to the generic line for a 403 with no reason, and reads other errors as before', () => {
		expect(sendErrorText(new ApiError(403, 'POST x', undefined as never), 'fallback')).toBe('You do not have permission to do that.');
		expect(sendErrorText(new Error('x'), 'fallback')).toBe('fallback');
	});
});

describe('a message not sent to the agent in the stream (IMM-3353)', () => {
	it('has its own turn state, whatever its other fields say', () => {
		const [entry] = sessionStream([notSent(2)], [], false);
		expect(entry.turn).toBe('not_sent');
		expect(sessionStream([message(1, { turn_id: '', completed_at: null })], [], false)[0].turn).toBe('unsent');
	});

	it('shows a note naming the owner under it, and none under an ordinary message', async () => {
		render(SessionStream, { entries: sessionStream([message(1, { turn_id: 't', success: true, created_by: 'u-ada' }), notSent(2)], [], false), ownerID: 'u-ada', meID: 'u-me' });
		await waitFor(() => expect(screen.getByTestId('not-sent-note').textContent).toBe("Not sent to the agent: only Ada Lovelace can run this session's model."));
		expect(screen.getAllByTestId('not-sent-note')).toHaveLength(1);
	});

	it('says the owner when it does not know who that is', () => {
		render(SessionStream, { entries: sessionStream([notSent(2)], [], false) });
		expect(screen.getByTestId('not-sent-note').textContent).toBe("Not sent to the agent: only the owner can run this session's model.");
	});
});

function box(s: Session, meID = 'u-me') {
	const ctrl = new SessionController('proj');
	ctrl.session = newConv(s);
	render(FollowUpBox, { ctrl, s: ctrl.session, meID });
	return ctrl;
}

describe('the composer warns first (IMM-3353)', () => {
	it('tells a participant who cannot run the model that the agent will not get their message', async () => {
		box(session());
		await waitFor(() => expect(screen.getByTestId('composer-not-sent').textContent).toContain("only Ada Lovelace can run this session's model"));
		expect(screen.getByTestId('composer-not-sent').textContent).toContain('the agent does not receive them');
	});

	it.each([
		['the owner', session(), 'u-ada'],
		['a shared subscription', session({ subscription_shared: true }), 'u-me'],
		['a session on a provider', session({ subscription_id: undefined }), 'u-me']
	])('says nothing for %s', (_n, s, me) => {
		box(s, me);
		expect(screen.queryByTestId('composer-not-sent')).toBeNull();
	});
});

describe('sending a message not sent to the agent (IMM-3353)', () => {
	it('adds it to the chat and starts no turn', async () => {
		sendMock.mockResolvedValue(notSent(2));
		const ctrl = box(session());
		await typeMarkdown(messageField('Follow-up'), 'can I use this?');
		await fireEvent.click(screen.getByRole('button', { name: 'Send' }));
		await vi.waitFor(() => expect(ctrl.session?.messages.map((m) => m.n)).toEqual([2]));
		expect(ctrl.session?.session.status).toBe('idle');
		expect(ctrl.followError).toBeNull();
	});

	it('shows the server reason when the send is refused with 403', async () => {
		sendMock.mockRejectedValue(new ApiError(403, 'POST x', { title: 'Forbidden', status: 403, detail: 'a project token cannot message a conversation on a Claude subscription' } as never));
		const ctrl = box(session());
		await typeMarkdown(messageField('Follow-up'), 'hello');
		await fireEvent.click(screen.getByRole('button', { name: 'Send' }));
		await vi.waitFor(() => expect(ctrl.followError).toBe('a project token cannot message a conversation on a Claude subscription'));
	});
});

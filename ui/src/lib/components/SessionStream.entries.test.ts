import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/svelte';
import SessionStream from './SessionStream.svelte';
import { sessionStream } from '$lib/agentEvent';
import { listUsers, type SessionMessage, type DirectoryUser, type LabEvent } from '$lib/api';
import { withToolSummary } from '$lib/displayFilter';
import { avatarSlot } from '$lib/avatarColor';
import { userDirectory } from '$lib/userDirectory.svelte';

vi.mock('$lib/api', async (importOriginal) => ({ ...(await importOriginal<typeof import('$lib/api')>()), listUsers: vi.fn() }));

afterEach(cleanup);

const ev = (seq: number, kind: string, body: Record<string, unknown>): LabEvent =>
	({ seq, kind, received_at: `2026-11-18T00:00:${String(seq).padStart(2, '0')}Z`, event: { agent_event: { agent_id: 'a', [kind]: body } } }) as unknown as LabEvent;

let n = 0;
const from = (created_by: string, text = 'hello'): SessionMessage =>
	({ n: ++n, message: text, prompt_id: 'p', turn_id: 't', sent_at: '2026-11-18T00:00:00Z', completed_at: null, success: true, created_by, queued: false, consumed_at: null, fresh: false }) as unknown as SessionMessage;

const ada: DirectoryUser = { subject: '700000000000000000001', name: 'Ada Example', email: 'ada@example.com' };
const bob: DirectoryUser = { subject: '700000000000000000002', name: 'Bob Example', email: 'bob@example.com' };

beforeEach(() => {
	userDirectory.clear();
	vi.mocked(listUsers).mockReset();
	vi.mocked(listUsers).mockImplementation(async (_c, subjects) => [ada, bob].filter((u) => subjects.includes(u.subject)));
});

describe('stream entries (IMM-3359)', () => {
	it("names the model on the agent's green sender line, above the body", () => {
		const { container } = render(SessionStream, { entries: sessionStream([], [ev(1, 'message', { text: 'an answer' })], false), model: 'claude-opus-5-5' });
		const li = container.querySelector('li[data-type="assistant"]')!;
		const sender = li.querySelector('[data-testid="sender"]')!;
		expect(sender.textContent).toBe('claude-opus-5-5');
		expect(sender.getAttribute('data-role')).toBe('agent');
		expect(li.getAttribute('data-tone')).toBe('assistant');
		expect(sender.compareDocumentPosition(li.querySelector('.prose')!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		// An agent has no avatar.
		expect(li.querySelector('[data-testid="sender-avatar"]')).toBeNull();
	});

	it('falls back to "assistant" when the model is not known', () => {
		const { container } = render(SessionStream, { entries: sessionStream([], [ev(1, 'message', { text: 'x' })], false) });
		expect(container.querySelector('li[data-type="assistant"] [data-testid="sender"]')?.textContent).toBe('assistant');
	});

	it("names a person on a blue sender line and puts their avatar at the entry's right edge", async () => {
		const { container } = render(SessionStream, { entries: sessionStream([from(ada.subject)], [], false) });
		const li = container.querySelector('li[data-type="user"]')!;
		await waitFor(() => expect(li.querySelector('[data-testid="sender"]')?.textContent).toBe('Ada Example'));
		const sender = li.querySelector('[data-testid="sender"]')!;
		expect(sender.getAttribute('data-role')).toBe('person');
		expect(li.getAttribute('data-tone')).toBe('user');
		const avatar = li.querySelector('[data-testid="sender-avatar"]')!;
		expect(avatar.parentElement).toBe(li);
		await waitFor(() => expect(avatar.textContent).toBe('A'));
		expect(li.hasAttribute('data-person')).toBe(true);
	});

	it('gives each person their own avatar colour, the same one on every message', async () => {
		const { container } = render(SessionStream, {
			entries: sessionStream([from(ada.subject, 'one'), from(bob.subject, 'two'), from(ada.subject, 'three')], [], false)
		});
		const slots = () => [...container.querySelectorAll('[data-testid="sender-avatar"]')].map((a) => a.getAttribute('data-avatar'));
		expect(slots()).toEqual([String(avatarSlot(ada.subject)), String(avatarSlot(bob.subject)), String(avatarSlot(ada.subject))]);
		expect(avatarSlot(ada.subject)).not.toBe(avatarSlot(bob.subject));
	});

	it('shows no "(you)" suffix inside the avatar and takes its letter from the name', async () => {
		vi.mocked(listUsers).mockImplementation(async (_c, subjects) => [{ subject: 'me1', name: 'Robin Vale' }].filter((u) => subjects.includes(u.subject)));
		const { container } = render(SessionStream, { entries: sessionStream([from('me1')], [], false), meID: 'me1' });
		await waitFor(() => expect(container.querySelector('[data-testid="sender"]')?.textContent).toBe('Robin Vale (you)'));
		expect(container.querySelector('[data-testid="sender-avatar"]')?.textContent).toBe('R');
	});

	describe('sender picture (IMM-3605)', () => {
		const pic = 'https://lh3.googleusercontent.com/a/ada';
		const withPic = (u: DirectoryUser) => vi.mocked(listUsers).mockImplementation(async (_c, subjects) => (subjects.includes(u.subject) ? [{ ...u, avatar: pic }] : []));

		it('shows the sender profile picture when they have one', async () => {
			withPic(ada);
			const { container } = render(SessionStream, { entries: sessionStream([from(ada.subject)], [], false) });
			await waitFor(() => expect(container.querySelector('[data-testid="sender-picture"]')).not.toBeNull());
			const img = container.querySelector('[data-testid="sender-picture"]')!;
			expect(img.getAttribute('src')).toBe(pic);
			expect(img.getAttribute('alt')).toBe('');
			expect(img.getAttribute('referrerpolicy')).toBe('no-referrer');
		});

		it('shows the initial when they have no picture', async () => {
			const { container } = render(SessionStream, { entries: sessionStream([from(ada.subject)], [], false) });
			await waitFor(() => expect(container.querySelector('[data-testid="sender-avatar"]')?.textContent).toBe('A'));
			expect(container.querySelector('[data-testid="sender-picture"]')).toBeNull();
		});

		it('falls back to the initial when the picture fails to load', async () => {
			withPic(ada);
			const { container } = render(SessionStream, { entries: sessionStream([from(ada.subject)], [], false) });
			await waitFor(() => expect(container.querySelector('[data-testid="sender-picture"]')).not.toBeNull());
			const img = container.querySelector('[data-testid="sender-picture"]')!;
			await fireEvent.error(img);
			await waitFor(() => expect(container.querySelector('[data-testid="sender-picture"]')).toBeNull());
			expect(container.querySelector('[data-testid="sender-avatar"]')?.textContent).toBe('A');
		});
	});

	it('draws tool activity as one orange line, expandable', () => {
		const entries = withToolSummary(sessionStream([], [ev(1, 'tool_started', { tool_call_id: 'c', name: 'Read' }), ev(2, 'tool_started', { tool_call_id: 'd', name: 'Grep' })], false), [], { messages: true, thoughts: true, tool_uses: false, hooks: false, timestamps: false });
		const { container } = render(SessionStream, { entries });
		const li = container.querySelector('li[data-kind="tool_summary"]')!;
		expect(li.textContent).toContain('Ran 2 tools');
		expect(li.getAttribute('data-tone')).toBe('tool');
		expect(li.querySelector('button.arrow[aria-expanded="false"]')).toBeTruthy();
	});

	it('keeps the other entry kinds: a notice, a thought and a tool call still render', () => {
		const entries = sessionStream(
			[],
			[
				ev(1, 'notice', { text: 'heads up' }),
				ev(2, 'thought', { text: 'thinking out loud' }),
				ev(3, 'tool_started', { tool_call_id: 'c', name: 'Read' }),
				ev(4, 'message', { text: 'done' })
			],
			false
		);
		const { container } = render(SessionStream, { entries, model: 'm' });
		for (const t of ['notice', 'thought', 'tool_started', 'assistant']) expect(container.querySelector(`li[data-type="${t}"]`), t).toBeTruthy();
		// Only a person's message has an avatar.
		expect(container.querySelectorAll('[data-testid="sender-avatar"]')).toHaveLength(0);
		expect(container.querySelector('li[data-type="thought"] .type')?.textContent).toBe('thought');
	});

	it('shows an attachment as an outlined chip with its glyph, name and size', () => {
		const m = { ...from(ada.subject, 'see file'), attachments: [{ name: 'side-menu.excalidraw', url: 'https://example.com/side-menu.excalidraw', size_bytes: 2202009, media_type: 'application/json' }] } as unknown as SessionMessage;
		const { container } = render(SessionStream, { entries: sessionStream([m], [], false) });
		const chip = container.querySelector('[data-testid="attachment-chip"]')!;
		expect(chip.querySelector('svg')).toBeTruthy();
		expect(chip.querySelector('.nm')?.textContent).toBe('side-menu.excalidraw');
		expect(chip.querySelector('.sz')?.textContent).toMatch(/2\.1\s*MB/);
	});
});

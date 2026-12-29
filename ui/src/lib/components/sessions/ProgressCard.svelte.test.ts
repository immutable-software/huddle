import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/svelte';
import { tick } from 'svelte';
import ProgressCard from './ProgressCard.svelte';
import ProgressCardHarness from './ProgressCardHarness.svelte';
import type { LabEvent } from '$lib/api';
import { keepSession, takeSession } from './sessionCache';
import { newConv } from './sessionState';
import type { SessionProgress } from '$lib/api/progress';

afterEach(cleanup);

const gauge = (o: Partial<SessionProgress> = {}): SessionProgress => ({
	title: 'IMM-3188 The new workflow editor',
	done: 9,
	total: 17,
	percent: 52,
	label: '9 of 17',
	updated_at: '2026-12-29T00:00:00Z',
	...o
});
const notice = (seq: number, code = 'progress_changed') => ({ seq, kind: 'notice', event: { notice: { code, text: 'x' } } }) as unknown as LabEvent;

describe('ProgressCard (IMM-3672)', () => {
	it('shows the title, a green progressbar and the value in words', async () => {
		const api = vi.fn().mockResolvedValue(gauge());
		render(ProgressCard, { props: { projectID: 'p', sessionID: 's', api } as never });
		expect(await screen.findByText('IMM-3188 The new workflow editor')).toBeTruthy();
		expect(screen.getByTestId('progress-label').textContent).toBe('9 of 17');
		const bar = screen.getByRole('progressbar');
		expect(bar.getAttribute('aria-valuenow')).toBe('52');
		expect(bar.getAttribute('aria-valuemin')).toBe('0');
		expect(bar.getAttribute('aria-valuemax')).toBe('100');
		expect(bar.getAttribute('aria-valuetext')).toBe('9 of 17');
	});

	it('shows a percentage gauge as 53%', async () => {
		const api = vi.fn().mockResolvedValue(gauge({ done: null, total: null, percent: 53, label: '53%' }));
		render(ProgressCard, { props: { projectID: 'p', sessionID: 's', api } as never });
		await waitFor(() => expect(screen.getByTestId('progress-label').textContent).toBe('53%'));
	});

	it('is not there when none is set', async () => {
		const api = vi.fn().mockResolvedValue(null);
		render(ProgressCard, { props: { projectID: 'p', sessionID: 's', api } as never });
		await waitFor(() => expect(api).toHaveBeenCalled());
		expect(screen.queryByTestId('progress-card')).toBeNull();
	});

	it('updates in place on a newer progress_changed notice, and hides when cleared', async () => {
		const api = vi.fn().mockResolvedValueOnce(gauge()).mockResolvedValueOnce(gauge({ done: 10, label: '10 of 17', percent: 58 })).mockResolvedValueOnce(null);
		const conv = $state<{ events: LabEvent[]; progress?: SessionProgress | null }>({ events: [] });
		render(ProgressCardHarness, { props: { conv, api } as never });
		await screen.findByText('9 of 17');
		// Another kind of notice reads nothing.
		conv.events = [notice(1, 'goal_changed')];
		await tick();
		expect(api).toHaveBeenCalledTimes(1);
		conv.events = [notice(2)];
		await screen.findByText('10 of 17');
		expect(screen.getAllByTestId('progress-card')).toHaveLength(1);
		expect(conv.progress?.label).toBe('10 of 17');
		conv.events = [notice(2), notice(3)];
		await waitFor(() => expect(screen.queryByTestId('progress-card')).toBeNull());
		expect(api).toHaveBeenCalledTimes(3);
		expect(conv.progress).toBeNull();
	});

	it('shows the cached gauge at once and refreshes it on mount; a failed read keeps it', async () => {
		let release!: (g: SessionProgress) => void;
		const api = vi.fn().mockImplementationOnce(() => new Promise((r) => (release = r))).mockRejectedValueOnce(new Error('down'));
		render(ProgressCard, { props: { projectID: 'p', sessionID: 's', progress: gauge({ label: '3 of 17' }), api } as never });
		expect(screen.getByTestId('progress-label').textContent).toBe('3 of 17');
		release(gauge());
		await screen.findByText('9 of 17');
	});

	it('the gauge stays on the session\'s cached copy, so a switch back shows it before any read', () => {
		const conv = newConv({ id: 'c1', title: 't' } as never);
		conv.loaded = conv.historyLoaded = true;
		conv.progress = gauge();
		keepSession('p', conv);
		expect(takeSession('p', 'c1')?.progress?.label).toBe('9 of 17');
	});
});

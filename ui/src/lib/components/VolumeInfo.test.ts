import VolumeInfo from './VolumeInfo.svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { ApiError } from '$lib/api';
import type { FilesVolume } from '$lib/api/storage';

vi.mock('$lib/api/storage', async (importOriginal) => {
	const original = await importOriginal<typeof import('$lib/api/storage')>();
	return { ...original, getProjectStorage: vi.fn(), getSessionStorage: vi.fn() };
});
import { getProjectStorage } from '$lib/api/storage';

afterEach(cleanup);

const volume: FilesVolume = { name: 'data', default: false, browsable: true, read_only: false, class: 'nfs', access_modes: ['ReadWriteMany'], size: '20Gi' };

describe('VolumeInfo', () => {
	it('falls back to the volume list fields when no claim matches, and retries a failed read', async () => {
		vi.mocked(getProjectStorage).mockRejectedValueOnce(new ApiError(500, 'GET', undefined)).mockResolvedValueOnce([]);
		render(VolumeInfo, { projectID: 'p', volume, onclose: () => {} });
		const dialog = await screen.findByRole('dialog');
		await waitFor(() => expect(within(dialog).getByRole('alert')).toBeTruthy());
		await fireEvent.click(within(dialog).getByRole('button', { name: 'Retry' }));
		await waitFor(() => expect(within(dialog).getByText('20Gi')).toBeTruthy());
		expect(within(dialog).getByText('no')).toBeTruthy();
	});

	it('closes with the Close button', async () => {
		vi.mocked(getProjectStorage).mockResolvedValue([]);
		const onclose = vi.fn();
		render(VolumeInfo, { projectID: 'p', volume, onclose });
		await fireEvent.click(await screen.findByRole('button', { name: 'Close' }));
		expect(onclose).toHaveBeenCalled();
	});
});

import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import AdminProviderNetworks from './AdminProviderNetworks.svelte';
import { ApiError, getProviderPrivateCIDRs, setProviderPrivateCIDRs } from '$lib/api';

vi.mock('$lib/api', async (importOriginal) => {
	const actual = (await importOriginal()) as Record<string, unknown>;
	return { ...actual, getProviderPrivateCIDRs: vi.fn(), setProviderPrivateCIDRs: vi.fn() };
});

const getMock = vi.mocked(getProviderPrivateCIDRs);
const setMock = vi.mocked(setProviderPrivateCIDRs);

beforeEach(() => {
	vi.clearAllMocks();
	getMock.mockResolvedValue({ install_cidrs: ['192.168.77.11/32'], organization_cidrs: [] });
});

describe('AdminProviderNetworks', () => {
	it('shows both lists as loaded', async () => {
		render(AdminProviderNetworks);
		expect(await screen.findByText('192.168.77.11/32')).toBeTruthy();
		expect(screen.getByText('No private network. Every private address is refused.')).toBeTruthy();
	});

	it('adds and removes entries and saves both lists', async () => {
		setMock.mockResolvedValue({ install_cidrs: ['192.168.77.11/32', '10.1.0.0/16'], organization_cidrs: ['10.1.0.0/16'] });
		render(AdminProviderNetworks);
		await screen.findByText('192.168.77.11/32');
		await fireEvent.input(screen.getByLabelText('Add a network to Install providers'), { target: { value: ' 10.1.0.0/16 ' } });
		await fireEvent.click(screen.getAllByRole('button', { name: 'Add' })[0]);
		await fireEvent.input(screen.getByLabelText('Add a network to Organization providers'), { target: { value: '10.1.0.0/16' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save networks' }));
		await waitFor(() => expect(setMock).toHaveBeenCalled());
		expect(setMock).toHaveBeenCalledWith(undefined, { install_cidrs: ['192.168.77.11/32', '10.1.0.0/16'], organization_cidrs: ['10.1.0.0/16'] });
		expect(await screen.findByText('Saved the private provider networks.')).toBeTruthy();

		await fireEvent.click(screen.getByRole('button', { name: 'Remove 10.1.0.0/16 from Install providers' }));
		expect(screen.queryByRole('button', { name: 'Remove 10.1.0.0/16 from Install providers' })).toBeNull();
	});

	it("shows the server's reason for a refused entry", async () => {
		setMock.mockRejectedValue(new ApiError(422, 'PUT', { type: 'about:blank', status: 422, title: 'Unprocessable Entity', detail: 'install_cidrs: "0.0.0.0/0" would allow every address' }));
		render(AdminProviderNetworks);
		await screen.findByText('192.168.77.11/32');
		await fireEvent.input(screen.getByLabelText('Add a network to Install providers'), { target: { value: '0.0.0.0/0' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save networks' }));
		expect((await screen.findByRole('alert')).textContent).toContain('would allow every address');
	});

	it('says so when the list cannot be read (403 for a non-admin)', async () => {
		getMock.mockRejectedValue(new ApiError(403, 'GET', { type: 'about:blank', status: 403, title: 'Forbidden', detail: 'forbidden' }));
		render(AdminProviderNetworks);
		expect((await screen.findByRole('alert')).textContent).toContain('You do not have permission');
	});
});

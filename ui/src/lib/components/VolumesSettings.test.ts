import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import VolumesSettings from './VolumesSettings.svelte';
import type { OptionItem, OptionLoader } from '$lib/api/integrations';

afterEach(cleanup);

const item = (value: string, over: Partial<OptionItem> = {}): OptionItem => ({ value, hint: 'driver.test', disabled: false, reason: '', isDefault: false, ...over });
const loader = (items: OptionItem[]): OptionLoader => async () => items;
const CLASSES = [item('longhorn'), item('nfs'), item('local', { disabled: true, reason: 'not admitted by the platform policy' })];

// The seeded row: only builtin is set.
const seeded = { builtin: { repos: { class: 'longhorn', size: '10Gi' }, sessions: { class: 'longhorn', access_mode: 'ReadWriteMany', size: '1Gi' } } };

async function setup(props: Record<string, unknown> = {}) {
	const onsave = vi.fn();
	render(VolumesSettings, { props: { config: seeded, optionLoader: loader(CLASSES), onsave, ...props } });
	await screen.findAllByRole('option', { name: /nfs/ });
	return onsave;
}

describe('VolumesSettings (IMM-3386)', () => {
	it('loads the seeded config: built-in values set, project volumes off, no raw keys as labels', async () => {
		await setup();
		expect((screen.getByLabelText('Storage class', { selector: '#volumes-repos-class' }) as HTMLSelectElement).value).toBe('longhorn');
		expect((screen.getByLabelText(/^Size/, { selector: '#volumes-sessions-size' }) as HTMLInputElement).value).toBe('1Gi');
		expect((screen.getByRole('switch') as HTMLInputElement).checked).toBe(false);
		expect(screen.queryByText('Classes projects may use')).toBeNull();
		expect(screen.getByText(/Off: projects cannot add volumes/)).toBeTruthy();
	});

	it('turns project volumes on with one class and saves the exact JSON', async () => {
		const onsave = await setup();
		await fireEvent.click(screen.getByRole('switch'));
		await fireEvent.click(screen.getByRole('checkbox', { name: 'nfs' }));
		await fireEvent.input(screen.getByLabelText('Smallest volume of nfs'), { target: { value: '2Gi' } });
		await fireEvent.input(screen.getByLabelText('Largest volume of nfs'), { target: { value: '50Gi' } });
		await fireEvent.input(screen.getByLabelText(/Volumes per project/), { target: { value: '5' } });
		await fireEvent.click(screen.getByRole('button', { name: /Save/ }));
		expect(onsave).toHaveBeenCalledWith({
			config: {
				...seeded,
				enabled: true,
				classes: [{ name: 'nfs', largest: '50Gi', smallest: '2Gi' }],
				org_cap: '200Gi',
				max_volumes: 5
			}
		});
	});

	it('does not offer a class the platform refuses, and shows why', async () => {
		await setup();
		await fireEvent.click(screen.getByRole('switch'));
		expect((screen.getByRole('checkbox', { name: 'local' }) as HTMLInputElement).disabled).toBe(true);
		expect(screen.getByText(/Unavailable: not admitted by the platform policy/)).toBeTruthy();
	});

	it('warns when on with no class ticked, and the warning goes when one is', async () => {
		await setup();
		await fireEvent.click(screen.getByRole('switch'));
		expect(screen.getByTestId('no-class-warning').textContent).toMatch(/Add a volume picker .* empty/);
		await fireEvent.click(screen.getByRole('checkbox', { name: 'longhorn' }));
		expect(screen.queryByTestId('no-class-warning')).toBeNull();
	});

	it('refuses a bad size, a size above max_size and smallest above largest, saving nothing', async () => {
		const onsave = await setup();
		await fireEvent.input(screen.getByLabelText(/^Size/, { selector: '#volumes-repos-size' }), { target: { value: 'lots' } });
		await fireEvent.input(screen.getByLabelText(/^Size/, { selector: '#volumes-sessions-size' }), { target: { value: '2Ti' } });
		await fireEvent.click(screen.getByRole('switch'));
		await fireEvent.click(screen.getByRole('checkbox', { name: 'nfs' }));
		await fireEvent.input(screen.getByLabelText('Smallest volume of nfs'), { target: { value: '5Gi' } });
		await fireEvent.input(screen.getByLabelText('Largest volume of nfs'), { target: { value: '1Gi' } });
		await fireEvent.click(screen.getByRole('button', { name: /Save/ }));
		expect(onsave).not.toHaveBeenCalled();
		expect(screen.getByText(/"lots" is not a size/)).toBeTruthy();
		expect(screen.getByText(/2Ti is above the largest built-in size, 1Ti/)).toBeTruthy();
		expect(screen.getByText(/smallest \(5Gi\) is above the largest \(1Gi\)/)).toBeTruthy();
	});

	it('toggles to JSON showing the save payload, and back with edits applied', async () => {
		await setup();
		await fireEvent.click(screen.getByRole('button', { name: /View as JSON/ }));
		const box = screen.getByLabelText('Settings as JSON') as HTMLTextAreaElement;
		expect(JSON.parse(box.value)).toEqual(seeded);
		await fireEvent.input(box, { target: { value: JSON.stringify({ ...seeded, builtin: { ...seeded.builtin, max_size: '2Ti' } }) } });
		await fireEvent.click(screen.getByRole('button', { name: /Back to the form/ }));
		expect((screen.getByLabelText(/Largest built-in volume/) as HTMLInputElement).value).toBe('2Ti');
	});

	it('saves the JSON as typed, and rejects invalid JSON', async () => {
		const onsave = await setup();
		await fireEvent.click(screen.getByRole('button', { name: /View as JSON/ }));
		const box = screen.getByLabelText('Settings as JSON');
		await fireEvent.input(box, { target: { value: '{nope' } });
		await fireEvent.click(screen.getByRole('button', { name: /Save/ }));
		expect(onsave).not.toHaveBeenCalled();
		expect(screen.getByText(/not valid JSON/)).toBeTruthy();
		await fireEvent.input(box, { target: { value: '{"enabled": false}' } });
		await fireEvent.click(screen.getByRole('button', { name: /Save/ }));
		expect(onsave).toHaveBeenCalledWith({ config: { enabled: false } });
	});

	it('shows server validation errors at the control they are about', async () => {
		await setup({
			config: { ...seeded, enabled: true, org_cap: 'x', classes: [{ name: 'nfs', largest: '1Gi' }] },
			serverError:
				'builtin.sessions.size "2Ti" is above builtin.max_size 1Ti; org_cap "x" is not a size such as 10Gi; class "nfs" smallest 5Gi is above its largest 1Gi; something odd'
		});
		const near = (id: string) => document.getElementById(`${id}-error`)?.textContent ?? '';
		expect(near('volumes-sessions-size')).toMatch(/above builtin.max_size/);
		expect(near('volumes-org-cap')).toMatch(/is not a size/);
		expect(screen.getByText(/class "nfs" smallest 5Gi is above/)).toBeTruthy();
		expect(screen.getByText('something odd')).toBeTruthy();
		expect(document.getElementById('volumes-sessions-size')?.getAttribute('aria-invalid')).toBe('true');
	});

	it('falls back to text inputs and the saved classes when the cluster list fails', async () => {
		const onsave = vi.fn();
		render(VolumesSettings, {
			props: { config: { enabled: true, org_cap: '10Gi', classes: [{ name: 'longhorn', largest: '5Gi' }] }, optionLoader: async () => { throw new Error('x'); }, onsave }
		});
		await waitFor(() => expect(screen.getAllByText(/could not be listed, so type the class name/).length).toBe(2));
		expect(screen.getByRole('checkbox', { name: 'longhorn' })).toBeTruthy();
	});
});

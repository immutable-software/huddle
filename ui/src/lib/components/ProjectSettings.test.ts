import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';

import ProjectSettings from './ProjectSettings.svelte';
import type { Project } from '$lib/api';

// The Default model section is stood in for: its own test covers it.
vi.mock('./ProjectDefault.svelte', async () => ({ default: (await import('$lib/testing/Marker.svelte')).default }));

const project = { id: 'p-1', slug: 'research', name: 'Research', organization_id: 'o-1', organization_slug: 'acme', default: null } as unknown as Project;
const props = { project, onSubmit: () => {}, canEdit: true };
afterEach(cleanup);

describe('ProjectSettings pages (IMM-3310)', () => {
	it('shows the Providers form with the Default model section under it, and no tab strip', () => {
		render(ProjectSettings, { ...props, page: 'providers' });
		expect(screen.queryByRole('tablist')).toBeNull();
		expect(screen.getByTestId('marker')).toBeTruthy();
	});

	it('shows the General form without the Default model section', () => {
		render(ProjectSettings, { ...props, page: 'general' });
		expect(screen.queryByTestId('marker')).toBeNull();
		expect(screen.getByRole('button', { name: 'Save' })).toBeTruthy();
	});

	it('shows nothing of a form page to a caller who may not edit, and nothing for the dropped pages', () => {
		render(ProjectSettings, { ...props, canEdit: false, page: 'providers' });
		expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
		expect(screen.queryByTestId('marker')).toBeNull();
		cleanup();
		render(ProjectSettings, { ...props, page: 'kubernetes' });
		expect(screen.queryByText(/kubernetes/i)).toBeNull();
	});
});

describe('the project pages hold only their content (IMM-3311)', () => {
	it('General is the form alone: no heading, tab strip, Back link or Edit link', () => {
		const { container } = render(ProjectSettings, { ...props, page: 'general' });
		expect(container.querySelectorAll('h1, h2, h3')).toHaveLength(0);
		expect(screen.queryByRole('tablist')).toBeNull();
		expect(screen.queryByRole('tabpanel')).toBeNull();
		expect(screen.queryByRole('link', { name: 'Back to projects' })).toBeNull();
		expect(screen.getByRole('button', { name: 'Save' })).toBeTruthy();
	});

	it('Providers is the form and the Default model section, with no page heading of its own', () => {
		const { container } = render(ProjectSettings, { ...props, page: 'providers' });
		expect(container.querySelectorAll('h1, h2, h3')).toHaveLength(0);
		expect(screen.queryByRole('tabpanel')).toBeNull();
		expect(screen.getByRole('button', { name: 'Save' })).toBeTruthy();
		expect(screen.getByTestId('marker')).toBeTruthy();
	});
});

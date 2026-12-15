import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/svelte';

const gotoMock = vi.hoisted(() => vi.fn());
vi.mock('$app/navigation', () => ({ goto: gotoMock }));
const route = vi.hoisted(() => ({ page: { url: new URL('http://x/projects/research/general') } }));
vi.mock('$app/state', () => route);

import Host from '$lib/testing/PaneOutlet.svelte';
import ProjectMenuProbe from '$lib/testing/ProjectMenuProbe.svelte';
import { leftPane } from '$lib/leftPane.svelte';
import type { Me, Project } from '$lib/api';
import { projectMenuItems } from './projectMenu';
import { probe } from '$lib/testing/projectMenuProbe';
import type { ProjectSectionKey } from '$lib/routing';

const project = { id: 'p-1', slug: 'research', name: 'Research', organization_id: 'o-1', organization_slug: 'acme' } as Project;
const as = (role: string, domain: string): Me => ({ id: 'u', roles: [{ role, domain }] }) as unknown as Me;
const labels = (me: Me | null) => projectMenuItems(project, me).map((i) => i.label);

const ALL = ['General', 'Sessions', 'Workflows', 'Files', 'Providers', 'Instructions', 'Images', 'Tokens', 'Permissions', 'Secrets', 'Network', 'MCP Servers', 'Skills', 'Profiles', 'Integrations'];
const MEMBER_PAGES = ['Images', 'MCP Servers', 'Skills', 'Profiles', 'Integrations'];

beforeEach(() => {
	leftPane.clear();
	gotoMock.mockReset();
});
afterEach(cleanup);

describe('the project menu items per permission level (IMM-3310)', () => {
	it('shows every page, in order, to someone who may edit the project', () => {
		expect(labels(as('Organization Admin', 'org:o-1'))).toEqual(ALL);
		expect(labels(as('Organization Manager', 'p-1'))).toEqual(ALL);
	});

	it('shows a Project Manager only Sessions, Workflows, Files and the member pages', () => {
		expect(labels(as('Project Manager', 'p-1'))).toEqual(['Sessions', 'Workflows', 'Files', ...MEMBER_PAGES].sort((a, b) => ALL.indexOf(a) - ALL.indexOf(b)));
	});

	it('shows a Contributor the member pages and what its role reads, but no form or own page', () => {
		const got = labels(as('Contributor', 'p-1'));
		expect(got).toContain('Sessions');
		expect(got).toContain('Files');
		for (const hidden of ['General', 'Providers', 'Instructions', 'Tokens', 'Permissions', 'Secrets', 'Network']) expect(got).not.toContain(hidden);
	});

	it('shows only Sessions and the member pages when /me is unknown, and never Kubernetes or Default model', () => {
		expect(labels(null)).toEqual(['Sessions', ...MEMBER_PAGES].sort((a, b) => ALL.indexOf(a) - ALL.indexOf(b)));
		expect(labels(as('Organization Admin', 'org:o-1'))).not.toContain('Kubernetes');
		expect(labels(as('Organization Admin', 'org:o-1'))).not.toContain('Default model');
	});
});

describe('ProjectMenuPane (IMM-3310)', () => {
	const mount = (current: ProjectSectionKey, me: Me | null = as('Organization Admin', 'org:o-1')) => {
		Object.assign(probe, { project, me, current });
		return render(Host, { layout: ProjectMenuProbe, children: (() => {}) as never });
	};

	it('heads the menu with the project name, links each page by its route and marks the open one', () => {
		mount('providers');
		const menu = screen.getByRole('navigation', { name: 'Project sections' });
		expect(within(menu).getByText('Research')).toBeTruthy();
		const links = within(menu).getAllByRole('link');
		expect(links.map((a) => a.textContent)).toEqual(ALL);
		expect(links.map((a) => a.getAttribute('href'))).toEqual(
			['general', 'sessions', 'workflows', 'files', 'providers', 'instructions', 'images', 'tokens', 'permissions', 'secrets', 'network', 'mcp-servers', 'skills', 'profiles', 'integrations'].map((s) => `/projects/research/${s}?org=acme`)
		);
		expect(links.filter((a) => a.getAttribute('aria-current') === 'page').map((a) => a.textContent)).toEqual(['Providers']);
	});

	it('goes Back to the Projects list (IMM-3389)', async () => {
		mount('general');
		screen.getByRole('button', { name: /Back/ }).click();
		expect(gotoMock).toHaveBeenCalledWith('/projects');
	});
});

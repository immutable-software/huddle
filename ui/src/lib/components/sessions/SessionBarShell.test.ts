import { describe, it, expect, afterEach, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/svelte';

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

import SessionBarActions from './SessionBarActions.svelte';
import { projectAccess, type Me } from '$lib/api';

const hrefOf = (t: string) => `/?session=s1${t === 'chat' ? '' : `&tab=${t}`}`;
afterEach(cleanup);

const meWith = (role: string, domain = 'p-1') => ({ id: 'u1', session_shell_enabled: true, roles: [{ role, domain }] }) as unknown as Me;
const barFor = (me: Me | null) => render(SessionBarActions, { hrefOf, tab: 'chat', canShell: projectAccess(me).canOpenShell('p-1', 'o-1') });

// IMM-3408: the Shell button shows only to a holder of SessionShell: Open in the session's project.
describe('the session bar Shell button', () => {
	it.each(['Shell User', 'Project Manager', 'Organization Admin', 'Organization Owner'])('shows for %s', (role) => {
		barFor(meWith(role));
		const a = screen.getByRole('link', { name: 'Shell' });
		expect(a.getAttribute('href')).toBe('/?session=s1&tab=shell');
		expect(a.querySelector('svg')).not.toBeNull();
	});

	it.each(['Contributor', 'Secrets Manager'])('is hidden for %s', (role) => {
		barFor(meWith(role));
		expect(screen.queryByRole('link', { name: 'Shell' })).toBeNull();
	});

	// IMM-3489: the server answers 404 where shells are off, so even a Shell User gets no button.
	it.each([false, undefined])('is hidden for a Shell User when the server reports session_shell_enabled %s', (flag) => {
		const me = { id: 'u1', session_shell_enabled: flag, roles: [{ role: 'Shell User', domain: 'p-1' }] } as unknown as Me;
		barFor(me);
		expect(screen.queryByRole('link', { name: 'Shell' })).toBeNull();
	});

	it('is hidden with no roles, for a role bound in another project, and by default', () => {
		barFor(null);
		expect(screen.queryByRole('link', { name: 'Shell' })).toBeNull();
		cleanup();
		barFor(meWith('Shell User', 'p-2'));
		expect(screen.queryByRole('link', { name: 'Shell' })).toBeNull();
		cleanup();
		render(SessionBarActions, { hrefOf });
		expect(screen.queryByRole('link', { name: 'Shell' })).toBeNull();
	});

	it('shows for a role bound in the organization, sits between Files and More, and marks the open tab', () => {
		const me = { id: 'u1', session_shell_enabled: true, roles: [{ role: 'Project Manager', domain: 'org:o-1' }] } as unknown as Me;
		render(SessionBarActions, { hrefOf, tab: 'shell', canShell: projectAccess(me).canOpenShell('p-1', 'o-1') });
		const labels = Array.from(screen.getByTestId('bar-actions').querySelectorAll('a, button')).map((e) => e.getAttribute('aria-label'));
		expect(labels).toEqual(['Stream', 'Files', 'Shell', 'More']);
		expect(screen.getByRole('link', { name: 'Shell' }).getAttribute('aria-current')).toBe('page');
	});
});

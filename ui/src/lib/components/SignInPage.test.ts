import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen } from '@testing-library/svelte';

vi.mock('$app/state', async () => ({ page: (await import('$lib/testing/fakePage.svelte')).fakeRoute.page }));

import SignInPage from './SignInPage.svelte';
import { SIGN_IN_PATH } from '$lib/api';
import { fakeRoute } from '$lib/testing/fakePage.svelte';
import { describeSignInReturn, peekSignInReturn, rememberSignInReturn, takeSignInReturn } from '$lib/signInReturn';

beforeEach(() => {
	sessionStorage.clear();
	fakeRoute.reset('https://huddle.test/');
});

describe('SignInPage', () => {
	it('is the plain sign-in: Continue with Google is a full page load to the sign-in path', () => {
		render(SignInPage);
		expect(screen.getByRole('heading', { name: 'Sign in to Huddle' })).toBeTruthy();
		expect(document.querySelectorAll('.mark')).toHaveLength(1);
		expect(screen.getByText('New or returning, it is the same button.')).toBeTruthy();
		expect(screen.getByText(/You get an account and name your organization next/)).toBeTruthy();
		const go = screen.getByRole('link', { name: 'Continue with Google' });
		expect(go.getAttribute('href')).toBe(SIGN_IN_PATH);
		expect(go.hasAttribute('data-sveltekit-reload')).toBe(true);
		expect(screen.queryByRole('alert')).toBeNull();
		expect(screen.queryByTestId('shared-link')).toBeNull();
	});

	it('from a shared file link names the file and project, and leaves the address stored', () => {
		rememberSignInReturn('/projects/cooking/files?file=docs%2Fplan.md');
		render(SignInPage);
		expect(screen.getByRole('heading', { name: 'Sign in to continue' })).toBeTruthy();
		expect(screen.getByText('Someone shared this with you.')).toBeTruthy();
		expect(screen.getByTestId('shared-link').textContent).toContain('plan.md in cooking');
		expect(screen.getByRole('link', { name: 'Continue with Google' }).getAttribute('href')).toBe(SIGN_IN_PATH);
		expect(takeSignInReturn()).toBe('/projects/cooking/files?file=docs%2Fplan.md');
	});

	it('falls back to a neutral link for an address it cannot name', () => {
		rememberSignInReturn('/somewhere/else');
		render(SignInPage);
		expect(screen.getByTestId('shared-link').textContent).toContain('A link');
	});

	it('shows the failure when the sign-in came back with sign_in=failed', () => {
		fakeRoute.reset('https://huddle.test/?sign_in=failed');
		render(SignInPage);
		expect(screen.getByRole('alert').textContent).toBe('Google did not finish signing you in. Try again, or use another account.');
		expect(screen.getByRole('heading', { name: 'Sign in to Huddle' })).toBeTruthy();
	});
});

describe('describeSignInReturn', () => {
	it('names files, sessions and projects by address only', () => {
		expect(describeSignInReturn('/projects/p/files?file=a%2Fb.md#x')).toEqual({ kind: 'file', file: 'b.md', project: 'p' });
		expect(describeSignInReturn('/projects/p/activity/s1')).toEqual({ kind: 'session', project: 'p' });
		expect(describeSignInReturn('/projects/p/files')).toEqual({ kind: 'project', project: 'p' });
		expect(describeSignInReturn('/x')).toEqual({ kind: 'link' });
	});
	it('peek does not consume and respects the expiry', () => {
		rememberSignInReturn('/projects/p', 1000);
		expect(peekSignInReturn(2000)).toBe('/projects/p');
		expect(peekSignInReturn(2000)).toBe('/projects/p');
		expect(peekSignInReturn(1000 + 16 * 60 * 1000)).toBeNull();
	});
});

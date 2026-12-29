import { describe, expect, it } from 'vitest';
import { mcpStatusOf } from './mcpStatus';

const base = { auth_kind: 'oauth', status: 'connected', status_detail: '' };

describe('mcpStatusOf (IMM-3643)', () => {
	it('is Connected only for a usable sign-in', () => {
		expect(mcpStatusOf({ ...base, oauth_connected: true, auth: 'connected' }).kind).toBe('connected');
		expect(mcpStatusOf({ ...base, oauth_connected: true }).kind).toBe('connected');
	});
	it('says Sign in again for an expired token with nothing to renew it', () => {
		const s = mcpStatusOf({ ...base, oauth_connected: true, auth: 'expired' });
		expect(s).toMatchObject({ kind: 'expired', label: 'Sign in again' });
	});
	it('says Sign in again when the renewal failed', () => {
		expect(mcpStatusOf({ ...base, oauth_connected: true, status: 'needs_auth' }).label).toBe('Sign in again');
	});
	it('says Sign in needed when never connected', () => {
		expect(mcpStatusOf({ ...base, oauth_connected: false, auth: 'not_connected', status: 'needs_auth' }).label).toBe('Sign in needed');
	});
});

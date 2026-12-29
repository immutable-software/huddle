import { describe, expect, it } from 'vitest';
import { askToolsStatuses, mcpStatusOf, mcpToolsStatusOf } from './mcpStatus';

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

describe('status from loading tools (IMM-3684)', () => {
	const r = (reason: string, over = {}) => ({ ok: false, reason, message: 'm', tool_count: 0, ...over });
	it('maps a listing to a count or a failure', () => {
		expect(mcpToolsStatusOf(r('ok', { ok: true, tool_count: 4 }))).toEqual({ count: 4 });
		expect(mcpToolsStatusOf(r('no_tools'))).toEqual({ count: 0 });
		expect(mcpToolsStatusOf(r('timeout', { message: 'The server did not answer in time.' }))).toEqual({ error: 'The server did not answer in time.' });
		expect(mcpToolsStatusOf(r('unauthorized'))).toMatchObject({ reauth: true });
		expect(mcpToolsStatusOf(r('needs_connect'))).toBeUndefined();
		expect(mcpToolsStatusOf(r('disabled'))).toBeUndefined();
	});
	it('is never Connected after a failed listing', () => {
		const s = { ...base, oauth_connected: true, auth: 'connected' };
		expect(mcpStatusOf(s, 'The server could not be reached.', true).label).toBe('Unreachable');
		expect(mcpStatusOf(s, 'refused', true, true)).toMatchObject({ kind: 'expired', label: 'Sign in again' });
		// Refused header credentials on a server with no sign-in are a failure, not a sign-in.
		expect(mcpStatusOf({ ...base, auth_kind: 'none' }, 'refused', true, true).label).toBe('Unreachable');
	});
	it('asks each switched-on server once per edit', async () => {
		const asked = new Set<string>();
		const calls: string[] = [];
		const got: Record<string, unknown> = {};
		const fetchOne = async (id: string) => {
			calls.push(id);
			return { ok: true, reason: 'ok', message: '', tool_count: 2 };
		};
		const apply = (id: string, st: unknown) => (got[id] = st);
		const servers = [
			{ id: 'a', updated_at: '1', enabled: true },
			{ id: 'b', updated_at: '1', enabled: false }
		];
		askToolsStatuses(servers, asked, (x) => x.enabled, fetchOne, apply);
		askToolsStatuses(servers, asked, (x) => x.enabled, fetchOne, apply);
		askToolsStatuses([{ id: 'a', updated_at: '2', enabled: true }], asked, (x) => x.enabled, fetchOne, apply);
		await new Promise((r) => setTimeout(r, 0));
		expect(calls).toEqual(['a', 'a']);
		expect(got.a).toEqual({ count: 2 });
	});
});

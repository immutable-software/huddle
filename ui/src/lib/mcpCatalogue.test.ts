import { describe, expect, it } from 'vitest';
import { mcpPersonalNameProblem } from './mcpRules';
import { catalogueServerName, isGoogleUrl, isSharedClientChanged, rotationEffects, sameResource, signedOutText, suggestedIssuer } from './mcpCatalogue';

const was = { server_url: 'https://gmailmcp.googleapis.com/mcp/v1self', issuer: 'https://accounts.google.com', client_id: 'cid', scope: '' };
const same = { url: was.server_url, issuer: was.issuer, clientID: 'cid', secret: '', scope: '' };

describe('rotation effects', () => {
	it('keeps users when only the secret or scope changes', () => {
		expect(rotationEffects(was, { ...same, secret: 'new' })).toEqual({ signsOut: [], keeps: ['client secret'] });
		expect(rotationEffects(was, { ...same, scope: 'a b' })).toEqual({ signsOut: [], keeps: ['scope'] });
	});
	it('signs users out for a new client id, url or issuer', () => {
		expect(rotationEffects(was, { ...same, clientID: 'other' }).signsOut).toEqual(['client id']);
		expect(rotationEffects(was, { ...same, url: 'https://other.example.com/mcp' }).signsOut).toEqual(['server url']);
		expect(rotationEffects(was, { ...same, issuer: '' }).signsOut).toEqual(['issuer']);
	});
	it('ignores a trailing slash on the url, as the server does', () => {
		expect(sameResource('https://a.example.com/mcp/', 'https://A.example.com/mcp')).toBe(true);
		expect(rotationEffects(was, { ...same, url: was.server_url + '/' }).signsOut).toEqual([]);
	});
});

describe('names and notes', () => {
	it('derives a valid my_ name, avoiding taken ones', () => {
		for (const n of ['Gmail', 'Google Calendar', '  Drive & Docs!! ', '3D Tools', 'A very long catalogue entry name']) {
			expect(mcpPersonalNameProblem(catalogueServerName(n))).toBeNull();
		}
		expect(catalogueServerName('Gmail')).toBe('my_gmail');
		expect(catalogueServerName('Gmail', new Set(['my_gmail']))).toBe('my_gmail_2');
	});
	it('prefills Google’s issuer for a Google url only', () => {
		expect(isGoogleUrl('https://gmailmcp.googleapis.com/mcp/v1self')).toBe(true);
		expect(isGoogleUrl('https://notgoogleapis.com/x')).toBe(false);
		expect(suggestedIssuer('https://gmailmcp.googleapis.com/mcp')).toBe('https://accounts.google.com');
		expect(suggestedIssuer('https://wiki.example.com/mcp')).toBe('');
	});
	it('recognises the notice with either apostrophe, and counts the signed out', () => {
		expect(isSharedClientChanged("The administrator changed or removed this server's sign-in app: connect again.")).toBe(true);
		expect(isSharedClientChanged('The administrator changed or removed this server’s sign-in app: connect again.')).toBe(true);
		expect(isSharedClientChanged('Not connected')).toBe(false);
		expect(signedOutText(0)).toBe('No one was signed out.');
		expect(signedOutText(1)).toContain('1 user was');
		expect(signedOutText(3)).toContain('3 users were');
	});
});

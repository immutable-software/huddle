import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { clearReturn, closeLabel, closeTarget, isSettingsPath, readReturn, RETURN_KEY, settingsChrome, settingsRootHref, trackNavigation, writeReturn } from './settingsExit.svelte';

beforeEach(() => sessionStorage.clear());
afterEach(() => sessionStorage.clear());

const at = (pathname: string, search = '') => ({ pathname, search });

describe('which paths are Settings (IMM-3618)', () => {
	it.each([
		['/projects/cooking/secrets', true],
		['/projects', true],
		['/orgs/acme/projects', true],
		['/settings/users', true],
		['/account/tokens', true],
		['/', false],
		['/cooking', false]
	])('%s is %s', (p, want) => expect(isSettingsPath(p)).toBe(want));
});

describe('the return point (IMM-3618)', () => {
	it('is recorded on entering Settings from outside, with the tab and the scroll', () => {
		trackNavigation(at('/', '?session=s1&tab=files'), at('/projects/cooking/general'), 240);
		expect(readReturn()).toEqual({ href: '/?session=s1&tab=files', scroll: 240 });
	});

	it('is kept while moving between settings pages, and on a first load (a reload)', () => {
		writeReturn({ href: '/?session=s1', scroll: 0 });
		trackNavigation(at('/projects/cooking/general'), at('/projects/cooking/secrets'), 0);
		trackNavigation(at('/projects/cooking/secrets'), at('/orgs/acme'), 0);
		trackNavigation(null, at('/orgs/acme'), 0);
		expect(readReturn()?.href).toBe('/?session=s1');
	});

	it('is forgotten on leaving Settings by any other way', () => {
		writeReturn({ href: '/?session=s1', scroll: 0 });
		trackNavigation(at('/account'), at('/'), 0);
		expect(readReturn()).toBeNull();
	});

	it('ignores anything that is not an address of this app', () => {
		sessionStorage.setItem(RETURN_KEY, JSON.stringify({ href: 'https://evil.example/', scroll: 0 }));
		expect(readReturn()).toBeNull();
		sessionStorage.setItem(RETURN_KEY, JSON.stringify({ href: '//evil.example/', scroll: 0 }));
		expect(readReturn()).toBeNull();
		sessionStorage.setItem(RETURN_KEY, 'not json');
		expect(readReturn()).toBeNull();
	});

	it('Close goes there; with none, to the last open session, else the sessions list', () => {
		writeReturn({ href: '/?session=s1&tab=files', scroll: 10 });
		expect(closeTarget('s9')).toEqual({ href: '/?session=s1&tab=files', scroll: 10 });
		clearReturn();
		expect(closeTarget('s9').href).toBe('/?session=s9');
		expect(closeTarget(null).href).toBe('/');
	});

	it('names the destination', () => {
		expect(closeLabel('/?session=s1&tab=files')).toBe('your session');
		expect(closeLabel('/')).toBe('Sessions');
		expect(closeLabel('/orgs/acme')).toBe('Orgs');
	});
});

describe('the Settings crumb and the registry', () => {
	it('links to the install admin area for a global Admin, else to the person\'s own settings', () => {
		expect(settingsRootHref(null)).toBe('/account/appearance');
	});

	it('shows the newest registration and clears only its own', () => {
		const a = [{ label: 'A' }];
		const b = [{ label: 'B' }];
		const offA = settingsChrome.register(a);
		const offB = settingsChrome.register(b);
		offA();
		expect(settingsChrome.crumbs).toBe(b);
		offB();
		expect(settingsChrome.crumbs).toBeNull();
	});
});

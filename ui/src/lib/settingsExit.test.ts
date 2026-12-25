import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { clearReturn, closeLabel, closeTarget, isSettingsPath, openSessionName, readReturn, RETURN_KEY, settingsChrome, settingsRootHref, trackNavigation, truncateName, writeReturn } from './settingsExit.svelte';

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

describe('the session name Close gives (IMM-3619)', () => {
	const shopping = { id: 's1', name: 'Ham shopping list' };
	const openShopping = () => openSessionName.set({ id: 's1', title: 'Ham shopping list', projectName: 'Cooking' });

	it('is recorded with the return point when Settings is entered from a session', () => {
		openShopping();
		trackNavigation(at('/', '?session=s1&tab=files'), at('/projects/cooking/secrets'), 0, openSessionName.current);
		expect(readReturn()).toEqual({ href: '/?session=s1&tab=files', scroll: 0, label: 'Ham shopping list' });
		expect(closeLabel(readReturn()!.href, readReturn()!.label)).toBe('Ham shopping list');
	});

	it('uses the project name for an untitled session, as the session bar does', () => {
		openSessionName.set({ id: 's1', title: '  ', projectName: 'Cooking' });
		expect(openSessionName.current).toEqual({ id: 's1', name: 'Cooking' });
	});

	it('is kept while moving between settings pages, even though the session is no longer open', () => {
		openShopping();
		trackNavigation(at('/', '?session=s1'), at('/projects/cooking/secrets'), 0, openSessionName.current);
		openSessionName.set(null);
		trackNavigation(at('/projects/cooking/secrets'), at('/orgs/acme'), 0, null);
		expect(readReturn()?.label).toBe('Ham shopping list');
	});

	it('falls back to "your session" when no name was kept', () => {
		// Entered from a page that is not a session.
		trackNavigation(at('/'), at('/settings'), 0, shopping);
		expect(readReturn()).toEqual({ href: '/', scroll: 0 });
		expect(closeLabel('/')).toBe('Sessions');
		clearReturn();
		// Entered from a session, but the open session is another one.
		trackNavigation(at('/', '?session=s2'), at('/settings'), 0, shopping);
		expect(readReturn()).toEqual({ href: '/?session=s2', scroll: 0 });
		expect(closeLabel('/?session=s2', readReturn()?.label)).toBe('your session');
		// No session open at all, or a session with no name.
		openSessionName.set(null);
		expect(openSessionName.current).toBeNull();
		expect(closeLabel('/?session=s1', null)).toBe('your session');
		expect(closeLabel('/?session=s1', '   ')).toBe('your session');
	});

	it('is cut with an ellipsis when it is long', () => {
		const long = 'A very long session title that goes on and on and on';
		const cut = truncateName(long);
		expect([...cut].length).toBeLessThanOrEqual(32);
		expect(cut.endsWith('…')).toBe(true);
		expect(truncateName('Short')).toBe('Short');
		expect(closeLabel('/?session=s1', long)).toBe(cut);
	});

	it('an entry with no name stores no label', () => {
		writeReturn({ href: '/?session=s1', scroll: 0 });
		expect(readReturn()).not.toHaveProperty('label');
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

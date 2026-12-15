import { afterEach, describe, expect, it } from 'vitest';
import { escMeansBack, sectionBackHref } from './sectionMenu';

afterEach(() => {
	document.body.innerHTML = '';
});

function press(init: KeyboardEventInit = {}, target: Element = document.body): KeyboardEvent {
	const e = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true, ...init });
	target.dispatchEvent(e);
	return e;
}

describe('escMeansBack (IMM-2941)', () => {
	it('is true for a plain Escape on the page', () => {
		expect(escMeansBack(press())).toBe(true);
	});

	it('is false for any other key', () => {
		expect(escMeansBack(press({ key: 'Enter' }))).toBe(false);
		expect(escMeansBack(press({ key: 'Esc' }))).toBe(false);
	});

	it('is false when the key was already used (defaultPrevented)', () => {
		const e = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true });
		e.preventDefault();
		expect(escMeansBack(e)).toBe(false);
	});

	it.each(['input', 'textarea', 'select'])('is false while the person is in a %s', (tag) => {
		const el = document.body.appendChild(document.createElement(tag));
		expect(escMeansBack(press({}, el))).toBe(false);
	});

	it('is false inside an editable region, and inside a child of one', () => {
		const el = document.body.appendChild(document.createElement('div'));
		el.setAttribute('contenteditable', 'true');
		const inner = el.appendChild(document.createElement('span'));
		expect(escMeansBack(press({}, el))).toBe(false);
		expect(escMeansBack(press({}, inner))).toBe(false);
	});

	it('is true in a region marked contenteditable="false"', () => {
		const el = document.body.appendChild(document.createElement('div'));
		el.setAttribute('contenteditable', 'false');
		expect(escMeansBack(press({}, el))).toBe(true);
	});

	it.each([['role=dialog', '<div role="dialog"></div>'], ['role=alertdialog', '<div role="alertdialog"></div>'], ['an open dialog', '<dialog open></dialog>'], ['aria-modal', '<div aria-modal="true"></div>']])('is false while %s is on the page', (_n, html) => {
		document.body.innerHTML = html;
		expect(escMeansBack(press())).toBe(false);
	});

	it('is true with a closed dialog on the page', () => {
		document.body.innerHTML = '<dialog></dialog>';
		expect(escMeansBack(press())).toBe(true);
	});

	it.each(['ctrlKey', 'metaKey', 'altKey', 'shiftKey'])('is false with %s held', (mod) => {
		expect(escMeansBack(press({ [mod]: true }))).toBe(false);
	});

	it('is false while an input method composes text', () => {
		expect(escMeansBack(press({ isComposing: true }))).toBe(false);
	});
});

describe('sectionBackHref: route to Back target (IMM-3389)', () => {
	const table: [string, string, string][] = [
		['Sessions', '/', '/'],
		['Organizations list', '/orgs', '/'],
		['organization General', '/orgs/acme', '/orgs'],
		['organization page', '/orgs/acme/providers', '/orgs'],
		['organization deep page', '/orgs/acme/mcp-servers', '/orgs'],
		['organization Projects tab', '/orgs/acme/projects', '/orgs'],
		['Projects list', '/projects', '/orgs'],
		['project, bare', '/projects/research', '/projects'],
		['project General', '/projects/research/general', '/projects'],
		['project Sessions', '/projects/research/sessions', '/projects'],
		['project Workflows', '/projects/research/workflows', '/projects'],
		['project Files deep link', '/projects/research/files', '/projects'],
		['project Network', '/projects/research/network', '/projects'],
		['project Secrets', '/projects/research/secrets', '/projects'],
		['project Integrations', '/projects/research/integrations', '/projects'],
		['project MCP Servers', '/projects/research/mcp-servers', '/projects'],
		['project, one-organization shape', '/research/sessions', '/projects'],
		['project, several-organization shape', '/acme/research/sessions', '/projects'],
		['Settings', '/settings', '/'],
		['Settings tab', '/settings/mcp-servers', '/'],
		['Admin (redirects to Settings)', '/admin', '/'],
		['Account', '/account', '/'],
		['Account tab', '/account/tokens', '/'],
		['unknown or empty path', '', '/']
	];
	it.each(table)('%s: %s goes Back to %s', (_name, path, target) => {
		expect(sectionBackHref(path)).toBe(target);
	});
	it('ignores a query string and a trailing slash', () => {
		expect(sectionBackHref('/projects/research/files?path=a&org=acme')).toBe('/projects');
		expect(sectionBackHref('/orgs/acme/')).toBe('/orgs');
	});
});

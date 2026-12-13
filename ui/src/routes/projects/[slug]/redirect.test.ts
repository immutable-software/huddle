import { describe, it, expect } from 'vitest';
import { load } from './+page';

type Args = Parameters<typeof load>[0];
const run = (slug: string, search = '') => {
	try {
		load({ params: { slug }, url: new URL(`https://huddle.test/projects/${slug}${search}`) } as unknown as Args);
	} catch (e) {
		return e as { status: number; location: string };
	}
	throw new Error('did not redirect');
};

const id = '11111111-1111-4111-8111-111111111111';

describe('the bare project path and its old ?tab= links redirect to the new pages (IMM-3310)', () => {
	it.each([
		['', '/projects/research/sessions'],
		['?tab=sessions', '/projects/research/sessions'],
		['?tab=files', '/projects/research/files'],
		['?tab=workflows', '/projects/research/workflows'],
		['?tab=default', '/projects/research/providers'],
		['?tab=kubernetes', '/projects/research/general'],
		['?tab=mcp', '/projects/research/mcp-servers'],
		['?tab=providers', '/projects/research/providers'],
		['?tab=secrets', '/projects/research/secrets'],
		['?tab=nonsense', '/projects/research/sessions']
	])('%s goes to %s', (search, to) => {
		expect(run('research', search)).toMatchObject({ status: 308, location: to });
	});

	it('keeps the rest of the query: organization, folder, file, run', () => {
		expect(run('research', '?tab=files&path=docs&file=docs%2Fn.md&org=acme').location).toBe('/projects/research/files?path=docs&file=docs%2Fn.md&org=acme');
		expect(run('research', '?tab=workflows&run=r-1').location).toBe('/projects/research/workflows?run=r-1');
		expect(run('general', '?org=acme').location).toBe('/projects/general/sessions?org=acme');
	});

	it('keeps an old id as the ref (the layout turns it into the slug) and encodes it', () => {
		expect(run(id, '?tab=files').location).toBe(`/projects/${id}/files`);
		expect(run('a b').location).toBe('/projects/a%20b/sessions');
	});
});

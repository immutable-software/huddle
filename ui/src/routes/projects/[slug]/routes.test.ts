import { describe, it, expect } from 'vitest';
import { PROJECT_SEGMENTS } from '$lib/routing';

// IMM-3334: every page the project menu and PROJECT_SEGMENTS link has its own route directory, so a link never 404s.
const routes = Object.keys(import.meta.glob('/src/routes/projects/*/*/+page.svelte'));

describe('every project page has a route (IMM-3334)', () => {
	it.each(Object.entries(PROJECT_SEGMENTS))('%s links to a route directory for %s', (_key, segment) => {
		expect(routes).toContain(`/src/routes/projects/[slug]/${segment}/+page.svelte`);
	});
});

import { getContext, setContext } from 'svelte';
import type { Me, Project } from '$lib/api';

/**
 * What the project layout (routes/projects/[slug]/+layout.svelte) hands the pages under it (IMM-3310): the project
 * and the caller, loaded once, and `reload` for a page that changed the project. Properties are read lazily.
 */
export type ProjectContext = {
	readonly project: Project;
	readonly me: Me | null;
	reload: () => Promise<void>;
};

const KEY = Symbol('project-context');

export function setProjectContext(ctx: ProjectContext): void {
	setContext(KEY, ctx);
}

export function getProjectContext(): ProjectContext {
	const ctx = getContext<ProjectContext | undefined>(KEY);
	if (!ctx) throw new Error('getProjectContext: no project layout above this page');
	return ctx;
}

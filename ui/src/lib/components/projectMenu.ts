import { projectAccess, type Me, type Project } from '$lib/api';
import { projectSectionHref, type ProjectSectionKey } from '$lib/routing';
import type { SectionMenuItem } from '$lib/sectionMenu';
import { PROJECT_SETTINGS_TABS } from './settingsTabs';

export type ProjectMenuItem = { key: ProjectSectionKey; label: string };

/** The menu's order (IMM-3310): General, then the project's own pages, then the settings pages. */
const ORDER: { key: ProjectSectionKey; label: string }[] = [
	{ key: 'general', label: 'General' },
	{ key: 'sessions', label: 'Sessions' },
	{ key: 'workflows', label: 'Workflows' },
	{ key: 'files', label: 'Files' },
	{ key: 'providers', label: 'Providers' },
	{ key: 'instructions', label: 'Instructions' },
	{ key: 'images', label: 'Images' },
	{ key: 'tokens', label: 'Tokens' },
	{ key: 'permissions', label: 'Permissions' },
	{ key: 'secrets', label: 'Secrets' },
	{ key: 'network', label: 'Network' },
	{ key: 'mcp', label: 'MCP Servers' },
	{ key: 'skills', label: 'Skills' },
	{ key: 'profiles', label: 'Profiles' },
	{ key: 'integrations', label: 'Integrations' }
];

/** The label of a project page, whoever may open it: the page's h1 for screen readers (IMM-3311). */
export function projectPageLabel(key: ProjectSectionKey): string | undefined {
	return ORDER.find((i) => i.key === key)?.label;
}

/**
 * The pages this caller can open on a project, in order. Sessions is for everyone who can see the project; Files
 * and Workflows need what their pages needed as tabs (ProjectFiles: Read; running or reading workflows). The
 * settings pages keep their rule from the old edit tabs: `member` pages show to every member (read-only without
 * write), the `form` and `own` pages need Projects: Patch. /me only decides what to show: the API decides.
 */
export function projectMenuItems(project: Pick<Project, 'id' | 'organization_id'>, me: Me | null): ProjectMenuItem[] {
	const access = projectAccess(me);
	const canEdit = access.canEdit(project.id, project.organization_id);
	const show = (key: ProjectSectionKey): boolean => {
		if (key === 'sessions') return true;
		if (key === 'files') return access.canReadFiles(project.id, project.organization_id);
		if (key === 'workflows') return access.canRunWorkflows(project.id, project.organization_id) || access.canReadWorkflowRuns(project.id, project.organization_id);
		const tab = PROJECT_SETTINGS_TABS.find((t) => t.key === key);
		return !!tab && (canEdit || tab.kind === 'member');
	};
	return ORDER.filter((i) => show(i.key));
}

/** The menu's entries as links, `current` marking the open page. */
export function projectSectionItems(
	project: Pick<Project, 'id' | 'organization_id' | 'slug' | 'organization_slug'>,
	me: Me | null,
	current: ProjectSectionKey | null
): SectionMenuItem[] {
	return projectMenuItems(project, me).map((i) => ({ key: i.key, label: i.label, href: projectSectionHref(project, i.key), current: i.key === current }));
}
